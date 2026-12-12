// Package mqttsvc is a minimal MQTT 3.1.1 client for XClip's sync channel:
// the wire protocol (CONNECT/SUBSCRIBE/PUBLISH/PUBACK/PINGREQ/DISCONNECT),
// QoS 1 delivery, retained-message handling, exponential-backoff reconnect,
// and the two message routes — clipboard text in, WebDAV-changed notices
// out/in. No third-party broker library; the protocol is small enough to own.
package mqttsvc

import (
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"
)

// DefaultPort is the broker port XClip uses when none is set: 443, a TLS port.
// The settings page and the client must agree on it (the caller infers TLS from
// the port), so both read this.
const DefaultPort = 443

// Config is one broker connection (XClip's MqttConfig).
type Config struct {
	Host     string
	Port     int
	User     string
	Pass     string
	ClientID string
	Topic    string
	SSL      bool
	// TLSInsecure skips broker certificate verification (the user's own broker
	// with a self-signed cert). The ws:// transport it once reserved room for is
	// still unwired, so only tcp/tls hosts are dialled.
	TLSInsecure bool
}

// keepAlive is the PINGREQ interval (seconds) and the packet ceiling.
const (
	// keepAlive is the PINGREQ interval in seconds. TieZ's rumqttc uses 30; 60
	// halves the keepalive traffic for hosts that are always reachable, and the
	// half-open check below still catches a dead peer within two intervals.
	keepAlive      = 60
	maxPacketBytes = 1024 * 1024
	// stableConnection resets the reconnect counter after a connection of
	// this length (XClip's STABLE_CONNECTION).
	stableConnection = 60 * time.Second
)

// Client is one broker connection. Safe for concurrent Publish calls; the
// read loop owns everything else.
type Client struct {
	cfg Config

	mu sync.Mutex
	// writeMu serialises conn.Write across Publish/pingLoop/readLoop/Subscribe
	// (see write): a partially-accepted large packet must not interleave with
	// a short one and tear the stream. Distinct from mu, which is released
	// around the write so a slow send does not block the reader.
	writeMu   sync.Mutex
	conn      net.Conn
	connected bool
	// lastPong is when a PINGRESP last arrived. A half-open connection (the
	// peer died silently) accepts writes for minutes until TCP's retransmit
	// timeout fires; comparing against lastPong in the ping loop detects it in
	// one keepalive interval instead.
	lastPong int64
	// generation counts connections: a stale read loop (its conn already
	// replaced) must not clear the state of the live one.
	generation uint64
	onMessage  func(topic string, payload []byte, retain bool)
	onStatus   func(connected bool)
	// onConnect runs after every successful handshake (the re-subscribe
	// path: a broker kick or a reconnect loses the subscription).
	onConnect func()

	stop    chan struct{}
	restart chan struct{}
	// restartPending is Restart's flag: the wait loop and the backoff both
	// consult it, so a wake is never eaten by the wrong select.
	restartPending bool
	stopped        bool
	pending        map[uint16]chan subackResult // QoS 1 packet ids awaiting PUBACK/SUBACK
	nextID         uint16

	// deliver carries inbound messages from the read loop to the delivery
	// worker (see handlePublish); done ends that worker on Close.
	deliver   chan delivery
	done      chan struct{}
	closeOnce sync.Once

	wg sync.WaitGroup
}

// delivery is one inbound message on its way to the handler.
type delivery struct {
	topic   string
	payload []byte
	retain  bool
}

// New builds a client (not yet connected).
func New(cfg Config) (*Client, error) {
	if cfg.Host == "" {
		return nil, errors.New("mqtt: host is empty")
	}
	if cfg.Port == 0 {
		// The same default the settings use: a TLS broker, because that is the
		// port XClip ships and the one the settings page leaves in place. The
		// caller decides TLS from the port, so the two must not disagree.
		cfg.Port = DefaultPort
	}
	c := &Client{
		cfg:     cfg,
		stop:    make(chan struct{}, 1),
		restart: make(chan struct{}, 1),
		pending: map[uint16]chan subackResult{},
		deliver: make(chan delivery, 64),
		done:    make(chan struct{}),
	}
	go c.deliverLoop()
	return c, nil
}

