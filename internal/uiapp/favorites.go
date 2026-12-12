package uiapp

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"xclip/internal/stablehash"
)

// favoritesDir is where favourite images live: <data>/emoji_favorites.
func favoritesDir(dataDir string) string {
	return filepath.Join(dataDir, "emoji_favorites")
}

// saveFavoriteBytes stores an image content-addressed as fav_<hash>.<ext>,
// deduplicated by name (XClip's save_emoji_favorite_bytes_to_dir; its
// DefaultHasher is the same SipHash-1-3 as stablehash).
func saveFavoriteBytes(dataDir string, data []byte, ext string) (string, error) {
	dir := favoritesDir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	normalised := normaliseFavExt(ext)
	if normalised == "" {
		// The message names the extension the caller passed, not the empty
		// string normalisation returned.
		return "", fmt.Errorf("favorites: unsupported image type %q", ext)
	}
	name := "fav_" + hexOf(stablehash.Bytes(data)) + "." + normalised
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// normaliseFavExt is XClip's normalize_image_ext: png/jpg/webp/gif/
// avif, and an unknown extension is REJECTED ("" — the caller
// treats it as unsupported), not defaulted to png.
func normaliseFavExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "png":
		return "png"
	case "jpg", "jpeg":
		return "jpg"
	case "webp":
		return "webp"
	case "gif":
		return "gif"
	case "avif":
		return "avif"
	default:
		return ""
	}
}

// hexOf is Rust's format!("{:x}", hash): variable-length lowercase
// hex, no zero padding (the review's minor #15 — the padded form
// never matched a XClip favourites directory).
func hexOf(v uint64) string {
	return strconv.FormatUint(v, 16)
}

// favoritePathsIn lists the favourite images in a directory, sorted.
func favoritePathsIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		paths = append(paths, filepath.Join(dir, e.Name()))
	}
	sort.Strings(paths)
	return paths, nil
}

func removeFile(path string) error {
	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
