// Package previewwin is the window that opens beside a row of the main
// window when the pointer rests on it (ImagePreviewWindow): the picture, the
// text or the files of the item, and what is known of it. It never takes the
// focus.
package previewwin

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/look"
	"klip/internal/model"
)

// Model is the content of the window. The manager sets the fields on the
// window's thread and calls Refresh.
type Model struct {
	Item model.Item
	// Bitmap is the picture of an image item, Width and Height its size.
	Bitmap        *ui.Bitmap
	Width, Height int
	// MetaLine is Meta, worked out off the UI thread: it reads the files,
	// which may be on a network share that answers slowly or not at all.
	MetaLine string
	// Device is the DeviceLabel of the item, "" for none.
	Device string
	// Open opens the original of an image.
	Open func(path string)
	// Reveal selects the stored image in the native file manager.
	Reveal func(path string)
	SaveAs func(path string)
	// Left is called when the pointer, which was over the window, left it.
	Left func()

	over atomic.Bool
	// shown moves with each Refresh, icon is the icon of the program the item
	// came from, which arrives after the item.
	shown *ui.Signal[int]
	icon  *ui.Signal[*ui.Bitmap]
}

func (m *Model) version() *ui.Signal[int] {
	if m.shown == nil {
		m.shown = ui.NewSignal(0)
	}
	return m.shown
}

func (m *Model) iconSignal() *ui.Signal[*ui.Bitmap] {
	if m.icon == nil {
		m.icon = ui.NewSignal[*ui.Bitmap](nil)
	}
	return m.icon
}

// Refresh has the window show what the fields hold now. On the window's
// thread.
func (m *Model) Refresh() { m.version().Set(m.version().Peek() + 1) }

// SetIcon shows the icon of the program the item came from (nil: none). On
// the window's thread.
func (m *Model) SetIcon(b *ui.Bitmap) { m.iconSignal().Set(b) }

// Over says that the pointer is over the window.
func (m *Model) Over() bool { return m.over.Load() }

// Window sizes (MainWindow.PositionAndShowPreview).
const (
	TextWidth, TextHeight = 360, 320
	FileWidth, FileHeight = 320, 170

	chrome    = 20
	infoH     = 88
	minWindow = 260
	maxWindow = 980
)

// fileRowH is the height of a line of the list of files, fileRows how many
// lines show before it scrolls, fileGap the line under the list.
const fileRowH, fileRows, fileGap = 18, 6, 17

// noteMaxH is the height a note takes at most (three lines) before it
// scrolls.
const noteMaxH = 54

// Size is the size of the window for an item: fixed for text and files, and
// following the picture for an image, which is shown at least as large as a
// short side that fits the smallest window, and no larger than the largest.
func Size(it model.Item, pw, ph int) (w, h int) {
	switch it.Kind {
	case model.KindFileList:
		n := min(len(Files(it)), fileRows)
		if n == 0 {
			return FileWidth, FileHeight
		}
		return FileWidth, FileHeight + n*fileRowH + fileGap
	case model.KindImage:
		if pw <= 0 || ph <= 0 {
			return minWindow, minWindow
		}
		maxImage := float64(max(1, maxWindow-chrome-infoH))
		minShort := float64(max(1, minWindow-chrome-infoH))
		maxScale := math.Min(maxImage/float64(pw), maxImage/float64(ph))
		minScale := minShort / float64(max(1, min(pw, ph)))
		scale := math.Min(maxScale, math.Max(1.0, minScale))
		sw, sh := int(math.Round(float64(pw)*scale)), int(math.Round(float64(ph)*scale))
		return clamp(sw+chrome, minWindow, maxWindow), clamp(sh+chrome+infoH, minWindow, maxWindow)
	}
	return TextWidth, TextHeight
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }

// Rect is a rectangle in screen pixels.
type Rect struct{ X, Y, W, H int }

// Place is where the window goes: to the right of the row, 12 pixels from
// it, or to the left when it would not fit; centred on the row's height, and
// kept inside the work area of the display. A window larger than the area is
// made smaller first.
func Place(anchor Rect, w, h int, wa Rect) (x, y, ww, hh int) {
	ww, hh = min(w, max(200, wa.W-24)), min(h, max(200, wa.H-24))
	const gap = 12
	x = anchor.X + anchor.W + gap
	if x+ww > wa.X+wa.W {
		x = anchor.X - gap - ww
	}
	y = anchor.Y + anchor.H/2 - hh/2
	x = max(wa.X, min(x, max(wa.X, wa.X+wa.W-ww)))
	y = max(wa.Y, min(y, max(wa.Y, wa.Y+wa.H-hh)))
	return
}

