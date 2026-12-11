// Package thumbs builds and caches the list's image thumbnails: decode
// png/jpeg/bmp/gif/webp, scale to at most 320px on the long side (XClip's
// THUMBNAIL_MAX_SIDE), cache as PNG under <data>/thumbs keyed by the source
// path's hash.
package thumbs

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/bmp"
	"golang.org/x/image/webp"

	"github.com/vivaui/viva/gfx"
)

// MaxSide is the longest edge of a thumbnail (XClip's THUMBNAIL_MAX_SIDE).
const MaxSide = 320

// FitWithin scales (width, height) to fit maxSide on the long side, keeping
// the aspect ratio; returns the scaled size.
func FitWithin(width, height, maxSide int) (int, int) {
	if width <= 0 || height <= 0 {
		// Callers lay out by width and divide by it: a 0 edge would reach
		// image.NewNRGBA as a zero-stride bitmap. Clamp to 1px.
		return max(width, 1), max(height, 1)
	}
	longest := max(width, height)
	if longest <= maxSide {
		return width, height
	}
	ratio := float64(maxSide) / float64(longest)
	return max(int(float64(width)*ratio), 1), max(int(float64(height)*ratio), 1)
}

// Thumbnail returns the bitmap for an image file, from the cache when present.
func Thumbnail(path string, maxSide int) (gfx.Bitmap, error) {
	if maxSide <= 0 {
		maxSide = MaxSide
	}
	cached, err := readCache(path, maxSide)
	if err == nil {
		return cached, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return gfx.Bitmap{}, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		// GIF and WebP need their own decoders registered; try them.
		img, err = decodeExtra(bytes.NewReader(data), path)
		if err != nil {
			return gfx.Bitmap{}, fmt.Errorf("thumbs: decode %s: %w", path, err)
		}
	}
	bounds := img.Bounds()
	w, h := FitWithin(bounds.Dx(), bounds.Dy(), maxSide)
	scaled := scale(img, w, h)
	bm := gfx.Bitmap{Pix: rawPixels(scaled), Width: w, Height: h, Stride: w * 4}
	_ = writeCache(path, maxSide, bm)
	return bm, nil
}

// RemoveCached deletes the thumbnail cache entry for a source path (the
// sweep calls it when an attachment goes away).
func RemoveCached(path string) {
	cachePath, err := cachePathFor(path, MaxSide)
	if err == nil {
		_ = os.Remove(cachePath)
	}
}

func decodeExtra(r io.Reader, path string) (image.Image, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".gif":
		return gif.Decode(r)
	case ".webp":
		return webp.Decode(r)
	case ".bmp":
		return bmp.Decode(r)
	default:
		return nil, fmt.Errorf("unsupported image")
	}
}

func scale(img image.Image, w, h int) image.Image {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), &image.Uniform{C: nrgbaWhite}, image.Point{}, draw.Src)
	// Nearest-neighbour is enough for thumbnails and needs no dependency.
	sb := img.Bounds()
	for y := 0; y < h; y++ {
		sy := sb.Min.Y + y*sb.Dy()/h
		for x := 0; x < w; x++ {
			sx := sb.Min.X + x*sb.Dx()/w
			out.Set(x, y, img.At(sx, sy))
		}
	}
	return out
}

var nrgbaWhite = color.NRGBA{R: 255, G: 255, B: 255, A: 255}

// rawPixels flattens an image to straight NRGBA bytes.
func rawPixels(img image.Image) []byte {
	b := img.Bounds()
	out := make([]byte, 0, b.Dx()*b.Dy()*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			out = append(out, c.R, c.G, c.B, c.A)
		}
	}
	return out
}

func cachePathFor(path string, maxSide int) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(abs))
	dir := filepath.Join(filepath.Dir(abs), ".thumbs")
	name := fmt.Sprintf("%x-%d.png", sum[:8], maxSide)
	return filepath.Join(dir, name), nil
}

// readCache loads the raw-NRGBA cache format: 16 bytes of little-endian
// (width, height) followed by the pixels.
func readCache(path string, maxSide int) (gfx.Bitmap, error) {
	cachePath, err := cachePathFor(path, maxSide)
	if err != nil {
		return gfx.Bitmap{}, err
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return gfx.Bitmap{}, err
	}
	if len(data) < 16 {
		return gfx.Bitmap{}, fmt.Errorf("thumbs: short cache")
	}
	w := int(binary.LittleEndian.Uint32(data[0:4]))
	h := int(binary.LittleEndian.Uint32(data[4:8]))
	pix := data[16:]
	if len(pix) != w*h*4 {
		return gfx.Bitmap{}, fmt.Errorf("thumbs: cache size mismatch")
	}
	return gfx.Bitmap{Pix: pix, Width: w, Height: h, Stride: w * 4}, nil
}

func writeCache(path string, maxSide int, bm gfx.Bitmap) error {
	cachePath, err := cachePathFor(path, maxSide)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return err
	}
	header := make([]byte, 16)
	binary.LittleEndian.PutUint32(header[0:4], uint32(bm.Width))
	binary.LittleEndian.PutUint32(header[4:8], uint32(bm.Height))
	return os.WriteFile(cachePath, append(header, bm.Pix...), 0o644)
}

// keep the unused-import warning honest for formats registered by image.Decode.
var (
	_ = jpeg.Decode
	_ = bmp.Decode
)
