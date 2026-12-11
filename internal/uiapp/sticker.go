package uiapp

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"tiez/internal/i18n"
	"tiez/internal/store"
	"tiez/internal/thumbs"
)

// StickerModel is the desktop sticker window: an image pinned on top of every
// other window, frameless, closed by Esc or a double click (TieZ's
// PinStickerWindow). The app opens one per image entry.
type StickerModel struct {
	Store   *store.Store
	Entry   store.Entry
	OnClose func()
	// window is the sticker's own window (openSticker wires Close to OnClose);
	// a headless test leaves it nil.
	window *app.Window
}

// NewStickerModel builds the sticker for an entry.
func NewStickerModel(s *store.Store, e store.Entry) *StickerModel {
	return &StickerModel{Store: s, Entry: e}
}

// Page declares the sticker window: the image centred, the close hint under
// it. A double click anywhere closes (TieZ's close_sticker).
func (m *StickerModel) Page(c ui.C) {
	ui.Column(c).Fill().Items(ui.Center).Gap(8).Children(func() {
		if bm := stickerBitmap(m.Entry); bm != nil {
			ui.Image(c, *bm)
		} else {
			ui.Text(c, i18n.T("emoji_favorites_empty")).Muted()
		}
		ui.Text(c, i18n.T("close_sticker")).Muted().FontSize(11)
		// A double click closes the sticker (TieZ's Esc / double-click).
		if ui.Button(c, "").Ghost().DoubleClicked() && m.OnClose != nil {
			m.OnClose()
		}
	})
}

// stickerBitmap renders the entry's image (the thumbnail cache), nil when the
// entry is not an image or its file is gone.
func stickerBitmap(e store.Entry) *ui.Bitmap {
	if e.ContentType != "image" || e.Content == "" {
		return nil
	}
	bm, err := thumbs.Thumbnail(e.Content, thumbs.MaxSide)
	if err != nil {
		return nil
	}
	return &bm
}

// openSticker pins an image entry to the desktop in a frameless, always-on-top
// window (TieZ's openPinStickerWindow). A non-image entry is a no-op.
func (a *App) openSticker(e store.Entry) {
	if e.ContentType != "image" || e.Content == "" {
		return
	}
	model := NewStickerModel(a.Store, e)
	_, err := ui.OpenWindow(a.app, app.Config{
		Title:     "TieZ Sticker",
		Width:     420,
		Height:    320,
		MinWidth:  160,
		MinHeight: 120,
	}, ui.PageConfig{View: model.Page, FollowSystemTheme: true})
	if err != nil {
		return
	}
	a.stickers = append(a.stickers, model)
	model.OnClose = func() {
		// Drop the model; the window closes itself through its Close.
		for i, sm := range a.stickers {
			if sm == model {
				a.stickers = append(a.stickers[:i], a.stickers[i+1:]...)
				break
			}
		}
	}
}
