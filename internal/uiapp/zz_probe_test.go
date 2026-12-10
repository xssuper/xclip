package uiapp

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"tiez/internal/store"
)

func probePNG3(t *testing.T, dir string) string {
	path := filepath.Join(dir, "pic.png")
	img := image.NewNRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 9, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	_ = os.WriteFile(path, buf.Bytes(), 0o644)
	return path
}

func TestProbeImageLeads(t *testing.T) {
	m, s := newMain(t)
	path := probePNG3(t, t.TempDir())
	seed(t, s,
		store.Entry{ContentType: "image", Content: path, Preview: "pic.png", Timestamp: 2, CreatedAt: 2, SortAt: 2},
		store.Entry{ContentType: "text", Content: "a plain text entry", Preview: "a plain text entry", Timestamp: 1, CreatedAt: 1, SortAt: 1},
	)
	m.Refresh()
	page := ui.NewPage(ui.PageConfig{View: m.Page})
	d, err := app.NewDriver(ui.Configure(page, app.Config{Title: "T", Width: 760, Height: 520}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	for i, p := range d.Snapshot().Primitives {
		b := p.Bounds
		t.Logf("prim#%d kind=%v bounds=(%.0f,%.0f,%.0f,%.0f)", i, p.Kind, b.X, b.Y, b.Width, b.Height)
	}
}
