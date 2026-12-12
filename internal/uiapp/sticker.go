package uiapp

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"xclip/internal/i18n"
	"xclip/internal/imps"
	"xclip/internal/store"
	"xclip/internal/thumbs"
	"xclip/internal/xfer"
)

// StickerModel is the desktop sticker window: an image pinned on top of every
// other window, frameless, closed by Esc or a double click (XClip's
// PinStickerWindow). The app opens one per image entry.
type StickerModel struct {
	Store   *store.Store
	Entry   store.Entry
	OnClose func()
	// window is the sticker's own window (openSticker wires Close to OnClose);
	// a headless test leaves it nil.
	window *app.Window
	// size is the window's content area, which the image is fitted to; zero
	// until the window reports one (the declared size stands in).
	size gfx.Size
}

// stickerDeclaredSize is the sticker's declared content size (openSticker).
var stickerDeclaredSize = gfx.Size{Width: 420, Height: 320}

// stickerChrome is the height the close hint and the gap under the image take
// out of the window; stickerPad is the margin left at each side.
const (
	stickerChrome = 32
	stickerPad    = 8
)

// NewStickerModel builds the sticker for an entry.
func NewStickerModel(s *store.Store, e store.Entry) *StickerModel {
	return &StickerModel{Store: s, Entry: e}
}

// Page declares the sticker window: the image centred, the close hint under
// it. A double click anywhere closes (XClip's close_sticker).
func (m *StickerModel) Page(c ui.C) {
	ui.Column(c).Fill().Items(ui.Center).Gap(8).Children(func() {
		if bm := stickerBitmap(m.Entry); bm != nil {
			// Without a size viva lays an image out at 16×16: the sticker
			// showed a smudge in a 420×320 window.
			w, h := stickerFit(*bm, m.contentSize())
			ui.Image(c, *bm).Size(w, h)
		} else {
			ui.Text(c, i18n.T("emoji_favorites_empty")).Muted()
		}
		ui.Text(c, i18n.T("close_sticker")).Muted().FontSize(11)
		// A double click ANYWHERE closes the sticker (XClip's Esc /
		// double-click). The old zero-content button gave a few pixels of hit
		// area, so double-clicking the image itself did nothing.
		// An invisible full-size layer carries the double click: the old
		// zero-content button gave a few pixels of hit area, so double-clicking
		// the image itself did nothing.
		if ui.Column(c).Fill().Hit(ui.ID(c), i18n.T("close_sticker")).DoubleClicked() && m.OnClose != nil {
			m.OnClose()
		}
	})
}

// contentSize is the window's content area, or the declared size when the
// window has not reported one (a headless page).
func (m *StickerModel) contentSize() gfx.Size {
	if m.size.Width <= 0 || m.size.Height <= 0 {
		return stickerDeclaredSize
	}
	return m.size
}

