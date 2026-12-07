package panel

import (
	"bytes"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	_ "image/gif"
	_ "image/jpeg"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"github.com/egoist/mygo/ui"

	"klip/internal/app"
	"klip/internal/history"
	"klip/internal/model"
	"klip/internal/thumbs"
)

// Host is what the panel asks of the program around it.
type Host interface {
	// Apply puts the item on the clipboard.
	Apply(it model.Item) error
	// Hide hides the panel.
	Hide()
	// Delete removes an item, ClearAll empties the history (both also from
	// the cloud when there is an account), Reorder moves an item before
	// another one (nil: to the end).
	Delete(id string)
	ClearAll()
	Reorder(id string, before *string)
	// Sync is how the sync is doing.
	Sync() app.SyncView
	// Version is the version for the bar, as "v1.0.11".
	Version() string
	// UpdateAvailable is the version of a newer release that is known, or "".
	// UpdateApplying says that it is being installed.
	UpdateAvailable() string
	UpdateApplying() bool
	// ShowUpdate opens the update window, ShowPrefs the preferences, ShowAbout
	// the window about the author, which goes under anchor (the About chip,
	// in the window's coordinates).
	ShowUpdate()
	ShowPrefs()
	ShowAbout(anchor ui.Rect)
	// Quit ends the program.
	Quit()
	// ShowPreview opens the window beside a row that the pointer rests on,
	// where anchor is the row in the window's coordinates; HidePreview closes
	// it. Preview says which item it shows ("" for none) and whether the
	// pointer is over it.
	ShowPreview(it model.Item, anchor ui.Rect)
	HidePreview()
	Preview() (id string, hovered bool)
}

// Timings of the hover preview (MainWindow): it opens a moment after the
// pointer rests on a row, and stays a moment after it left, so that the
// pointer can cross to it.
const (
	previewShowDelay   = 350 * time.Millisecond
	previewAnchorGrace = 220 * time.Millisecond
	toastFor           = 900 * time.Millisecond
	dropFlash          = 180 * time.Millisecond
)

// section is what the list shows: all the items, or the favourites only.
type section int

const (
	sectionAll section = iota
	sectionFavorites
)

// dragRow is the value a row carries while it is dragged to a new place.
type dragRow struct{ ID string }

// dialog is the box over the window: a note being written, or a question.
type dialog struct {
	kind   string // note, confirm
	title  string
	hint   string
	text   *ui.Signal[string] // the note
	ok     string
	danger bool
	item   model.Item
	onOK   func()
}

// rowItem is what a row of the list shows of an item: a row is made anew
// only when this changes (an item is pinned, say), not as other items come
// and go.
type rowItem struct {
	ID     string
	Pinned bool
	Image  bool
	Text   string // RowText
	Tag    string
	Path   string // the picture of an image
}

func rowOf(it model.Item) rowItem {
	r := rowItem{ID: it.ID, Pinned: it.Pinned, Text: RowText(it), Tag: Tag(it)}
	if it.Kind == model.KindImage {
		r.Image, r.Path = true, model.Str(it.ImageFilePath)
	}
	return r
}

// Model is the state of the panel. History is the list it shows and edits.
//
// Its fields are the state; the view follows them through changed, which
// the handlers call after they change them, and Refresh for the program.
type Model struct {
	History *history.Service
	Host    Host
	// Now is the clock of the hover preview: the window's unless a test sets
	// it.
	Now func() time.Time

	q      *ui.Signal[string] // the query, as the search box has it
	all    []model.Item
	fav    []model.Item
	sec    section
	chosen int
	dirty  atomic.Bool
	last   string // query the rows were built for
	// rowsMark is the thumbs.Mark taken before the rows were read from the
	// history: a thumbnail asked for by a row is not kept if its picture
	// was deleted since.
	rowsMark uint64
	// rowsStale: the rows on show changed since the list last took them.
	rowsStale bool
	shown     []rowItem // the list's rows

	rev     *ui.Signal[int] // the fields changed
	rowsRev *ui.Signal[int] // the rows on show changed
	bgRev   *ui.Signal[int] // a thumbnail or what is known of a picture came
	// a change of the history, or a picture, waits to be shown
	changePending, bgPending atomic.Bool
	ctx                      atomic.Pointer[ui.Context]
	list                     *ui.ListElement[rowItem, string]
	input                    ui.Element

	dlg *dialog

	toast       string
	toastCancel func()
	toastUntil  time.Time // when the toast goes, should its timer not run

	// hover preview
	hoverID    string
	closed     bool // the window is hidden (Closed), until Opened
	hoverSince time.Time
	hoverLeft  time.Time
	// the row the pointer is on, and its element
	hoverAt string
	hoverEl ui.Element

	flashID     string
	flashCancel func()

	thumbs thumbCache
	infos  infoCache
}

