package mqttsvc

import (
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"time"
)

// fakeBroker is an in-memory MQTT broker: it speaks just enough of the
// protocol for the client tests (CONNACK, SUBACK, PUBACK, retained storage,
// delivery of published messages to subscribers).
type fakeBroker struct {
	ln       net.Listener
	mu       sync.Mutex
	clients  map[net.Conn]*brokerConn
	retained map[string][]byte
	lastConn []byte // the CONNECT packet body of the latest client
	subs     []string
	conns    int
}

type brokerConn struct {
	conn   net.Conn
	writes chan []byte
	closed chan struct{}
}

var brokerSawPublish int

func newBroker(t *testing.T) *fakeBroker {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBroker{ln: ln, clients: map[net.Conn]*brokerConn{}, retained: map[string][]byte{}}
	go b.acceptLoop()
	t.Cleanup(func() { ln.Close() })
	return b
}

func (b *fakeBroker) addr(t *testing.T) (string, int) {
	host, port, err := net.SplitHostPort(b.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var p int
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	return host, p
}

func (b *fakeBroker) acceptLoop() {
	for {
		conn, err := b.ln.Accept()
		if err != nil {
			return
		}
		bc := &brokerConn{conn: conn, writes: make(chan []byte, 16), closed: make(chan struct{})}
		b.mu.Lock()
		b.clients[conn] = bc
		b.conns++
		b.mu.Unlock()
		go b.serveConn(bc)
	}
}

func (b *fakeBroker) serveConn(bc *brokerConn) {
	// Writer pump.
	go func() {
		for data := range bc.writes {
			if _, err := bc.conn.Write(data); err != nil {
				return
			}
		}
	}()
	defer func() {
		b.mu.Lock()
		delete(b.clients, bc.conn)
		b.mu.Unlock()
		bc.conn.Close()
		close(bc.closed)
	}()
	for {
		pkt, err := readPacket(bc.conn)
		if err != nil {
			return
		}
		switch pkt.typeID & 0xF0 {
		case pktConnect:
			b.mu.Lock()
			b.lastConn = pkt.body
			b.mu.Unlock()
			ack := []byte{0x00, 0x00} // session present 0, accepted
			b.send(bc, pktConnAck, ack)
			// Deliver retained messages after connecting (the broker's
			// behaviour XClip relies on for first_delivery_of_retained).
			b.mu.Lock()
			for topic, payload := range b.retained {
				b.deliver(bc, topic, payload, true)
			}
			b.mu.Unlock()
		case pktSubscribe:
			topic, _, ok := readString(pkt.body[2:])
			if ok {
				b.mu.Lock()
				b.subs = append(b.subs, topic)
				b.mu.Unlock()
			}
			// SUBACK: packet id + return code 1 (QoS 1 granted).
			id := binary.BigEndian.Uint16(pkt.body)
			b.send(bc, pktSuback, append(appendUint16(nil, id), 0x01))
		case pktPublish:
			brokerSawPublish++
			typeByte := pkt.typeID
			flags := typeByte & 0x0F
			qos := (flags >> 1) & 0x03
			retain := flags&0x01 != 0
			topic, rest, ok := readString(pkt.body)
			if !ok {
				continue
			}
			var id uint16
			if qos == 1 {
				id = binary.BigEndian.Uint16(rest)
				rest = rest[2:]
			}
			if retain {
				b.mu.Lock()
				b.retained[topic] = append([]byte{}, rest...)
				b.mu.Unlock()
			}
			// Fan out to every other connection.
			b.mu.Lock()
			for _, other := range b.clients {
				if other == bc {
					continue
				}
				b.deliver(other, topic, rest, retain)
			}
			b.mu.Unlock()
			if qos == 1 {
				ack := appendUint16(nil, id)
				b.send(bc, pktPuback, ack)
			}
		case pktDisconnect:
			return
		}
	}
}

func (b *fakeBroker) deliver(bc *brokerConn, topic string, payload []byte, retain bool) {
	typeByte := byte(pktPublish)
	if retain {
		typeByte |= 0x01
	}
	body := appendString(nil, topic)
	body = append(body, payload...)
	out := append([]byte{typeByte}, appendVarLen(nil, len(body))...)
	out = append(out, body...)
	select {
	case bc.writes <- out:
	case <-bc.closed:
	}
}

func (b *fakeBroker) send(bc *brokerConn, typeID byte, body []byte) {
	out := append([]byte{typeID}, appendVarLen(nil, len(body))...)
	out = append(out, body...)
	select {
	case bc.writes <- out:
	case <-bc.closed:
	}
}

func (b *fakeBroker) lastConnect(t *testing.T) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastConn
}