// stickerFit scales the bitmap to the room the window leaves it, keeping the
// aspect ratio and never enlarging (a blown-up thumbnail is only blur).
func stickerFit(bm ui.Bitmap, size gfx.Size) (float32, float32) {
	availW := size.Width - 2*stickerPad
	availH := size.Height - stickerChrome
	if bm.Width <= 0 || bm.Height <= 0 || availW <= 0 || availH <= 0 {
		return float32(bm.Width), float32(bm.Height)
	}
	scale := min(availW/float32(bm.Width), availH/float32(bm.Height), 1)
	return float32(bm.Width) * scale, float32(bm.Height) * scale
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

// saveFilePicker/openFilesPicker are the native dialogs behind the secure
// transfer, kept as package variables so a headless test can drive the
// transfer paths without opening one.
var (
	saveFilePicker  = app.SaveFile
	openFilesPicker = app.OpenFiles
)

// transferPasswordOK is the guard every secure-transfer entry point runs
// FIRST, before any picker or dialog opens: it clears the previous transfer's
// report and warning (a cancelled picker used to leave the last outcome on
// screen) and refuses an empty password with a visible warning instead of
// returning in silence — on the import path the user had already picked a file
// by the time the old check bailed out, so the click did nothing at all.
func (a *App) transferPasswordOK(password string) bool {
	a.transferReport = nil
	a.transferWarn = ""
	if password == "" {
		a.transferWarn = i18n.T("secure_transfer_password_required")
		a.invalidate()
		return false
	}
	return true
}

// exportData writes a password-protected XCLIPFR archive of the text history
// (P5 data export): the password comes from the settings model's draft, the
// destination from a save-file picker; the machine stays awake meanwhile.
func (a *App) exportData(password string) {
	if !a.transferPasswordOK(password) {
		return
	}
	path, err := saveFilePicker(app.SaveFileOptions{
		Title:            i18n.T("export_data"),
		SuggestedName:    "xclip-transfer.xclipfr",
		DefaultExtension: "xclipfr",
		Filters:          []app.FileFilter{{Name: "XCLIPFR", Pattern: "*.xclipfr"}},
	})
	if err != nil || path == "" {
		// Cancelled: the previous report is already cleared, so repaint.
		a.invalidate()
		return
	}
	release := a.holdAwake("transfer")
	defer release()
	rep, err := xfer.Export(a.Store, path, password)
	// The report stays on screen either way: a failed export still says what
	// it managed, and the warning below it carries the error.
	a.transferReport = &rep
	a.transferWarn = ""
	if err != nil {
		a.transferWarn = err.Error()
	}
	a.main.Refresh()
	a.invalidate()
}

// importData reads a XCLIPFR archive into the library (P5 data import).
func (a *App) importData(path, password string) {
	if !a.transferPasswordOK(password) {
		return
	}
	if path == "" {
		a.invalidate()
		return
	}
	release := a.holdAwake("transfer")
	defer release()
	rep, err := xfer.ImportXfer(a.Store, path, password, true)
	a.transferReport = &rep
	a.transferWarn = ""
	if err != nil {
		a.transferWarn = err.Error()
	}
	a.main.Refresh()
	a.invalidate()
}

// pickImportFile opens the file picker for a XCLIPFR archive. The password is
// validated BEFORE the picker: the old order opened the dialog first and only
// then bailed out on an empty password.
func (a *App) pickImportFile(password string) {
	if !a.transferPasswordOK(password) {
		return
	}
	paths, err := openFilesPicker(app.OpenFileOptions{
		Title:   i18n.T("import_data"),
		Filters: []app.FileFilter{{Name: "XCLIPFR", Pattern: "*.xclipfr"}},
	})
	if err != nil || len(paths) == 0 {
		// Cancelled: the previous report is already cleared, so repaint.
		a.invalidate()
		return
	}
	a.importData(paths[0], password)
}

// openImport runs the Ditto import: it probes the known Ditto locations, and
// when one is found imports it; otherwise it opens a file picker for a .db.
// The report lands on a.importReport and repaints (P5).
func (a *App) openImport() {
	var path string
	if sources := imps.DiscoverSources(); len(sources) > 0 {
		path = sources[0].Path
	} else {
		paths, err := app.OpenFiles(app.OpenFileOptions{
			Title:   i18n.T("third_party_import_choose"),
			Filters: []app.FileFilter{{Name: i18n.T("third_party_import_file_type"), Pattern: "*.db"}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		path = paths[0]
	}
	if !imps.CanImport(path) {
		a.importReport = &imps.Report{Source: path, Warnings: []string{i18n.T("third_party_import_not_detected")}}
		a.invalidate()
		return
	}
	rep, err := imps.Import(a.Store, a.DataDir, path, func(r imps.Report) {
		cp := r
		a.importReport = &cp
		a.invalidate()
	})
	if err != nil {
		a.importReport = &imps.Report{Source: path, Warnings: []string{err.Error()}}
	} else {
		a.importReport = &rep
	}
	a.main.Refresh()
	a.invalidate()
}

// openSticker pins an image entry to the desktop in a frameless, always-on-top
// window (XClip's openPinStickerWindow). A non-image entry is a no-op.
func (a *App) openSticker(e store.Entry) {
	if e.ContentType != "image" || e.Content == "" {
		return
	}
	model := NewStickerModel(a.Store, e)
	// forget drops the model from the tracking list. Both exit paths need it:
	// the double-click (through OnClose) and the window's X (subWindowClose,
	// which never fires OnClose — the model used to linger forever).
	forget := func() {
		for i, sm := range a.stickers {
			if sm == model {
				a.stickers = append(a.stickers[:i], a.stickers[i+1:]...)
				break
			}
		}
	}
	win, err := ui.OpenWindow(a.app, app.Config{
		Title: "XClip Sticker",
		Icon:  windowIcon(),
		// Frameless: a pinned image, not a document window (XClip's
		// PinStickerWindow), so nothing but the picture and the hint shows.
		WindowMode: app.WindowFrameless,
		OnCloseRequest: func(allow func()) {
			forget()
			a.subWindowClose(allow)
		},
		OnResize: func(size gfx.Size) { model.size = size },
		// Esc closes the sticker (XClip's Esc / double-click); the double
		// click is declared in the page.
		OnKey: func(e gfx.KeyEvent) gfx.EventResult {
			if e.Key == gfx.KeyEscape && !e.Release && model.OnClose != nil {
				model.OnClose()
				return gfx.EventResult{Handled: true}
			}
			return gfx.EventResult{}
		},
		Width:     420,
		Height:    320,
		MinWidth:  160,
		MinHeight: 120,
	}, ui.PageConfig{View: model.Page, Theme: a.theme})
	if err != nil {
		return
	}
	model.window = win
	// Pinned above every other window; a host that cannot keep a window on
	// top leaves the sticker where it is.
	_ = win.SetAlwaysOnTop(true)
	a.stickers = append(a.stickers, model)
	model.OnClose = func() {
		forget()
		// The old comment claimed the window closed itself; nothing did, so a
		// double click left the sticker on screen with no model behind it.
		if model.window != nil {
			(*model.window).Close()
		}
	}
}