// New returns a Model and hooks it to the history.
func New(h *history.Service, host Host) *Model {
	m := &Model{History: h, Host: host, q: ui.NewSignal(""), rev: ui.NewSignal(0), rowsRev: ui.NewSignal(0), bgRev: ui.NewSignal(0)}
	m.dirty.Store(true)
	m.rowsStale = true
	h.OnChanged(func() {
		m.dirty.Store(true)
		m.post(&m.changePending, m.changed)
	})
	return m
}

// post runs f on the window's thread soon, once for any number of calls
// meanwhile (pending says that it waits). Any goroutine; nothing before the
// view is made, which takes the state as it is then.
func (m *Model) post(pending *atomic.Bool, f func()) {
	c := m.ctx.Load()
	if c == nil || !pending.CompareAndSwap(false, true) {
		return
	}
	c.Post(func() {
		pending.Store(false)
		f()
	})
}

// pictureCame is for the thumbnails and what is known of the pictures, made
// in the background: the rows showing them look again.
func (m *Model) pictureCame() {
	m.post(&m.bgPending, func() { m.bgRev.Set(m.bgRev.Peek() + 1) })
}

// now is the time of the hover preview.
func (m *Model) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	if c := m.ctx.Load(); c != nil {
		return c.Now()
	}
	return time.Now()
}

// after runs fn d from now, on the window's thread, unless cancelled; not
// before the view is made, when it does nothing and returns nil.
func (m *Model) after(d time.Duration, fn func()) (cancel func()) {
	c := m.ctx.Load()
	if c == nil {
		return nil
	}
	return c.After(d, fn)
}

// watch makes the binding calling it follow the fields.
func (m *Model) watch() { m.rev.Get() }

// changed has the window show the fields as they are now. On the window's
// thread.
func (m *Model) changed() {
	m.refresh()
	if m.rowsStale {
		m.rowsRev.Set(m.rowsRev.Peek() + 1)
	}
	m.rev.Set(m.rev.Peek() + 1)
	m.hoverTick()
}

// Refresh is changed for the program: the history, the sync or the update
// it shows may have changed. On the window's thread (Window.Update).
func (m *Model) Refresh() { m.changed() }

// do is a handler of the view: f on the rows as they are, then changed.
func (m *Model) do(f func()) func() {
	return func() {
		m.refresh()
		f()
		m.changed()
	}
}

// rowsNow is the list's rows, made again when they changed.
func (m *Model) rowsNow() []rowItem {
	m.refresh()
	if m.rowsStale || m.shown == nil {
		rows := m.rows()
		m.shown = make([]rowItem, len(rows))
		for i, it := range rows {
			m.shown[i] = rowOf(it)
		}
		m.rowsStale = false
	}
	return m.shown
}

// itemByID is the item of a row on show.
func (m *Model) itemByID(id string) (model.Item, bool) {
	for _, it := range m.rows() {
		if it.ID == id {
			return it, true
		}
	}
	return model.Item{}, false
}

// scrollTo has the list show the row i.
func (m *Model) scrollTo(i int) {
	if m.list != nil && m.list.Valid() && i >= 0 && i < len(m.rows()) {
		m.list.ScrollTo(i, 0)
	}
}

// focusSearch gives the search box the focus.
func (m *Model) focusSearch() {
	if m.input.Valid() {
		m.input.Focus()
	}
}

// PreviewLeft is for the preview window: the pointer went from it to
// nowhere, so it can close without waiting. On the window's thread.
func (m *Model) PreviewLeft() {
	if m.hoverID == "" {
		m.hoverLeft = m.now().Add(-previewAnchorGrace)
		m.hoverTick()
	}
}

// Closed is for each time the window is hidden: the row the pointer was on is
// forgotten, and no preview opens until the window is shown again. Call it
// on the UI thread.
func (m *Model) Closed() {
	m.closed = true
	m.hoverAt = ""
	m.dropHover()
}

