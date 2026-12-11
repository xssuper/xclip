// Command xclip is the XClip clipboard manager, rewritten on Viva.
package main

import (
	"log"

	"xclip/internal/uiapp"
)

// version is set by release builds with -ldflags "-X main.version=v0.1.0";
// a binary built from a checkout carries the empty string and reports
// "devel" (uiapp.App.Version).
var version string

func main() {
	if err := uiapp.Run(uiapp.Options{Version: version}); err != nil {
		log.Fatal(err)
	}
}
