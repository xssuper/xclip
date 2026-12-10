package uiapp

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tiez/internal/stablehash"
)

// favoritesDir is where favourite images live: <data>/emoji_favorites.
func favoritesDir(dataDir string) string {
	return filepath.Join(dataDir, "emoji_favorites")
}

// saveFavoriteBytes stores an image content-addressed as fav_<hash>.<ext>,
// deduplicated by name (TieZ's save_emoji_favorite_bytes_to_dir; its
// DefaultHasher is the same SipHash-1-3 as stablehash).
func saveFavoriteBytes(dataDir string, data []byte, ext string) (string, error) {
	dir := favoritesDir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	ext = normaliseFavExt(ext)
	name := "fav_" + hexOf(stablehash.Bytes(data)) + "." + ext
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func normaliseFavExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "gif":
		return "gif"
	case "jpg", "jpeg":
		return "jpg"
	case "webp":
		return "webp"
	case "bmp":
		return "bmp"
	default:
		return "png"
	}
}

func hexOf(v uint64) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 16)
	for i := 15; i >= 0; i-- {
		out[i] = digits[v&0xf]
		v >>= 4
	}
	return string(out)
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