// FormatBytes is ImagePreviewWindow.FormatBytes.
func FormatBytes(n int64) string {
	if n <= 0 {
		return "0 KB"
	}
	kb := float64(n) / 1024
	if kb < 1024 {
		return fmt.Sprintf("%d KB", max(1, int64(math.Round(kb))))
	}
	mb := kb / 1024
	if mb < 1024 {
		return trimZero(fmt.Sprintf("%.1f", mb)) + " MB"
	}
	return trimZero(fmt.Sprintf("%.1f", mb/1024)) + " GB"
}

func trimZero(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// Meta is the first line under the content: how often it was copied and
// what size it has. It reads the files of the item: not on the UI thread.
func (m *Model) Meta() string {
	it := m.Item
	meta := fmt.Sprintf("复制次数：%d", max(1, int(it.CopyCount)))
	switch it.Kind {
	case model.KindImage:
		if p := model.Str(it.ImageFilePath); p != "" {
			if st, err := os.Stat(p); err == nil {
				kb := max(1, st.Size()/1024)
				if m.Bitmap != nil && m.Width > 0 {
					meta += fmt.Sprintf(" · %d×%d · %d KB", m.Width, m.Height, kb)
				} else {
					meta += fmt.Sprintf(" · %d KB", kb)
				}
			}
		}
	case model.KindFileList:
		count, size := 0, int64(0)
		for _, p := range it.FilePaths {
			if strings.TrimSpace(p) == "" {
				continue
			}
			count++
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				size += st.Size()
			}
		}
		if size <= 0 {
			size = max(0, it.ApproxBytes)
		}
		meta += fmt.Sprintf(" · %d 个文件 · %s", max(1, count), FormatBytes(size))
	}
	return meta
}

// Times is the second and third line: the first and the last copy.
func (m *Model) Times() string {
	first := m.Item.CapturedAt.Time
	if m.Item.FirstCapturedAt != nil {
		first = m.Item.FirstCapturedAt.Time
	}
	// In the user's time: what is stored, and what other devices send, may be
	// in UTC.
	const layout = "2006-01-02 15:04:05"
	return "首次：" + first.Local().Format(layout) + "\n最后：" + m.Item.CapturedAt.Time.Local().Format(layout)
}

// NoteLine is the note, or its absence.
func (m *Model) NoteLine() string {
	n := model.Str(m.Item.Note)
	if strings.TrimSpace(n) == "" {
		n = "（无备注）"
	}
	count := 0
	for i := range n {
		if count == textRunes {
			n = n[:i] + "…"
			break
		}
		count++
	}
	return "备注：" + n
}

// Source is the program the item came from, or "" when that is unknown.
func (m *Model) Source() string {
	name, path := strings.TrimSpace(model.Str(m.Item.SourceAppName)), strings.TrimSpace(model.Str(m.Item.SourceAppPath))
	switch {
	case name != "":
		return name
	case path != "":
		base := filepath.Base(strings.ReplaceAll(path, "\\", "/"))
		return strings.TrimSuffix(base, filepath.Ext(base))
	}
	return ""
}

// textRunes is how much of a text the window lays out: a scroll area does not
// make a single text element cheaper, and a log of many megabytes would be
// measured whole on the UI thread.
const textRunes = 20000

// Text is what the text area shows: the beginning of a very long text.
func (m *Model) Text() string {
	t := model.Str(m.Item.Text)
	n := textRunes
	for i := range t {
		if n == 0 {
			return t[:i] + "…"
		}
		n--
	}
	return t
}

// View is the window's content. It is made once; Refresh makes what is in
// the card anew for what the fields hold then.
func (m *Model) View() {
	look.Apply(false)
	ui.Current().Root().Style(s.Background(look.Backdrop(look.Colors.Background)))
	ui.Column().Style(card).OnHover(m.hover).Children(func() {
		ui.DynamicOn(m.version().Get, func(int) { m.body() })
	})
}