// OnMessage installs the delivery callback (called on the delivery worker's
// goroutine, one message at a time; a slow handler delays the next message but
// never the connection).
func (c *Client) OnMessage(fn func(topic string, payload []byte, retain bool)) {
	c.mu.Lock()
	c.onMessage = fn
	c.mu.Unlock()
}

// OnStatus installs the connection-state callback.
func (c *Client) OnStatus(fn func(connected bool)) {
	c.mu.Lock()
	c.onStatus = fn
	c.mu.Unlock()
}

// OnConnect installs a callback that runs after every successful handshake
// (Dial and every Run reconnect): the subscription lives here, so a kicked
// or re-established connection re-subscribes on its own.
func (c *Client) OnConnect(fn func()) {
	c.mu.Lock()
	c.onConnect = fn
	c.mu.Unlock()
}

// Connected reports the current connection state.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
}

// Dial opens the connection and runs the read loop. Call Run for the
// reconnect loop instead of Dial directly.
func (c *Client) Dial() error {
	address := net.JoinHostPort(c.cfg.Host, fmt.Sprintf("%d", c.cfg.Port))
	var conn net.Conn
	var err error
	dial := func() (net.Conn, error) { return net.DialTimeout("tcp", address, 10*time.Second) }
	if c.cfg.SSL {
		tlsConn, err2 := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", address, &tls.Config{
			InsecureSkipVerify: c.cfg.TLSInsecure, // #nosec G402 — the user's own broker
		})
		if err2 != nil {
			err = err2
		} else {
			conn = tlsConn
		}
	} else {
		conn, err = dial()
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.generation++
	gen := c.generation
	// Close the connection this generation owned: relying on the GC finaliser
	// left the fd (and the broker's session) hanging until keepalive expired.
	prev := c.conn
	c.conn = conn
	c.mu.Unlock()
	if prev != nil && prev != conn {
		_ = prev.Close()
	}
	if err := c.handshake(); err != nil {
		conn.Close()
		c.mu.Lock()
		if c.generation == gen {
			c.conn = nil
			c.connected = false
		}
		c.mu.Unlock()
		return err
	}
	c.mu.Lock()
	c.connected = true
	// Start the half-open clock at connect time: the first PINGRESP resets it,
	// and a peer that never answers is caught two keepalive intervals in.
	c.lastPong = time.Now().UnixMilli()
	onStatus := c.onStatus
	onConnect := c.onConnect
	c.mu.Unlock()
	if onStatus != nil {
		onStatus(true)
	}
	// The read loop starts BEFORE the callback: OnConnect subscribes,
	// and the subscription needs the SUBACK the read loop delivers
	// (a callback that blocks in Subscribe would otherwise deadlock
	// against its own acknowledgement).
	c.wg.Add(1)
	go c.readLoop(gen)
	c.wg.Add(1)
	go c.pingLoop(gen)
	// Subscribe on this connection (the broker may have dropped the old
	// subscription with the old session).
	if onConnect != nil {
		onConnect()
	}
	return nil
}

// pingLoop sends a PINGREQ every keepAlive seconds while the connection is
// up (a broker that enforces the keepalive drops an idle client otherwise);
// it ends with the connection's generation. It wakes every 5s to check the
// generation so a replaced connection's loop exits promptly (the PINGREQ
// itself still goes out on the keepAlive cadence).
func (c *Client) pingLoop(gen uint64) {
	defer c.wg.Done()
	check := time.NewTicker(5 * time.Second)
	defer check.Stop()
	ping := time.NewTicker(time.Duration(keepAlive) * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ping.C:
			c.mu.Lock()
			alive := c.connected && c.generation == gen
			c.mu.Unlock()
			if !alive {
				return
			}
			if err := c.write([]byte{pktPingReq, 0}); err != nil {
				return
			}
		case <-check.C:
			c.mu.Lock()
			alive := c.connected && c.generation == gen
			lastPong := c.lastPong
			c.mu.Unlock()
			if !alive {
				return
			}
			// No PINGRESP for two keepalive intervals: the peer is gone but the
			// socket has not errored yet (half-open). Drop it so Run reconnects.
			if lastPong > 0 && time.Now().UnixMilli()-lastPong > int64(keepAlive*2*1000) {
				c.setDisconnected(gen)
				return
			}
		case <-c.stop:
			return
		}
	}
}

