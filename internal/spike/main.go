// Package spike proves the XClip-rewrite toolchain end to end on Windows:
// a Viva window declared with ui, driven headlessly by a test — no WebView,
// no Rust, no npm.
package spike

import (
	"fmt"
	"log"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

type model struct{ n int }

func (m *model) page(c ui.C) {
	ui.Column(c).Fill().Pad(24).Gap(12).Children(func() {
		ui.Text(c, "xclip-rewrite spike").FontSize(20).Bold()
		ui.Text(c, fmt.Sprintf("count: %d", m.n)).FontSize(28)
		if ui.Button(c, "count").Clicked() {
			m.n++
		}
	})
}

func main() {
	m := &model{}
	if err := ui.Run(app.Config{Title: "xclip-rewrite spike", Width: 480, Height: 300}, ui.PageConfig{View: m.page}); err != nil {
		log.Fatal(err)
	}
}
