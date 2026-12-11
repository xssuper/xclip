// Command xclip is the XClip clipboard manager, rewritten on Viva.
package main

import (
	"log"

	"github.com/vivaui/viva/app"

	"xclip/internal/uiapp"
)

// version is set by release builds with -ldflags "-X main.version=v0.1.0";
// a binary built from a checkout carries the empty string and reports
// "devel" (uiapp.App.Version).
var version string

func main() {
	// A panic in a window's event handler is recovered by viva and reported as a
	// fault; print its stack so a crash names the declaration that came late.
	app.SetFaultHandler(func(f app.Fault) {
		log.Printf("fault in %s: %s\n%s", f.Where, f.Message, f.Stack)
	})
	if err := uiapp.Run(uiapp.Options{Version: version}); err != nil {
		log.Fatal(err)
	}
}
