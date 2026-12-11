package uiapp

import "github.com/vivaui/viva/gfx"

// The row's three action glyphs, drawn as Lucide-style vector icons (24×24
// viewBox, stroke 2, round caps/joins) instead of emoji — emoji render at the
// system's whim and read as clashing coloured blobs next to the text. Each is
// stroked in the row's foreground tint by ui.Icon's Color.
//
// Paths are the Lucide originals (copy, arrow-up-to-line, trash-2), trimmed to
// the contours that matter at 16-18px.

var iconCopy = gfx.Icon{
	ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
	Commands: []gfx.PathCommand{
		// The back sheet: Lucide's copy rectangle with rounded corners.
		gfx.MoveTo(10, 8), gfx.LineTo(20, 8),
		gfx.QuadTo(22, 8, 22, 10), gfx.LineTo(22, 20),
		gfx.QuadTo(22, 22, 20, 22), gfx.LineTo(10, 22),
		gfx.QuadTo(8, 22, 8, 20), gfx.LineTo(8, 10),
		gfx.QuadTo(8, 8, 10, 8),
		gfx.ClosePath(),
		// The front sheet, offset up-left: only its free edges are drawn, as
		// the back sheet supplies the shared corner.
		gfx.MoveTo(4, 16),
		gfx.QuadTo(2, 16, 2, 14), gfx.LineTo(2, 4),
		gfx.QuadTo(2, 2, 4, 2), gfx.LineTo(14, 2),
		gfx.QuadTo(16, 2, 16, 4),
	},
}

var iconPin = gfx.Icon{
	ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
	Commands: []gfx.PathCommand{
		// "Pin to top": an up arrow under a rail. A thumbtack silhouette
		// turned into a bell at 18px; the arrow is unmistakable at that size.
		gfx.MoveTo(4, 4), gfx.LineTo(20, 4),
		gfx.MoveTo(12, 21), gfx.LineTo(12, 8),
		gfx.MoveTo(6.5, 13.5), gfx.LineTo(12, 8), gfx.LineTo(17.5, 13.5),
	},
}

var iconTrash = gfx.Icon{
	ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
	Commands: []gfx.PathCommand{
		// Lucide's "trash-2": lid, can, and the two inner ribs.
		gfx.MoveTo(3, 6), gfx.LineTo(5, 6), gfx.LineTo(21, 6),
		gfx.MoveTo(8, 6), gfx.LineTo(8, 4),
		gfx.QuadTo(8, 2, 10, 2), gfx.LineTo(14, 2),
		gfx.QuadTo(16, 2, 16, 4), gfx.LineTo(16, 6),
		gfx.MoveTo(19, 6), gfx.LineTo(18, 20),
		gfx.QuadTo(18, 22, 16, 22), gfx.LineTo(8, 22),
		gfx.QuadTo(6, 22, 6, 20), gfx.LineTo(5, 6),
		gfx.MoveTo(10, 11), gfx.LineTo(10, 17),
		gfx.MoveTo(14, 11), gfx.LineTo(14, 17),
	},
}

// iconClearSearch is Lucide's "x": the clear-search-box affordance.
var iconClearSearch = gfx.Icon{
	ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound,
	Commands: []gfx.PathCommand{
		gfx.MoveTo(18, 6), gfx.LineTo(6, 18),
		gfx.MoveTo(6, 6), gfx.LineTo(18, 18),
	},
}
