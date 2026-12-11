package main

import (
	"fmt"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

type model struct{ n int }

func (m *model) page(c ui.C) {
	ui.Column(c).Fill().Pad(24).Gap(12).Children(func() {
		ui.Text(c, fmt.Sprintf("spike %d", m.n)).FontSize(20)
		if ui.Button(c, "count").Clicked() {
			m.n++
		}
	})
}

func main() {
	m := &model{}
	if err := ui.Run(app.Config{Title: "xclip-rewrite spike", Width: 480, Height: 280}, ui.PageConfig{View: m.page}); err != nil {
		fmt.Println("err:", err)
	}
}