// ShowToast shows a short message at the bottom of the window. On the
// window's thread.
func (m *Model) ShowToast(msg string) {
	m.toast, m.toastUntil = msg, m.now().Add(toastFor)
	if m.toastCancel != nil {
		m.toastCancel()
	}
	m.toastCancel = nil
	m.armToast()
	m.changed()
}

// armToast has the toast go at toastUntil. A toast put up before the view
// was made has no timer yet: the view arms it as it is made.
func (m *Model) armToast() {
	if m.toast == "" || m.toastCancel != nil {
		return
	}
	left := m.toastUntil.Sub(m.now())
	if left <= 0 {
		m.toast = ""
		return
	}
	m.toastCancel = m.after(left, func() {
		m.toast, m.toastCancel = "", nil
		m.changed()
	})
}

// Reset is for each time the panel is shown: no query, the list of all the
// items, the first row chosen, the search box focused. Call it on the UI
// thread.
func (m *Model) Reset() {
	m.q.Set("")
	m.dlg, m.sec, m.closed = nil, sectionAll, false
	m.dirty.Store(true)
	m.all, m.fav, m.chosen = nil, nil, 0
	m.rowsStale = true
	m.dropHover()
	m.changed()
	m.scrollTo(0) // and the list shows it, whatever it was scrolled to
	m.focusSearch()
}

// Opened is for each time the window is shown again (PrepareForOpen): the
// first row is chosen and the search box has the focus. The query and the
// folder stay as they were left, as in the .NET client. Call it on the UI
// thread.
func (m *Model) Opened() {
	m.dlg, m.closed = nil, false
	// A toast put up before the view was made has no timer: it goes here.
	if m.toast != "" && !m.now().Before(m.toastUntil) {
		m.toast = ""
	}
	// The rows may be those of before the window was hidden; an item copied
	// since is the first one now, and the one chosen must be that.
	m.refresh()
	m.chosen = 0
	m.dropHover()
	m.changed()
	m.scrollTo(0)
	m.focusSearch()
}

// refresh rebuilds the rows when the history or the query changed, and keeps
// the chosen item chosen.
func (m *Model) refresh() {
	query := m.q.Peek()
	if !m.dirty.Swap(false) && m.last == query {
		return
	}
	var keep string
	if cur := m.rows(); m.chosen >= 0 && m.chosen < len(cur) && m.last == query {
		keep = cur[m.chosen].ID
	}
	m.rowsMark = thumbs.Mark()
	m.all = Filter(m.History.Items(), query)
	m.fav = Pinned(m.all)
	m.last = query
	m.chosen = 0
	m.rowsStale = true
	if keep != "" {
		for i, it := range m.rows() {
			if it.ID == keep {
				m.chosen = i
			}
		}
	}
}

// rows is the list on show.
func (m *Model) rows() []model.Item {
	if m.sec == sectionFavorites {
		return m.fav
	}
	return m.all
}

func (m *Model) choose(i int) {
	m.chosen = max(0, min(i, len(m.rows())-1))
	m.scrollTo(m.chosen)
}

// current is the chosen item.
func (m *Model) current() (model.Item, bool) {
	r := m.rows()
	if m.chosen < 0 || m.chosen >= len(r) {
		return model.Item{}, false
	}
	return r[m.chosen], true
}

func (m *Model) enter(s section) {
	m.sec = s
	m.chosen = 0
	m.rowsStale = true
	m.changed()
	m.scrollTo(0) // the first row is chosen: it is the one Enter applies, so it shows
	m.dropHover()
}

// ---- actions

type action struct {
	kind  string // apply, pin, note, delete, clear
	item  model.Item
	from  string // reorder: the moved item
	toEnd bool   // reorder: to the end, rather than before item
}

func (m *Model) run(a action) {
	switch a.kind {
	case "apply":
		m.dropHover()
		if err := m.Host.Apply(a.item); err != nil {
			m.ShowToast("写入剪贴板失败，请重试")
			return
		}
		m.ShowToast("已写回剪贴板")
		m.Host.Hide()
	case "pin":
		m.History.TogglePinned(a.item.ID)
	case "note":
		m.openNote(a.item)
	case "delete":
		m.askDelete(a.item)
	case "clear":
		m.askClear()
	case "move":
		flash := a.item.ID
		if a.toEnd {
			m.Host.Reorder(a.from, nil)
			flash = a.from
		} else {
			before := a.item.ID
			m.Host.Reorder(a.from, &before)
		}
		m.flashID = flash
		if m.flashCancel != nil {
			m.flashCancel()
		}
		m.flashCancel = m.after(dropFlash, func() {
			m.flashID, m.flashCancel = "", nil
			m.changed()
		})
	}
}

