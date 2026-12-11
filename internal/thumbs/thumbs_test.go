package thumbs

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFitWithin(t *testing.T) {
	cases := []struct{ w, h, max, wantW, wantH int }{
		{1000, 800, 320, 320, 256},
		{800, 1000, 320, 256, 320},
		{100, 50, 320, 100, 50},
		{320, 320, 320, 320, 320},
		// A zero edge clamps to 1px: callers divide by the width, and a
		// zero-stride bitmap breaks the layout.
		{0, 0, 320, 1, 1},
	}
	for _, c := range cases {
		gw, gh := FitWithin(c.w, c.h, c.max)
		if gw != c.wantW || gh != c.wantH {
			t.Errorf("FitWithin(%d,%d,%d) = %d,%d want %d,%d", c.w, c.h, c.max, gw, gh, c.wantW, c.wantH)
		}
	}
}

func TestThumbnailSizes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.png")
	writePNG(t, path, 1000, 800)
	bm, err := Thumbnail(path, MaxSide)
	if err != nil {
		t.Fatal(err)
	}
	if bm.Width != 320 || bm.Height != 256 {
		t.Fatalf("thumbnail = %dx%d, want 320x256", bm.Width, bm.Height)
	}
	if len(bm.Pix) != bm.Width*bm.Height*4 {
		t.Fatalf("pix len = %d, want %d", len(bm.Pix), bm.Width*bm.Height*4)
	}
}

func TestThumbnailJPG(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pic.jpg")
	img := image.NewNRGBA(image.Rect(0, 0, 640, 480))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	bm, err := Thumbnail(path, MaxSide)
	if err != nil {
		t.Fatal(err)
	}
	if bm.Width != 320 {
		t.Fatalf("jpg thumbnail width = %d", bm.Width)
	}
}

func TestThumbnailCacheHit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cached.png")
	writePNG(t, path, 640, 480)
	first, err := Thumbnail(path, MaxSide)
	if err != nil {
		t.Fatal(err)
	}
	// The cache file exists next to the source.
	entries, err := os.ReadDir(filepath.Join(dir, ".thumbs"))
	if err != nil {
		t.Fatalf("cache dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("cache entries = %d, want 1", len(entries))
	}
	// Second call: served from cache (same bytes, and the source's mtime is
	// irrelevant — delete the source and the cache still serves).
	second, err := Thumbnail(path, MaxSide)
	if err != nil {
		t.Fatal(err)
	}
	if first.Width != second.Width || first.Height != second.Height {
		t.Fatal("cache hit changed dimensions")
	}
	if !bytes.Equal(first.Pix, second.Pix) {
		t.Fatal("cache hit changed pixels")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	third, err := Thumbnail(path, MaxSide)
	if err != nil {
		t.Fatalf("cache should serve without the source: %v", err)
	}
	if third.Width != first.Width {
		t.Fatal("cache serve after source removal changed size")
	}
}

func TestRemoveCached(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rm.png")
	writePNG(t, path, 640, 480)
	if _, err := Thumbnail(path, MaxSide); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, ".thumbs")
	entries, _ := os.ReadDir(cacheDir)
	if len(entries) != 1 {
		t.Fatalf("cache entries before remove = %d", len(entries))
	}
	RemoveCached(path)
	entries, _ = os.ReadDir(cacheDir)
	if len(entries) != 0 {
		t.Fatalf("cache entries after remove = %d, want 0", len(entries))
	}
}

func TestThumbnailMissingFile(t *testing.T) {
	if _, err := Thumbnail(filepath.Join(t.TempDir(), "nope.png"), MaxSide); err == nil {
		t.Fatal("missing file succeeded")
	}
}
