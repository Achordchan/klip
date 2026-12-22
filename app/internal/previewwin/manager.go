package previewwin

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"klip/internal/model"
)

// Manager owns the preview window: made when first needed, then shown, moved
// and hidden. Show and Hide may be called from any goroutine.
type Manager struct {
	// IconOf gives the icon of a program (may be nil).
	IconOf func(path string) *ui.Bitmap
	// Here is the computer this is (may be nil: items say nothing of theirs).
	Here func() Here
	// Left is called when the pointer leaves the window.
	Left func()
	// Quitting says the program is quitting: the window then lets itself be
	// closed instead of hiding, or Quit would wait for it for ever.
	Quitting func() bool
	// Hidden is called on the UI thread after the window, which was up, went
	// away; hadFocus says it had the keyboard (the user clicked into it to
	// select or copy text). May be nil.
	Hidden func(hadFocus bool)
	// Blurred is called when the window, having had the keyboard, lost it:
	// the focus went back to the panel, or out of Klip. May be nil.
	Blurred func()

	// Decode reads a picture cut down to a size, with the picture's own size
	// (panel.ScaledBitmap); nil: pictures are not shown.
	Decode func(path string, max int) (*ui.Bitmap, int, int)

	// onMain runs on the UI thread (mygo.RunOnMain when nil).
	onMain func(func())

	mu    sync.Mutex
	model *Model
	win   *mygo.Window
	id    string
	seq   int  // moves with each Show and each Hide
	shut  bool // Close was called: nothing is shown any more
	// failed is the picture that could not be shown, which is not read again
	// while the pointer stays on its row (the panel asks for it each frame);
	// Hide, or another item, forgets it.
	failed   string
	iconBusy bool
	icons    map[string]*ui.Bitmap
	// iconPath is the program of the item shown, whose icon the window wants.
	iconPath string
}

func (mg *Manager) runOnMain(f func()) {
	if mg.onMain != nil {
		mg.onMain(f)
		return
	}
	mygo.RunOnMain(f)
}

// Preview says which item the window shows ("" when hidden) and whether the
// pointer is over it.
func (mg *Manager) Preview() (string, bool) {
	mg.mu.Lock()
	defer mg.mu.Unlock()
	if mg.model == nil {
		return mg.id, false // a picture is on its way, the window is not there yet
	}
	return mg.id, mg.model.Over()
}

// maxPicture is the longest side a picture is kept at for the window: the
// largest window shows it at 980 points, twice that for sharp screens.
const maxPicture = 1960

// Show opens the window for an item beside anchor, which is in screen pixels.
// A picture is read and cut down, and the files of an item are looked at, in
// the background; the window opens when that is done, unless the pointer has
// moved on by then. Any goroutine.
func (mg *Manager) Show(it model.Item, anchor Rect) {
	mg.mu.Lock()
	shut, failed := mg.shut, mg.failed != "" && mg.failed == it.ID
	if !failed {
		mg.failed = ""
	}
	mg.mu.Unlock()
	if shut || failed {
		return
	}
	if it.Kind != model.KindImage && it.Kind != model.KindFileList {
		mg.mu.Lock()
		mg.seq++ // a picture that is still being made is not wanted
		seq := mg.seq
		mg.mu.Unlock()
		mg.present(it, nil, 0, 0, (&Model{Item: it}).Meta(), anchor, seq)
		return
	}
	mg.mu.Lock()
	mg.id = it.ID // the panel asks for each item once
	mg.seq++
	seq := mg.seq
	mg.mu.Unlock()
	go func() {
		previewWork <- struct{}{}
		defer func() { <-previewWork }()
		mg.mu.Lock()
		current := mg.wanted(seq)
		mg.mu.Unlock()
		if !current {
			return
		}
		var bm *ui.Bitmap
		var pw, ph int
		if it.Kind == model.KindImage && mg.Decode != nil {
			bm, pw, ph = mg.Decode(model.Str(it.ImageFilePath), maxPicture)
		}
		mg.mu.Lock()
		current = mg.wanted(seq)
		mg.mu.Unlock()
		if !current {
			return // another item, or none, since
		}
		if it.Kind == model.KindImage && bm == nil {
			// The file is gone, or too big to show: nothing to show, and
			// nothing to read again for it.
			mg.mu.Lock()
			if mg.wanted(seq) {
				mg.failed = it.ID
			}
			mg.mu.Unlock()
			mg.hide(seq)
			return
		}
		meta := (&Model{Item: it, Bitmap: bm, Width: pw, Height: ph}).Meta()
		mg.present(it, bm, pw, ph, meta, anchor, seq)
	}()
}

