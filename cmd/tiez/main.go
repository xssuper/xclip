// Command tiez is the TieZ clipboard manager, rewritten on Viva.
package main

import (
	"log"

	"tiez/internal/uiapp"
)

func main() {
	if err := uiapp.Run(uiapp.Options{}); err != nil {
		log.Fatal(err)
	}
}
