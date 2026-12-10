//go:build !windows

package uiapp

import (
	"os"
	"path/filepath"
	"runtime"
)

func appDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support"), nil
	default:
		return filepath.Join(home, ".local", "share"), nil
	}
}

// machineGUID has no registry off Windows: the hostname stands in.
func machineGUID() (string, bool, error) {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "", false, err
	}
	return host, true, nil
}