func (m *Model) cloud() bool { return m.Host.Sync().Cloud }

func (m *Model) openNote(it model.Item) {
	m.dropHover()
	m.dlg = &dialog{kind: "note", title: "添加备注", hint: "请输入备注（可用于搜索）：",
		text: ui.NewSignal(model.Str(it.Note)), ok: "保存", item: it}
}

func (m *Model) askDelete(it model.Item) {
	m.dropHover()
	del := func() { m.Host.Delete(it.ID) }
	if m.cloud() {
		m.dlg = &dialog{kind: "confirm", title: "删除记录", hint: "此操作将同时删除云端备份，且不可撤销。\n\n是否继续？",
			ok: "确定", danger: true, onOK: del}
		return
	}
	del()
}

func (m *Model) askClear() {
	m.dropHover()
	clear := func() { m.Host.ClearAll() }
	hint := "确定要清除本工具记录的全部剪贴记录吗？\n此操作不可撤销。"
	if m.cloud() {
		hint = "此操作将同时删除云端备份，且不可撤销。\n\n是否继续？"
	}
	m.dlg = &dialog{kind: "confirm", title: "清除全部记录", hint: hint, ok: "清除", danger: true, onOK: clear}
}

// ---- hover preview

// dropHover closes the preview and forgets the row the preview was for.
func (m *Model) dropHover() {
	m.hoverID, m.hoverLeft = "", time.Time{}
	if m.Host != nil {
		m.Host.HidePreview()
	}
}

// hoverTick tells hovering the row the pointer is on now.
func (m *Model) hoverTick() {
	if m.Host == nil {
		return
	}
	var it *model.Item
	var rect ui.Rect
	if m.hoverAt != "" && m.hoverEl.Valid() {
		if cur, ok := m.itemByID(m.hoverAt); ok {
			it, rect = &cur, m.hoverEl.Bounds()
		}
	}
	m.hovering(it, rect)
}

// hovering is told which row the pointer is on (nil for none) and where that
// row is, as it moves, as the window changes, and when the times below are
// up. The preview opens after the delay, and closes after the grace unless
// the pointer went over to it.
func (m *Model) hovering(it *model.Item, rect ui.Rect) {
	now := m.now()
	if m.dlg != nil || m.closed {
		it = nil
	}
	shown, over := m.Host.Preview()
	if it != nil {
		m.hoverLeft = time.Time{}
		switch {
		case m.hoverID != it.ID:
			m.hoverID, m.hoverSince = it.ID, now
			m.after(previewShowDelay+10*time.Millisecond, m.hoverTick)
		case shown != it.ID && now.Sub(m.hoverSince) >= previewShowDelay:
			m.Host.ShowPreview(*it, rect)
		}
		return
	}
	if m.hoverID != "" {
		m.hoverID, m.hoverLeft = "", now
		m.after(previewAnchorGrace+10*time.Millisecond, m.hoverTick)
	}
	if shown != "" && !m.hoverLeft.IsZero() && !over && now.Sub(m.hoverLeft) >= previewAnchorGrace {
		m.Host.HidePreview()
	}
}

// ---- thumbnails

// thumbCache keeps small pictures of the rows in view. The pictures are made
// away from the UI thread: one kept on disk (package thumbs) is read in a
// moment; one that is not is decoded from its file, a few at a time, and
// kept on disk for next time. The rows asked for last go first, so that the
// rows in view do not wait behind ones scrolled past.
type thumbCache struct {
	mu       sync.Mutex
	failedAt map[string]time.Time
	items    map[string]*ui.Bitmap // nil: could not be made
	used     map[string]uint64     // when each item was last asked for
	clock    uint64
	pending  map[string]uint64 // being made, with the thumbs.Mark of when it was asked for
	quick    []string          // to look for on disk, a stack
	slow     []string          // to decode, a stack
	quickN   int               // goroutines working on quick
	slowN    int               // and on slow
}