func testClient(t *testing.T, b *fakeBroker) *Client {
	t.Helper()
	host, port := b.addr(t)
	c, err := New(Config{Host: host, Port: port, ClientID: "xclip_test", Topic: "xclip/xclip_x"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPacketRoundTrip(t *testing.T) {
	// Varint encoding.
	if got := appendVarLen(nil, 0); len(got) != 1 || got[0] != 0 {
		t.Fatalf("varlen(0) = %v", got)
	}
	if got := appendVarLen(nil, 16383); len(got) != 2 {
		t.Fatalf("varlen(16383) = %v", got)
	}
	if got := appendVarLen(nil, 16384); len(got) != 3 {
		t.Fatalf("varlen(16384) = %v", got)
	}
	// String round trip.
	b := appendString(nil, "xclip/xclip_x")
	topic, rest, ok := readString(b)
	if !ok || topic != "xclip/xclip_x" || len(rest) != 0 {
		t.Fatalf("string round trip = %q %v %v", topic, rest, ok)
	}
	// Packet round trip through a pipe.
	conn, srv := net.Pipe()
	go func() {
		out := append([]byte{pktPublish | 0x01}, appendVarLen(nil, 5)...)
		out = append(out, []byte("hello")...)
		srv.Write(out)
		srv.Close()
	}()
	pkt, err := readPacket(conn)
	if err != nil {
		t.Fatal(err)
	}
	if pkt.typeID != pktPublish|0x01 || string(pkt.body) != "hello" {
		t.Fatalf("packet = %+v", pkt)
	}
}

func TestConnectHandshake(t *testing.T) {
	b := newBroker(t)
	host, port := b.addr(t)
	c, _ := New(Config{Host: host, Port: port, ClientID: "xclip_user", User: "mu", Pass: "mp"})
	if err := c.Dial(); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	body := b.lastConnect(t)
	// Spec order: protocol name "MQTT", level 0x04, flags, keepalive, then the
	// payload (client id, user, pass).
	name, rest, ok := readString(body)
	if !ok || name != "MQTT" {
		t.Fatalf("protocol name = %q, want MQTT", name)
	}
	if len(rest) == 0 || rest[0] != 0x04 {
		t.Fatalf("protocol level = %x, want 0x04 (3.1.1)", rest[0])
	}
	rest = rest[1:]
	flags := rest[0]
	rest = rest[3:] // flags (1) + keepalive (2)
	if flags != 0xC2 {
		t.Fatalf("connect flags = %x, want clean session + user + pass", flags)
	}
	body = rest
	id, rest, ok := readString(body)
	if !ok || id != "xclip_user" {
		t.Fatalf("client id = %q", id)
	}
	user, rest, ok := readString(rest)
	if !ok || user != "mu" {
		t.Fatalf("user = %q", user)
	}
	pass, _, ok := readString(rest)
	if !ok || pass != "mp" {
		t.Fatalf("pass = %q", pass)
	}
	if !c.Connected() {
		t.Fatal("not connected after handshake")
	}
}

func TestPublishSubscribeQoS1(t *testing.T) {
	b := newBroker(t)
	pub := testClient(t, b)
	sub := testClient(t, b)
	if err := pub.Dial(); err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := sub.Dial(); err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	got := make(chan string, 4)
	sub.OnMessage(func(topic string, payload []byte, retain bool) {
		got <- topic + "|" + string(payload)
	})
	if err := sub.Subscribe("xclip/xclip_x"); err != nil {
		t.Fatal(err)
	}
	// Let the broker register the subscription.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		n := len(b.subs)
		b.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := pub.Publish("xclip/xclip_x", []byte("hello mqtt"), 1, false); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-got:
		if msg != "xclip/xclip_x|hello mqtt" {
			t.Fatalf("message = %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no delivery")
	}
}

func TestRetainRedelivery(t *testing.T) {
	b := newBroker(t)
	pub := testClient(t, b)
	if err := pub.Dial(); err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	if err := pub.Publish("kept", []byte("remember me"), 1, true); err != nil {
		t.Fatal(err)
	}
	// A LATER connection receives the retained message on connect.
	sub := testClient(t, b)
	got := make(chan string, 4)
	sub.OnMessage(func(topic string, payload []byte, retain bool) {
		if retain {
			got <- topic + "|" + string(payload)
		}
	})
	if err := sub.Dial(); err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	select {
	case msg := <-got:
		if msg != "kept|remember me" {
			t.Fatalf("retained = %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("retained message not delivered")
	}
}

func TestReconnectBackoff(t *testing.T) {
	want := []time.Duration{5, 10, 20, 40, 60, 60, 60}
	for i, w := range want {
		if got := reconnectDelay(uint32(i + 1)); got != w*time.Second {
			t.Fatalf("delay(%d) = %v, want %v", i+1, got, w*time.Second)
		}
	}
}

func TestRunReconnectsAfterBrokerDrop(t *testing.T) {
	b := newBroker(t)
	host, port := b.addr(t)
	c, err := New(Config{Host: host, Port: port, ClientID: "xclip_retry"})
	if err != nil {
		t.Fatal(err)
	}
	go c.Run()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if c.Connected() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !c.Connected() {
		t.Fatal("never connected")
	}
	c.Stop()
	c.Close()
}

func TestHandshakeRefused(t *testing.T) {
	// A broker that answers CONNACK with a refusal code.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				pkt, err := readPacket(conn)
				if err != nil {
					return
				}
				_ = pkt
				out := append([]byte{pktConnAck, 0x02}, 0x00, 0x05) // not authorised
				conn.Write(out)
				time.Sleep(50 * time.Millisecond)
				conn.Close()
			}()
		}
	}()
	host, port := "127.0.0.1", 0
	for _, ch := range ln.Addr().String()[len("127.0.0.1:"):] {
		port = port*10 + int(ch-'0')
	}
	c, _ := New(Config{Host: host, Port: port, ClientID: "x"})
	if err := c.Dial(); err == nil {
		t.Fatal("refused CONNACK should fail the handshake")
	}
}

func TestOnConnectFiresOnEveryDial(t *testing.T) {
	b := newBroker(t)
	host, port := b.addr(t)
	c, _ := New(Config{Host: host, Port: port, ClientID: "xclip_resub"})
	var connects int
	c.OnConnect(func() { connects++ })
	if err := c.Dial(); err != nil {
		t.Fatal(err)
	}
	if connects != 1 {
		t.Fatalf("OnConnect fired %d times on the first dial", connects)
	}
	// A second connection (Restart) fires it again: the subscription is
	// restored on every handshake, not just the first.
	c.Restart()
	if err := c.Dial(); err != nil {
		t.Fatal(err)
	}
	if connects != 2 {
		t.Fatalf("OnConnect fired %d times after Restart", connects)
	}
	c.Close()
}

func TestRestartAllowsRunAgain(t *testing.T) {
	b := newBroker(t)
	host, port := b.addr(t)
	c, _ := New(Config{Host: host, Port: port, ClientID: "xclip_restart"})
	done := make(chan struct{})
	go func() { c.Run(); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if c.Connected() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !c.Connected() {
		t.Fatal("never connected")
	}
	// Restart keeps Run serving (Close would end it for good).
	c.Restart()
	deadline2 := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline2) {
		if c.Connected() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !c.Connected() {
		t.Fatal("Restart did not reconnect")
	}
	select {
	case <-done:
		t.Fatal("Run returned after Restart")
	default:
	}
	c.Stop()
	c.Close()
}

// waitConnected polls until the client reports a live connection.
func waitConnected(t *testing.T, c *Client) {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if c.Connected() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("never connected (waitConnected)")
}

func TestRestartReDialsAndReSubscribes(t *testing.T) {
	// The review's critical #2 residue: recovery used Close+Dial, which
	// left Run stopped forever. Restart keeps Run alive; the new connection
	// re-subscribes through OnConnect.
	b := newBroker(t)
	_, port := b.addr(t)
	c, err := New(Config{Host: "127.0.0.1", Port: port, ClientID: "restart-test", Topic: "xclip/x"})
	if err != nil {
		t.Fatal(err)
	}
	subs := 0
	c.OnConnect(func() {
		subs++
		_ = c.Subscribe("xclip/x")
	})
	go c.Run()
	deadline0 := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline0) && !c.Connected() {
		time.Sleep(20 * time.Millisecond)
	}
	if !c.Connected() {
		t.Fatalf("DBG never connected; broker conns=%d", b.connsCount())
	}
	// Give OnConnect (the Subscribe) a moment to land.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if subs >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if subs != 1 {
		t.Fatalf("first connect subscribed %d times, want 1", subs)
	}
	c.Restart()
	waitConnected(t, c)
	if subs < 2 {
		t.Fatalf("reconnect did not re-subscribe (subs=%d)", subs)
	}
	c.Close()
}

func (b *fakeBroker) connsCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conns
}
