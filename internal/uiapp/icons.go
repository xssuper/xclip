package uiapp

import "github.com/vivaui/viva/gfx"

// Lucide-style vector icons (24×24 viewBox, stroke 2, round caps/joins) rather
// than emoji — emoji render at the system's whim and read as clashing coloured
// blobs next to the text. Each is stroked in the caller's tint by ui.Icon's
// Color, and the paths are the Lucide originals trimmed to the contours that
// matter at 16-18px.
//
// The row actions (copy / pin / delete) left this file for the row's context
// menu, which names them in text; only the toolbar's clear-search glyph stays.

// iconClearSearch is Lucide's "x": the clear-search-box affordance.
var iconClearSearch = gfx.Icon{
	ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
	Commands: []gfx.PathCommand{
		gfx.MoveTo(18, 6), gfx.LineTo(6, 18),
		gfx.MoveTo(6, 6), gfx.LineTo(18, 18),
	},
}