const (
	// thumbLimit is how many thumbnails are kept in memory, about 20 KB each
	// (all are cut down to thumbSize, those of MyGo's formats too).
	thumbLimit = 512
	thumbSize  = thumbs.ListSide
	// thumbMaxPixels is the largest picture that is decoded for a thumbnail
	// (an 8K screen is 33 million): decoding costs four bytes a pixel.
	thumbMaxPixels = 40_000_000
	// thumbMaxBytes is the largest file that is read for one: a bitmap of
	// thumbMaxPixels is about this big; a format that only MyGo knows (its size
	// cannot be told beforehand) gets a tenth of it.
	thumbMaxBytes        = 256 << 20
	thumbMaxUnknownBytes = 32 << 20
	// thumbMaxUnknownPixels is the largest picture of such a format that is
	// decoded: its size is only known once it is.
	thumbMaxUnknownPixels = 2_000_000
	// thumbQuickWorkers read thumbnails kept on disk; thumbSlowWorkers decode
	// pictures, which takes a bitmap of the picture's full size each.
	thumbQuickWorkers = 2
)

var thumbSlowWorkers = min(3, max(1, runtime.NumCPU()/2))

// get returns the thumbnail, or nil while it is being made (redraw is
// called when it is ready) or when the picture cannot be read. mark is the
// thumbs.Mark taken before path was read from the history.
func (t *thumbCache) get(path string, mark uint64, redraw func()) *ui.Bitmap {
	t.mu.Lock()
	defer t.mu.Unlock()
	if bm, ok := t.items[path]; ok {
		if bm != nil || time.Since(t.failedAt[path]) < 5*time.Second {
			t.clock++
			t.used[path] = t.clock
			return bm
		}
		delete(t.items, path)
		delete(t.used, path)
	}
	if path == "" {
		return nil
	}
	if _, ok := t.pending[path]; ok {
		// asked for again: it is in view, so it goes before the others
		t.quick = raise(t.quick, path)
		t.slow = raise(t.slow, path)
		return nil
	}
	if t.pending == nil {
		t.pending = map[string]uint64{}
	}
	t.pending[path] = mark
	t.quick = append(t.quick, path)
	if t.quickN < thumbQuickWorkers {
		t.quickN++
		go t.work(redraw, false)
	}
	return nil
}

// raise moves path, when it is in the stack, to its top.
func raise(stack []string, path string) []string {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == path {
			if i != len(stack)-1 {
				copy(stack[i:], stack[i+1:])
				stack[len(stack)-1] = path
			}
			break
		}
	}
	return stack
}

// work makes the thumbnails of a stack until it is empty: of quick, from the
// copies on disk (a picture without one goes to slow), of slow, from the
// pictures.
func (t *thumbCache) work(redraw func(), slow bool) {
	for {
		t.mu.Lock()
		stack := &t.quick
		if slow {
			stack = &t.slow
		}
		if len(*stack) == 0 {
			if slow {
				t.slowN--
			} else {
				t.quickN--
			}
			t.mu.Unlock()
			return
		}
		path := (*stack)[len(*stack)-1]
		*stack = (*stack)[:len(*stack)-1]
		mark := t.pending[path]
		t.mu.Unlock()

		var bm *ui.Bitmap
		if !slow {
			img, _, _, ok := thumbs.Load(path, thumbSize)
			if !ok {
				t.mu.Lock()
				t.slow = append(t.slow, path)
				if t.slowN < thumbSlowWorkers {
					t.slowN++
					go t.work(redraw, true)
				}
				t.mu.Unlock()
				continue
			}
			bm = ui.NewBitmap(img)
		} else {
			src, known := thumbs.Begin(path, mark) // before the picture is read
			small, other, ow, oh := scaledImage(path, thumbSize)
			if small != nil {
				if known {
					thumbs.Store(src, thumbSize, small, ow, oh)
				}
				bm = ui.NewBitmap(small)
			} else {
				bm = other
			}
		}
		t.put(path, bm)
		if redraw != nil {
			redraw()
		}
	}
}

func (t *thumbCache) put(path string, bm *ui.Bitmap) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.pending, path)
	if t.items == nil {
		t.items = map[string]*ui.Bitmap{}
		t.used = map[string]uint64{}
	}
	t.items[path] = bm
	t.clock++
	t.used[path] = t.clock
	if bm == nil {
		if t.failedAt == nil {
			t.failedAt = map[string]time.Time{}
		}
		t.failedAt[path] = time.Now()
	}
	if len(t.items) > thumbLimit {
		// the one not asked for the longest
		oldest, at := "", uint64(0)
		for p, u := range t.used {
			if oldest == "" || u < at {
				oldest, at = p, u
			}
		}
		delete(t.items, oldest)
		delete(t.used, oldest)
		delete(t.failedAt, oldest)
	}
}