var (
	card = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(10), s.Background(look.Colors.PreviewBg),
		s.BorderWidth(1), s.BorderColor(look.Colors.Divider), s.Radius(12), s.Overflow(s.Clip))
	fill     = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	content  = s.Of(s.Grow(1), s.MinHeight(0))
	divider  = s.Of(s.Width(s.Fill), s.Height(1), s.Background(look.Colors.Divider), s.Margin(8, 0))
	bodyText = s.Of(s.FontSize(13), s.TextColor(look.Colors.Text), s.Width(s.Fill))
	small    = s.Of(s.FontSize(11), s.TextColor(look.Colors.Muted))
	times    = s.Of(s.FontSize(11), s.TextColor(look.Colors.Muted2))
	note     = s.Of(s.FontSize(12), s.TextColor(look.Colors.Text), s.Width(s.Fill))
	action   = s.Of(s.Padding(4, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(look.Colors.Divider),
		s.Background(look.Colors.Control), s.Hover(s.Background(look.Colors.Hover)), s.Pressed(s.Background(look.Colors.Pressed)))
	actionText = s.Of(s.FontSize(look.FontCaption), s.TextColor(look.Colors.Text), s.SingleLine(true))
	deviceChip = s.Of(s.Padding(1, 7), s.Radius(9), s.BorderWidth(1), s.BorderColor(look.Colors.Border),
		s.Background(look.Colors.Control), s.Align(s.Center), s.MaxWidth(200), s.MinWidth(0))
	fileLine = s.Of(s.Width(s.Fill), s.Height(fileRowH), s.Gap(6), s.Align(s.Center))
	fileName = s.Of(s.FontSize(12), s.TextColor(look.Colors.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	fileDir  = s.Of(s.FontSize(11), s.TextColor(look.Colors.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
)

// hover follows the pointer over the window, and tells Left when it leaves.
func (m *Model) hover(in bool) {
	m.over.Store(in)
	if !in && m.Left != nil {
		m.Left()
	}
}

// body is what the card shows for the item in the fields.
func (m *Model) body() {
	it := m.Item
	files := Files(it)
	if it.Kind != model.KindFileList || len(files) > 0 {
		ui.Box().Style(content).Children(func() {
			switch it.Kind {
			case model.KindFileList:
				m.fileList(files)
			case model.KindImage:
				if m.Bitmap != nil {
					ui.Image(m.Bitmap).Fit(ui.Contain).Style(fill)
				}
			default:
				ui.ScrollView().Style(fill).Children(func() {
					// Selectable: the user may click in, select part of the text
					// and copy it (the context menu, or the copy shortcut).
					ui.Text(m.Text()).Style(bodyText).Selectable()
				})
			}
		})
		ui.Box().Style(divider)
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		if it.Kind == model.KindImage && m.openable() {
			path := model.Str(it.ImageFilePath)
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				for _, a := range []struct {
					label string
					run   func(string)
				}{{"查看原图", m.Open}, {"定位文件", m.Reveal}, {"另存为", m.SaveAs}} {
					ui.ButtonBase().Label(a.label).OnClick(func() {
						if a.run != nil {
							a.run(path)
						}
					}).Style(action).Children(func() {
						ui.Text(a.label).Style(actionText)
					})
				}
			})
		}
		if src := m.Source(); src != "" || model.Str(it.SourceAppPath) != "" || m.Device != "" {
			if src == "" {
				src = "(未知来源)"
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				icon := m.iconSignal()
				ui.Show(func() bool { return icon.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource {
						if b := icon.Get(); b != nil {
							return b
						}
						return nil
					}).Fit(ui.Cover).Style(s.Width(18), s.Height(18))
				})
				ui.Text(src).Style(small, s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0)).Selectable()
				if m.Device != "" {
					ui.Row().Label("来源设备").Style(deviceChip).Children(func() {
						ui.Text(m.Device).Style(small, s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
					})
				}
			})
		}
		ui.Text(m.MetaLine).Style(small).Selectable()
		ui.Text(m.Times()).Style(times).Selectable()
		// A note may run to many lines: it scrolls past a few, so that the
		// item stays in view.
		ui.ScrollView().Label("备注").Style(s.Width(s.Fill), s.MaxHeight(noteMaxH)).Children(func() {
			ui.Text(m.NoteLine()).Style(note).Selectable()
		})
	})
}

// Files are the files of a file item, as listed in the window: the row of the
// main window names only the first.
func Files(it model.Item) []string {
	var out []string
	for _, p := range it.FilePaths {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

// fileList is the list of the files: the name, then the folder it is in.
// It is made anew for each item, so it starts at the top, and makes only the
// rows in view (an item may hold thousands).
func (m *Model) fileList(files []string) {
	rows := make([]fileRow, len(files))
	for i, f := range files {
		rows[i] = fileRow{i, f}
	}
	ui.List(rows, func(r fileRow) int { return r.i }, func(r fileRow, _ ui.ListRow) {
		ui.Row().Style(fileLine).Children(func() {
			ui.Text(filepath.Base(r.path)).Style(fileName)
			ui.Text(filepath.Dir(r.path)).Style(fileDir)
		})
	}).RowHeight(fileRowH).RowLabel(func(r fileRow) string { return r.path }).Style(fill)
}

// fileRow is a line of the list of files: the same path may be listed twice,
// so the place is the key.
type fileRow struct {
	i    int
	path string
}

// openable says that the original of the picture is there to open: it was
// read for the window just now (the window draws often, and does not look at
// the disk each time).
func (m *Model) openable() bool {
	return m.Bitmap != nil && strings.TrimSpace(model.Str(m.Item.ImageFilePath)) != ""
}