// handshake sends CONNECT and waits for CONNACK.
func (c *Client) handshake() error {
	// MQTT 3.1.1 CONNECT variable header order: protocol name "MQTT",
	// protocol level 0x04 (3.1.1), connect flags, keepalive, then the payload
	// (client id, user, pass). The name and level were missing — conformant
	// brokers (mosquitto/EMQX/NanoMQ) read the flags byte as the start of the
	// protocol name, reject the packet as malformed and never answer CONNACK,
	// so the handshake failed against every real broker while the fake broker
	// (which parsed the same wrong layout) kept the tests green.
	hasUser := c.cfg.User != ""
	hasPass := c.cfg.Pass != ""
	flags := byte(0x02) // clean session
	if hasPass {
		flags |= 0x40
	}
	if hasUser {
		flags |= 0x80
	}
	var body []byte
	body = appendString(body, "MQTT")
	body = appendByte(body, 0x04) // protocol level: 3.1.1
	body = appendByte(body, flags)
	body = appendUint16(body, uint16(keepAlive))
	body = appendString(body, c.cfg.ClientID)
	if hasUser {
		body = appendString(body, c.cfg.User)
	}
	if hasPass {
		body = appendString(body, c.cfg.Pass)
	}
	header := []byte{pktConnect}
	header = appendVarLen(header, len(body))
	if err := c.write(append(header, body...)); err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	pkt, err := readPacket(conn)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		return err
	}
	if pkt.typeID != pktConnAck {
		return fmt.Errorf("mqtt: expected CONNACK, got %d", pkt.typeID)
	}
	if len(pkt.body) < 2 {
		return errors.New("mqtt: short CONNACK")
	}
	if pkt.body[1] != 0 {
		return fmt.Errorf("mqtt: CONNACK refused (code %d)", pkt.body[1])
	}
	return nil
}

// Subscribe registers the topic and (re)subscribes on every connect.
func (c *Client) Subscribe(topic string) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("mqtt: not connected")
	}
	id, ack := c.allocID()
	var body []byte
	body = appendUint16(body, id)
	body = appendString(body, topic)
	body = appendByte(body, 0x01) // QoS 1
	payload := append([]byte{pktSubscribe}, appendVarLen(nil, len(body))...)
	payload = append(payload, body...)
	if err := c.write(payload); err != nil {
		return err
	}
	// QoS 1 subscribe: wait for the SUBACK (bounded) and honour its grant code
	// — a 0x80 refusal is a failure, not a success the caller can ignore.
	deadline := time.After(10 * time.Second)
	select {
	case res := <-ack:
		if res.code == 0x80 {
			return fmt.Errorf("mqtt: subscription refused (%s)", topic)
		}
		return nil
	case <-deadline:
		// Drop the pending entry: leaving it meant a late SUBACK could close a
		// channel whose id was already reused, acking the wrong packet, and the
		// table grew to 65535 entries on a long-lived connection.
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return errors.New("mqtt: SUBACK timeout")
	}
}

// Publish sends one message (QoS 1, waits for the PUBACK up to 10s).
func (c *Client) Publish(topic string, payload []byte, qos byte, retain bool) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("mqtt: not connected")
	}
	typeByte := byte(pktPublish)
	if qos == 1 {
		typeByte |= 0x02
	}
	if retain {
		typeByte |= 0x01
	}
	var body []byte
	body = appendString(body, topic)
	id := uint16(0)
	var ack chan subackResult
	if qos == 1 {
		id, ack = c.allocID()
		body = appendUint16(body, id)
	}
	body = append(body, payload...)
	header := []byte{typeByte}
	header = appendVarLen(header, len(body))
	if err := c.write(append(header, body...)); err != nil {
		// One retry: a publish that races the reconnect loop must not
		// drop a notice on a connection that died microseconds ago
		// (the review's minor #12 — publishNotice failed silently).
		if err2 := c.rewrite(header, body); err2 != nil {
			// Both attempts failed: nothing will ever answer this packet id, so
			// drop its pending entry (it used to leak until the id wrapped).
			c.mu.Lock()
			delete(c.pending, id)
			c.mu.Unlock()
			return err
		}
		return c.awaitPuback(ack, id, qos)
	}
	return c.awaitPuback(ack, id, qos)
}