// warm makes, one at a time and slowly, the thumbnails kept on disk that
// the pictures of the history do not have yet, so that the list does not
// decode them when it is scrolled to. Pictures saved since this version
// have theirs from the start (thumbs.Make). mark is the thumbs.Mark taken
// before paths were read from the history: a picture deleted since gets none.
func warm(mark uint64, paths []string) {
	for _, p := range paths {
		if _, _, _, ok := thumbs.Load(p, thumbSize); ok {
			continue
		}
		src, ok := thumbs.Begin(p, mark) // before the picture is read
		if !ok {
			continue
		}
		if small, _, ow, oh := scaledImage(p, thumbSize); small != nil {
			thumbs.Store(src, thumbSize, small, ow, oh)
		}
		time.Sleep(50 * time.Millisecond) // the user comes first
	}
}

// TidyThumbnails, in the background, removes the thumbnails kept on disk of
// pictures the history no longer has (or that changed), then makes the ones
// its pictures do not have yet (warm).
func (m *Model) TidyThumbnails() {
	if !thumbs.Enabled() || m.History == nil {
		return
	}
	mark := thumbs.Mark()
	var paths []string
	keep := map[string]bool{}
	for _, it := range m.History.Items() {
		if it.Kind == model.KindImage {
			if p := model.Str(it.ImageFilePath); p != "" {
				paths = append(paths, p)
				keep[filepath.Clean(p)] = true
			}
		}
	}
	go func() {
		// A picture saved since the history was read loses its thumbnail
		// here and gets it again when it is shown: rare, and cheap.
		thumbs.Sweep(func(src string) bool { return keep[src] })
		warm(mark, paths)
	}()
}

// smallBitmap reads a picture and cuts it down to fit thumbSize.
func smallBitmap(path string) *ui.Bitmap {
	bm, _, _ := ScaledBitmap(path, thumbSize)
	return bm
}

// ScaledBitmap reads a picture and cuts it down to fit maxSide (a picture that
// is smaller is left as it is). It also returns the size the picture has in its
// file. It is bounded in what it reads and decodes (see the thumbMax limits),
// and slow: call it away from the UI thread. nil: it could not be made.
func ScaledBitmap(path string, maxSide int) (*ui.Bitmap, int, int) {
	small, other, ow, oh := scaledImage(path, maxSide)
	if small != nil {
		return ui.NewBitmap(small), ow, oh
	}
	return other, ow, oh
}

// scaledImage is ScaledBitmap's work: the picture cut down, with its size,
// or, for a format only MyGo knows, MyGo's bitmap of it whole (other).
func scaledImage(path string, maxSide int) (small *image.RGBA, other *ui.Bitmap, ow, oh int) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, 0, 0
	}
	defer f.Close()
	// A small file can hold a huge picture, and a big one can be a huge bitmap:
	// the header says which, before anything is read into memory.
	known := false
	if cfg, _, err := image.DecodeConfig(f); err == nil {
		if cfg.Width*cfg.Height > thumbMaxPixels {
			return nil, nil, 0, 0
		}
		known, ow, oh = true, cfg.Width, cfg.Height
	}
	limit := int64(thumbMaxBytes)
	if !known {
		limit = thumbMaxUnknownBytes
	}
	st, err := f.Stat()
	if err != nil || st.Size() > limit {
		return nil, nil, 0, 0
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, nil, 0, 0
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, nil, 0, 0
	}
	var img image.Image
	if known {
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if !known || err != nil {
		bm, _ := ui.DecodeBitmap(data) // a format only MyGo knows
		if bm == nil {
			return nil, nil, 0, 0
		}
		w, h := bm.Size()
		if w*h > thumbMaxUnknownPixels {
			return nil, nil, 0, 0
		}
		if w > maxSide || h > maxSide {
			// MyGo's bitmap cannot be cut down, but decoded again to a size:
			// what is kept (the thumbnails, hundreds) is then the small one
			if small, _ := ui.DecodeBitmapScaled(data, maxSide); small != nil {
				bm = small
			}
		}
		return nil, bm, w, h
	}
	if b := img.Bounds(); b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, nil, 0, 0
	}
	return thumbs.Shrink(img, maxSide), nil, ow, oh
}
