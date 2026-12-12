package uiapp

import (
	"bytes"
	"encoding/json"
	"image/png"
	"strings"

	qr "github.com/skip2/go-qrcode"

	"github.com/vivaui/viva/ui"
)

// qrModulePx is how many pixels one QR module is drawn at. A negative Encode
// size makes go-qrcode size the image to the symbol itself (module count ×
// this), so every module is a crisp square; a fixed pixel size that does not
// divide the symbol renders modules of uneven widths.
const qrModulePx = 4

// qrBitmap encodes content as a QR code and returns it as a gfx.Bitmap (the
// same straight-NRGBA convention thumbs uses, so ui.Image renders it).
func qrBitmap(content string, modulePx int) (*ui.Bitmap, error) {
	if modulePx <= 0 {
		modulePx = qrModulePx
	}
	data, err := qr.Encode(content, qr.Medium, -modulePx)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	pix := make([]byte, 0, w*h*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.At(x, y)
			r, g, bl, a := c.RGBA()
			pix = append(pix, byte(r>>8), byte(g>>8), byte(bl>>8), byte(a>>8))
		}
	}
	bm := ui.Bitmap{Pix: pix, Width: w, Height: h, Stride: w * 4}
	return &bm, nil
}

// configQR is one share-code's readiness and payload: a code only renders
// when the configuration it carries is complete (a half-filled group shows the
// empty hint instead of a code that would import nothing useful).
type configQR struct {
	ready bool
	value string
}

// webdavQR is the WebDAV group's share code: url + user + base path + password
// as JSON (XClip's ConfigShareQr value). Not ready without a URL.
func webdavQR(st *Settings, pass string) configQR {
	if st == nil || st.CloudSyncURL == "" {
		return configQR{}
	}
	v, _ := json.Marshal(map[string]string{
		"url":       st.CloudSyncURL,
		"user":      st.CloudSyncUser,
		"base_path": st.CloudSyncBasePath,
		"password":  pass,
	})
	return configQR{ready: true, value: string(v)}
}

// mqttQR is the MQTT group's share code: server + port + topic + user +
// password. Not ready without a server or a topic.
func mqttQR(st *Settings, pass string) configQR {
	if st == nil || st.MqttServer == "" || st.MqttTopic == "" {
		return configQR{}
	}
	v, _ := json.Marshal(map[string]any{
		"server":   st.MqttServer,
		"port":     st.MqttPort,
		"topic":    st.MqttTopic,
		"user":     st.MqttUser,
		"password": pass,
	})
	return configQR{ready: true, value: string(v)}
}

// e2eQR is the E2E key's share code. Not ready without a key.
func e2eQR(key string) configQR {
	if key == "" {
		return configQR{}
	}
	return configQR{ready: true, value: key}
}

// configQRPanel renders one share-code panel: the empty hint while the code
// is not ready, a reveal button until it is shown (the code carries the
// password, so it never appears just because the panel is open — XClip's
// ConfigShareQr), and the code plus its hint once revealed. The reveal state
// lives on the model (m.qrRevealed) so a repaint keeps it.
func (m *SettingsModel) configQRPanel(c ui.C, id string, qr configQR, titleKey, hintKey, emptyKey string) {
	ui.Text(c, i18nT(titleKey)).Muted().FontSize(12)
	if !qr.ready {
		ui.Text(c, i18nT(emptyKey)).Muted().FontSize(11)
		return
	}
	if !m.qrRevealed[id] {
		if ui.Button(c, i18nT("config_qr_reveal")).Ghost().Clicked() {
			if m.qrRevealed == nil {
				m.qrRevealed = map[string]bool{}
			}
			m.qrRevealed[id] = true
		}
		ui.Text(c, i18nT("config_qr_reveal_hint")).Muted().FontSize(11)
		return
	}
	// The code is encoded once per payload: the settings window repaints on
	// every clipboard capture, and encoding a QR per paint is a full symbol
	// build plus a PNG decode.
	bm, cached := m.qrCache[qr.value]
	if !cached {
		var err error
		bm, err = qrBitmap(qr.value, qrModulePx)
		if err == nil {
			if m.qrCache == nil {
				m.qrCache = map[string]*ui.Bitmap{}
			}
			m.qrCache[qr.value] = bm
		} else {
			// An over-long payload cannot be encoded: say so, instead of leaving
			// an empty gap under the reveal button.
			ui.Text(c, strings.ReplaceAll(i18nT("config_qr_encode_failed"), "{e}", err.Error())).Muted().FontSize(11)
		}
	}
	if bm != nil {
		// Without a size viva lays an image out at 16×16 and the code is an
		// unreadable smudge.
		ui.Image(c, *bm).Size(float32(bm.Width), float32(bm.Height))
	}
	ui.Text(c, i18nT(hintKey)).Muted().FontSize(11)
}
