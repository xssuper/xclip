//go:build windows

package uiapp

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

func appDataDir() (string, error) {
	if dir := os.Getenv("APPDATA"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "AppData", "Roaming"), nil
}

// machineGUID reads the Windows MachineGuid registry value (the stable
// per-install identity XClip's anon_id derives from).
func machineGUID() (string, bool, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE)
	if err != nil {
		return "", false, err
	}
	defer key.Close()
	value, _, err := key.GetStringValue("MachineGuid")
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}