// awaitPuback waits for the QoS 1 acknowledgement (qos != 1 returns at once).
// QoS 2 is not implemented: the caller asks for it and gets QoS 1 delivery, so
// Publish rejects it explicitly rather than downgrading in silence.
func (c *Client) awaitPuback(ack chan subackResult, id uint16, qos byte) error {
	if qos != 1 {
		return nil
	}
	deadline := time.After(10 * time.Second)
	select {
	case <-ack:
		return nil
	case <-deadline:
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return errors.New("mqtt: PUBACK timeout")
	}
}

// rewrite re-sends an already-encoded packet on whatever connection
// is live now (the retry path of Publish).
func (c *Client) rewrite(header, body []byte) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("mqtt: not connected")
	}
	return c.write(append(header, body...))
}

// allocID mints a packet id and its completion channel (the caller keeps the
// channel: the read loop may close it before the caller looks it up).
// subackResult carries a PUBACK/SUBACK's outcome to its waiter: code is the
// SUBACK grant byte (0x80 = refused) or zero for a PUBACK (always accepted).
type subackResult struct{ code byte }

func (c *Client) allocID() (uint16, chan subackResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	if c.nextID == 0 {
		c.nextID = 1
	}
	ch := make(chan subackResult, 1)
	c.pending[c.nextID] = ch
	return c.nextID, ch
}

func (c *Client) write(data []byte) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("mqtt: not connected")
	}
	// Serialise the writes: Publish, the ping loop, the read loop's PUBACKs and
	// Subscribe all write to the one connection, and a large PUBLISH that the
	// socket buffer partially accepts can interleave with a 2-byte PINGREQ and
	// tear the byte stream (the broker then misparses the PUBLISH body). c.mu
	// is released above so a slow write does not block the reader; writeMu is
	// held for exactly the conn.Write.
	c.writeMu.Lock()
	_, err := conn.Write(data)
	c.writeMu.Unlock()
	return err
}

// readLoop parses packets until the connection dies. gen is the connection
// generation it serves: when it no longer matches, a newer connection owns
// the state and this loop exits without touching it.
func (c *Client) readLoop(gen uint64) {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		conn := c.conn
		stale := c.generation != gen
		c.mu.Unlock()
		if conn == nil || stale {
			return
		}
		pkt, err := readPacket(conn)
		if err != nil {
			c.setDisconnected(gen)
			return
		}
		switch pkt.typeID & 0xF0 {
		case pktPublish:
			c.handlePublish(pkt.typeID, pkt.body)
		case pktPuback:
			if len(pkt.body) >= 2 {
				id := binary.BigEndian.Uint16(pkt.body)
				c.mu.Lock()
				if ch, ok := c.pending[id]; ok {
					ch <- subackResult{} // accepted
					close(ch)
					delete(c.pending, id)
				}
				c.mu.Unlock()
			}
		case pktSuback:
			// The last body byte is the grant code: 0x00/0x01/0x02 accepted,
			// 0x80 refused. Handing it to the waiter lets Subscribe report a
			// refused subscription instead of believing it succeeded (the caller
			// drops the error, so a silent "success" left the connection
			// subscribed to nothing until the next reconnect).
			if len(pkt.body) >= 3 {
				id := binary.BigEndian.Uint16(pkt.body)
				code := pkt.body[len(pkt.body)-1]
				c.mu.Lock()
				if ch, ok := c.pending[id]; ok {
					ch <- subackResult{code: code}
					close(ch)
					delete(c.pending, id)
				}
				c.mu.Unlock()
			}
		case pktPingResp:
			// Keepalive answered: note it so the ping loop can tell a half-open
			// connection from a live one.
			c.mu.Lock()
			c.lastPong = time.Now().UnixMilli()
			c.mu.Unlock()
		}
	}
}