// present puts the window up for an item whose content is ready, if seq is
// still the latest request when the UI thread gets to it (a Hide or another
// Show in between voids it).
func (mg *Manager) present(it model.Item, bm *ui.Bitmap, pw, ph int, meta string, anchor Rect, seq int) {
	mg.runOnMain(func() {
		mg.mu.Lock()
		defer mg.mu.Unlock()
		if !mg.wanted(seq) {
			return
		}
		if mg.model == nil {
			mg.model = &Model{
				Left:   mg.Left,
				Open:   func(p string) { _ = mygo.Shell.OpenPath(p) },
				Reveal: mygo.Shell.ShowItemInFolder,
				SaveAs: mg.saveImageAs,
			}
		}
		m := mg.model
		path := strings.TrimSpace(model.Str(it.SourceAppPath))
		icon := mg.icons[path]
		device := ""
		if mg.Here != nil {
			device = DeviceLabel(it, mg.Here())
		}
		// The fields are the window's: they change on its thread (Update),
		// or before the window is made.
		show := func() {
			m.Item, m.Bitmap, m.Width, m.Height = it, bm, pw, ph
			m.MetaLine, m.Device = meta, device
			m.SetIcon(icon)
			m.Refresh()
		}
		mg.iconPath = path
		mg.loadIcon(path)
		mg.id = it.ID
		w, h := Size(it, pw, ph)
		d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: anchor.X + anchor.W/2, Y: anchor.Y + anchor.H/2})
		wa := d.WorkArea
		x, y, w, h := Place(anchor, w, h, Rect{wa.X, wa.Y, wa.Width, wa.Height})
		if mg.win == nil {
			show()
			mg.win = mygo.NewWindow(mygo.WindowOptions{
				Title:         "Klip 预览",
				Panel:         true, // never takes the focus from the main window
				Frameless:     true,
				Transparent:   true,
				AlwaysOnTop:   true,
				SkipTaskbar:   true,
				DisableResize: true,
				Hidden:        true,
				Width:         w,
				Height:        h,
				Content:       ui.View(mg.model.View),
			})
			mg.win.OnClose(func(e *mygo.CloseEvent) {
				if mg.Quitting != nil && mg.Quitting() {
					return
				}
				e.PreventDefault()
				mg.win.Hide()
			})
			mg.win.OnBlur(func() {
				if mg.Blurred != nil {
					mg.Blurred()
				}
			})
		} else {
			mg.win.Update(show)
		}
		mg.win.SetSize(w, h)
		mg.win.SetPosition(x, y)
		mg.win.ShowInactive()
	})
}

// wanted says that the request seq is still the latest, and that the manager
// is not closed (under mu).
func (mg *Manager) wanted(seq int) bool { return !mg.shut && mg.seq == seq }

// Hide closes the window.
func (mg *Manager) Hide() { mg.hide(-1) }

// hide closes the window if seq is still the latest request when the UI
// thread gets to it (-1: whatever it is). A picture that could not be read
// must not close the window another item has opened since.
func (mg *Manager) hide(seq int) {
	mg.runOnMain(func() {
		mg.mu.Lock()
		if seq >= 0 && mg.seq != seq {
			mg.mu.Unlock()
			return
		}
		if seq < 0 {
			mg.failed = "" // the pointer left the row: it may be tried again
		}
		mg.id = ""
		mg.seq++ // a picture that is still being made is not wanted
		wasUp, hadFocus := false, false
		if mg.win != nil && mg.win.IsVisible() {
			wasUp, hadFocus = true, mg.win.IsFocused()
			mg.win.Hide()
		}
		if mg.model != nil {
			mg.model.over.Store(false)
		}
		hidden := mg.Hidden
		mg.mu.Unlock()
		if wasUp && hidden != nil {
			hidden(hadFocus) // outside mu: it may ask Visible
		}
	})
}

// Focused says whether the window is up and has the keyboard: the user
// clicked into it (on Windows that takes the focus). Call it on the UI
// thread.
func (mg *Manager) Focused() bool {
	mg.mu.Lock()
	defer mg.mu.Unlock()
	return mg.win != nil && mg.win.IsVisible() && mg.win.IsFocused()
}

// Close destroys the window (when the program quits). A picture or the files
// still being read for a Show are not shown then, nor is anything after.
func (mg *Manager) Close() {
	mg.mu.Lock()
	win := mg.win
	mg.win, mg.shut, mg.id = nil, true, ""
	mg.seq++
	mg.mu.Unlock()
	if win != nil {
		win.Close()
	}
}

// previewWork bounds concurrent image decoding and filesystem metadata reads.
var previewWork = make(chan struct{}, 2)
