// Command xclip is the XClip clipboard manager, rewritten on Viva.
package main

import (
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/vivaui/viva/app"

	"xclip/internal/uiapp"
)

// version is set by release builds with -ldflags "-X main.version=v0.1.0";
// a binary built from a checkout carries the empty string and reports
// "devel" (uiapp.App.Version).
var version string

func main() {
	// A GUI app has no console, so log.Printf vanishes into the void: mirror the
	// standard logger into a file next to the data so a "nothing happens on the
	// shortcut" report can be diagnosed from the log alone. Best-effort — a
	// failure to open it leaves the console path as-is.
	if path := startupLogPath(); path != "" {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); err == nil {
			defer f.Close()
			log.SetOutput(io.MultiWriter(os.Stderr, f))
			log.Printf("=== xclip %s starting, log at %s ===", versionOrDevel(), path)
		}
	}

	// A panic in a window's event handler is recovered by viva and reported as a
	// fault; print its stack so a crash names the declaration that came late.
	app.SetFaultHandler(func(f app.Fault) {
		log.Printf("fault in %s: %s\n%s", f.Where, f.Message, f.Stack)
	})
	if err := uiapp.Run(uiapp.Options{Version: version}); err != nil {
		log.Fatal(err)
	}
	log.Printf("=== xclip exited cleanly ===")
}

// versionOrDevel is the version string for the startup log's header.
func versionOrDevel() string {
	if version == "" {
		return "devel"
	}
	return version
}

// startupLogPath is the log file beside the app's data directory (the same
// place the store lives), or "" when the home directory cannot be resolved.
func startupLogPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "AppData", "Roaming", "xclip", "xclip-startup.log")
}
