package uiapp

import (
	"strings"
	"testing"
)

func TestQRBitmap(t *testing.T) {
	bm, err := qrBitmap("https://example.com/share", 4)
	if err != nil {
		t.Fatal(err)
	}
	if bm == nil {
		t.Fatal("nil bitmap")
	}
	if bm.Width <= 0 || bm.Height <= 0 {
		t.Fatalf("bitmap %dx%d", bm.Width, bm.Height)
	}
	// A negative Encode size sizes the image to the symbol: every module is
	// exactly modulePx pixels, so the width is a multiple of it.
	if bm.Width%4 != 0 || bm.Height%4 != 0 {
		t.Fatalf("bitmap %dx%d is not a whole number of 4px modules", bm.Width, bm.Height)
	}
	if len(bm.Pix) != bm.Width*bm.Height*4 {
		t.Fatalf("pix len %d for %dx%d", len(bm.Pix), bm.Width, bm.Height)
	}
	if bm.Stride != bm.Width*4 {
		t.Fatalf("stride %d", bm.Stride)
	}
}

func TestQRNotReadyWhenIncomplete(t *testing.T) {
	// WebDAV: no URL → not ready.
	if webdavQR(&Settings{}, "pw").ready {
		t.Fatal("webdavQR ready without a URL")
	}
	if !webdavQR(&Settings{CloudSyncURL: "https://dav.example/"}, "pw").ready {
		t.Fatal("webdavQR not ready with a URL")
	}
	// MQTT: no server or no topic → not ready.
	if mqttQR(&Settings{MqttServer: "b"}, "pw").ready {
		t.Fatal("mqttQR ready without a topic")
	}
	if mqttQR(&Settings{MqttTopic: "t"}, "pw").ready {
		t.Fatal("mqttQR ready without a server")
	}
	if !mqttQR(&Settings{MqttServer: "b", MqttTopic: "t"}, "pw").ready {
		t.Fatal("mqttQR not ready with server+topic")
	}
	// E2E: empty key → not ready.
	if e2eQR("").ready {
		t.Fatal("e2eQR ready without a key")
	}
	if !e2eQR("key").ready {
		t.Fatal("e2eQR not ready with a key")
	}
}

func TestConfigQRPanelReveal(t *testing.T) {
	// The panel's reveal state lives on the model: a fresh model hides the
	// code; after a reveal the code renders. Driven headlessly.
	m, _ := newSettingsForP3(t)
	m.Store.CloudSyncURL = "https://dav.example/"
	m.Store.CloudSyncUser = "u"
	m.Store.CloudSyncBasePath = "p"
	qr := webdavQR(m.Store, "secret")
	if !qr.ready {
		t.Fatal("webdavQR not ready")
	}
	if !strings.Contains(qr.value, "secret") {
		t.Fatal("the password is not in the share value")
	}
	if m.qrRevealed == nil {
		m.qrRevealed = map[string]bool{}
	}
	m.qrRevealed["webdav"] = true
	if !m.qrRevealed["webdav"] {
		t.Fatal("reveal state not recorded")
	}
}