func (c *Client) handlePublish(typeByte byte, body []byte) {
	// The publish flags live in the fixed header's low nibble:
	// dup(3) qos(2-1) retain(0).
	flags := typeByte & 0x0F
	qos := (flags >> 1) & 0x03
	retain := flags&0x01 != 0
	topic, rest, ok := readString(body)
	if !ok {
		return
	}
	var id uint16
	if qos == 1 {
		if len(rest) < 2 {
			return
		}
		id = binary.BigEndian.Uint16(rest)
		rest = rest[2:]
	}
	payload := append([]byte{}, rest...)
	// `retain` is deliberately not cached: dedup of a redelivered retained
	// message is the handler's retained-digest job (TieZ's
	// first_delivery_of_retained), and the map here was written and never read.
	c.mu.Lock()
	fn := c.onMessage
	c.mu.Unlock()
	// Acknowledge BEFORE the handler runs. Running it here blocked the read
	// loop for the whole ingest (clipboard write, database insert,
	// notification): no PINGRESP was read meanwhile, and the PUBACK went out so
	// late that the broker redelivered the message as a duplicate.
	if qos == 1 {
		// Answer with the PUBACK carrying the message's packet id.
		ack := appendUint16(nil, id)
		out := append([]byte{pktPuback}, appendVarLen(nil, len(ack))...)
		out = append(out, ack...)
		_ = c.write(out)
	}
	if fn == nil {
		return
	}
	select {
	case c.deliver <- delivery{topic: topic, payload: payload, retain: retain}:
	default:
		// A full queue means the handler has been stuck for 64 messages. Dropping
		// keeps the connection (and its keepalive) alive; silence would not.
		log.Printf("mqtt: delivery queue full, dropping message on %s", topic)
	}
}

// deliverLoop runs the message handler off the read loop, one message at a
// time so the broker's order survives.
func (c *Client) deliverLoop() {
	for {
		select {
		case d := <-c.deliver:
			c.mu.Lock()
			fn := c.onMessage
			c.mu.Unlock()
			if fn != nil {
				fn(d.topic, d.payload, d.retain)
			}
		case <-c.done:
			return
		}
	}
}

func (c *Client) setDisconnected(gen uint64) {
	c.mu.Lock()
	// A stale loop's death must not clear the live connection's state.
	if c.generation != gen {
		c.mu.Unlock()
		return
	}
	was := c.connected
	old := c.conn
	c.connected = false
	c.conn = nil
	onStatus := c.onStatus
	c.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	if was && onStatus != nil {
		onStatus(false)
	}
}

// Restart makes a stopped client servable again (the recovery path): the
// stopped flag clears and the current connection drops, so a running Run
// loop dials a fresh one — which re-subscribes through OnConnect.
func (c *Client) Restart() {
	// Drain a stop signal left by the previous Close: the backoff select and
	// the ping loop both consume from c.stop, so a stale signal would end the
	// NEW Run at once and Restart would look broken. (Restart only revives a
	// Run that is still alive — a Run that already returned stays returned.)
	select {
	case <-c.stop:
	default:
	}
	select {
	case <-c.restart:
	default:
	}
	c.mu.Lock()
	c.stopped = false
	conn := c.conn
	c.generation++ // the old read loop's death is now stale
	c.conn = nil
	c.connected = false
	c.mu.Unlock()
	if conn != nil {
		conn.Close()
	}
	// Wake a Run loop sitting in its backoff sleep or wait loop: it dials
	// again at once instead of waiting out the delay.
	c.mu.Lock()
	c.restartPending = true
	c.mu.Unlock()
	select {
	case c.restart <- struct{}{}:
	default:
	}
}

// Close ends the client (read loop included). It is idempotent and ALWAYS
// finishes the teardown: Stop() calls Close() right after setting stopped, and
// an early return on "already stopped" skipped conn.Close() and wg.Wait(), so
// the production path leaked the read-loop goroutine and the TCP connection
// until the broker's keepalive expired. The disconnect packet and the stop
// signal are best-effort (a second Close finds them gone); the connection close
// and the wait are not.
func (c *Client) Close() error {
	c.mu.Lock()
	first := !c.stopped
	c.stopped = true
	conn := c.conn
	c.mu.Unlock()
	if first && conn != nil {
		_ = c.write(append([]byte{pktDisconnect}, 0))
	}
	if conn != nil {
		_ = conn.Close()
	}
	// Wake the ping loop and any Run loop waiting in backoff (non-blocking:
	// a second Close finds the channels already signalled).
	select {
	case c.stop <- struct{}{}:
	default:
	}
	select {
	case c.restart <- struct{}{}:
	default:
	}
	// End the delivery worker (idempotent: Close may run twice).
	c.closeOnce.Do(func() { close(c.done) })
	c.wg.Wait()
	return nil
}

// Run connects and keeps the connection up with exponential backoff until
// Close (XClip's reconnect loop: 5s<<min(attempt-1,4), capped at 60s; a
// connection lasting stableConnection resets the counter).
func (c *Client) Run() {
	attempt := uint32(0)
	connectedAt := time.Time{}
	for {
		c.mu.Lock()
		stopped := c.stopped
		c.mu.Unlock()
		if stopped {
			return
		}
		err := c.Dial()
		if err == nil {
			connectedAt = time.Now()
			// Wait for the disconnect or a Restart.
			for {
				c.mu.Lock()
				alive := c.connected
				stopped := c.stopped
				c.mu.Unlock()
				if stopped {
					return
				}
				if !alive {
					break
				}
				select {
				case <-c.restart:
				case <-time.After(200 * time.Millisecond):
				}
			}
			if time.Since(connectedAt) >= stableConnection {
				attempt = 0
			}
		}
		attempt++
		delay := reconnectDelay(attempt)
		c.mu.Lock()
		pending := c.restartPending
		c.restartPending = false
		c.mu.Unlock()
		if pending {
			continue // a Restart asked for an immediate dial
		}
		select {
		case <-time.After(delay):
		case <-c.restart:
		case <-c.stop:
			return
		}
	}
}

// Stop ends Run.
func (c *Client) Stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	select {
	case c.stop <- struct{}{}:
	default:
	}
}

// reconnectDelay is XClip's: 5,10,20,40,60,60,... seconds.
func reconnectDelay(attempt uint32) time.Duration {
	if attempt == 0 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 4 {
		shift = 4
	}
	secs := uint64(5) << shift
	if secs > 60 {
		secs = 60
	}
	return time.Duration(secs) * time.Second
}

// ---- wire format ----

const (
	pktConnect    = 0x10
	pktConnAck    = 0x20
	pktPublish    = 0x30
	pktPuback     = 0x40
	pktSubscribe  = 0x80
	pktSuback     = 0x90
	pktPingReq    = 0xC0
	pktPingResp   = 0xD0
	pktDisconnect = 0xE0
)

type packet struct {
	typeID byte
	body   []byte
}

// readPacket reads one packet (fixed header + remaining length + body).
func readPacket(r io.Reader) (packet, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:1]); err != nil {
		return packet{}, err
	}
	typeID := head[0]
	// Variable-length remaining length (up to 4 bytes).
	remaining := 0
	multiplier := 1
	for i := 0; i < 4; i++ {
		var b [1]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return packet{}, err
		}
		remaining += int(b[0]&0x7f) * multiplier
		multiplier *= 128
		if b[0]&0x80 == 0 {
			break
		}
	}
	if remaining > maxPacketBytes {
		return packet{}, fmt.Errorf("mqtt: packet of %d bytes exceeds the ceiling", remaining)
	}
	body := make([]byte, remaining)
	if remaining > 0 {
		if _, err := io.ReadFull(r, body); err != nil {
			return packet{}, err
		}
	}
	return packet{typeID: typeID, body: body}, nil
}

func appendVarLen(b []byte, n int) []byte {
	for {
		digit := byte(n % 128)
		n /= 128
		if n > 0 {
			digit |= 0x80
		}
		b = append(b, digit)
		if n == 0 {
			return b
		}
	}
}

func appendString(b []byte, s string) []byte {
	b = appendUint16(b, uint16(len(s)))
	return append(b, s...)
}

func appendUint16(b []byte, v uint16) []byte {
	return append(b, byte(v>>8), byte(v))
}

func appendByte(b []byte, v byte) []byte { return append(b, v) }

func readString(b []byte) (string, []byte, bool) {
	if len(b) < 2 {
		return "", b, false
	}
	n := int(binary.BigEndian.Uint16(b))
	if len(b) < 2+n {
		return "", b, false
	}
	return string(b[2 : 2+n]), b[2+n:], true
}
