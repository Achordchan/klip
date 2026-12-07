package shelfwin

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

var dropOptions = transfer.DropOptions{
	Formats:    []transfer.Format{transfer.FileList, transfer.URIList},
	Operations: transfer.Copy,
}

// The look of ShelfWindow.axaml: a frosted light card whatever the theme is,
// with translucent white pieces on it and black text of different strengths.
// (Avalonia writes #AARRGGBB, MyGo #RRGGBBAA.)
var (
	chromeBg    = s.Hex("#F2F2F2BF")
	chromeEdge  = s.Hex("#FFFFFF40")
	cardBg      = s.Hex("#FFFFFF66")
	cardEdge    = s.Hex("#FFFFFF26")
	pillBg      = s.Hex("#FFFFFF33")
	pillHover   = s.Hex("#FFFFFF4A")
	pillPressed = s.Hex("#FFFFFF22")
	pillEdge    = s.Hex("#FFFFFF2A")
	closeBg     = s.Hex("#FFFFFF2E")
	textStrong  = s.Hex("#000000AA")
	textSoft    = s.Hex("#00000066")
	glyphColor  = s.Hex("#00000088")
	pickBg      = s.Hex("#4DA3FF22")
	pickEdge    = s.Hex("#4DA3FF66")
	dropBg      = s.Hex("#4DA3FF22")
	dropEdge    = s.Hex("#4DA3FF88")
	dropText    = s.Hex("#000000CC")
)

var (
	chrome = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(14), s.Radius(18), s.Background(chromeBg),
		s.BorderWidth(1), s.BorderColor(chromeEdge), s.Overflow(s.Clip))
	// overlay covers the whole card, over its padding
	overlay = s.Of(s.Position(s.Absolute), s.Left(-14), s.Right(-14), s.Top(-14), s.Bottom(-14))
	glow    = s.Of(overlay, ui.GradientFill(ui.LinearGradient{From: s.Hex("#FFFFFF55"), To: s.Hex("#FFFFFF00"), Angle: 180}))
	dropped = s.Of(overlay, s.Radius(18), s.Background(dropBg), s.BorderWidth(2), s.BorderColor(dropEdge), s.Align(s.Center), s.Justify(s.Center))
	centred = s.Of(s.Align(s.Center), s.Justify(s.Center))

	closeLook = s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(28), s.Height(28), s.Radius(14),
		s.Background(closeBg), s.BorderWidth(1), s.BorderColor(pillEdge), centred)
	pillLook = s.Of(s.Height(28), s.Radius(14), s.Background(pillBg), s.BorderWidth(1), s.BorderColor(pillEdge), centred,
		s.Hover(s.Background(pillHover)), s.Pressed(s.Background(pillPressed)))
	pillText = s.Of(s.FontSize(12), s.TextColor(textStrong), s.SingleLine(true))

	handleLook = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(10), s.Radius(18), s.Background(cardBg),
		s.BorderWidth(1), s.BorderColor(cardEdge), s.Align(s.Center), s.Justify(s.Center))
	nameText  = s.Of(s.FontSize(12), s.TextColor(textStrong), s.SingleLine(true), s.Ellipsis("…"))
	sizeText  = s.Of(s.FontSize(12), s.FontWeight(600), s.TextColor(textStrong))
	titleText = s.Of(s.FontSize(11), s.TextColor(textSoft), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(240))
	metaText  = s.Of(s.FontSize(11), s.TextColor(textSoft), s.SingleLine(true), s.Ellipsis("…"))

	itemLook = s.Of(s.Gap(10), s.Align(s.Center), s.Justify(s.Start), s.BorderWidth(1), s.Margin(0, 12, 12, 0))
)

// View is the window's content. It is made once and follows the fields
// through changed.
func (m *Model) View() {
	ui.Current().Root().Style(s.Background(s.Transparent))
	ui.Box().Style(chrome).DragWindow().
		OnDataDragOver(func(_ transfer.Offer, over bool) {
			m.draggedOver().Set(over && !m.draggingOut)
		}).
		OnDataDrop(dropOptions, func(d transfer.Drop) {
			m.draggedOver().Set(false)
			if m.draggingOut {
				return
			}
			if files, err := d.Data.Files(); err == nil {
				m.AddFiles(files)
			}
		}).
		Children(func() {
			ui.DynamicOn(m.layout, func(l layout) {
				if l.expanded {
					m.expanded(l.list)
				} else {
					ui.Dynamic(m.compact)
				}
			})
			// a soft light from the top, over the content (as 0.11 painted the
			// absolute elements after the others)
			ui.Box().Style(glow).PassThrough(true)
			ui.Show(m.draggedOver(), func() {
				ui.Column().Style(dropped).PassThrough(true).Children(func() {
					ui.Text("松开以放入").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(dropText))
				})
			})
			m.closeButton()
		})
}

// layout is what decides the shape of the window: folded or open, and, open,
// a list of the files or a grid of the one.
type layout struct{ expanded, list bool }

func (m *Model) layout() layout {
	m.revision().Get()
	return layout{m.Expanded, !m.Grid || len(m.Items) > 1}
}

// closeButton is the × in the corner: a round pill of 28.
func (m *Model) closeButton() {
	ui.ButtonBase().Label("关闭").OnClick(m.Close).Style(closeLook).Children(func() {
		ui.Text("×").Style(s.FontSize(18), s.TextColor(textStrong))
	})
}

// pill is a small round button of the header.
func pill[V ui.StringValue](label V, w float32, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(pillLook, s.Width(w)).Children(func() {
		ui.Text(label).Style(pillText)
	})
}

// compact is the folded shelf, made anew with each change (read in a
// Dynamic): it shows one file, or the newest of several.
func (m *Model) compact() {
	m.revision().Get()
	handle := ui.Column().Style(handleLook)
	if m.Pinned && len(m.Items) > 0 {
		// The whole shelf can be dragged out from here.
		handle.DragDataFrom(func() transfer.Data { return m.dragData(m.AllPaths()) }, m.dragOptions())
	}
	handle.Children(func() {
		switch len(m.Items) {
		case 0:
		case 1:
			m.icon(m.Items[0], 56)
			ui.Text(m.Items[0].Name).Style(nameText, s.MaxWidth(190))
			pill("展开", 40, m.ToggleExpanded) // the details and the choice of grid or list
		default:
			// A stack: the newest file and how many there are.
			m.icon(m.Items[len(m.Items)-1], 56)
			ui.Text(m.TotalSize()).Style(sizeText)
			pill(m.CountBadge(), 70, m.FoldStack)
		}
	})
}

// several says that the shelf holds more than one file.
func (m *Model) several() bool {
	m.revision().Get()
	return len(m.Items) > 1
}

func (m *Model) expanded(list bool) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.PaddingEnd(38)).Children(func() {
			ui.Show(m.several, func() {
				pill("折叠", 40, m.FoldStack)
			}, func() {
				pill("收起", 40, m.ToggleExpanded)
			})
			ui.Column().Style(s.Grow(1), s.Gap(2), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { m.revision().Get(); return m.TotalSize() }).Style(sizeText)
				ui.Text(func() string { m.revision().Get(); return m.Title() }).Style(titleText)
			})
			ui.Show(func() bool { return !m.several() }, func() {
				pill(func() string {
					m.revision().Get()
					if m.Grid {
						return "列表"
					}
					return "网格"
				}, 40, m.ToggleView)
			})
		})

		if !list {
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				ui.Row().Style(s.Wrap(true)).Children(func() {
					ui.DynamicOn(m.lone, func(f shelfFile) {
						if f.Path != "" {
							m.item(f, 210, 96)
						}
					})
				})
			})
			return
		}
		// Dropping thousands of files must not build a row for each of them:
		// the list makes the visible ones only, and makes anew only the row of
		// a file that changed (its icon come).
		ui.List(m.files, func(f shelfFile) string { return f.Path }, func(f shelfFile, _ ui.ListRow) {
			m.item(f, 0, 0)
		}).RowLabel(func(f shelfFile) string { return f.Name }).Style(s.Grow(1))
	})
}

// file is what the element of a file is made from: the item without its
// being chosen, which bindings follow. Choosing a file, as a drag from it
// does, must not make its element anew under the pointer: the drag would
// be lost with it.
type shelfFile struct {
	Path, Name    string
	Size          int64
	Width, Height int
	Icon          *ui.Bitmap
}

func fileOf(it Item) shelfFile {
	return shelfFile{it.Path, it.Name, it.Size, it.Width, it.Height, it.Icon}
}

func (f shelfFile) item() Item {
	return Item{Path: f.Path, Name: f.Name, Size: f.Size, Width: f.Width, Height: f.Height, Icon: f.Icon}
}

// files are the files of the shelf, for the list.
func (m *Model) files() []shelfFile {
	m.revision().Get()
	out := make([]shelfFile, len(m.Items))
	for i, it := range m.Items {
		out[i] = fileOf(it)
	}
	return out
}

// lone is the one file of the grid, the zero file when there is none.
func (m *Model) lone() shelfFile {
	m.revision().Get()
	if len(m.Items) == 0 {
		return shelfFile{}
	}
	return fileOf(m.Items[0])
}

// chosen says that the file at path is chosen.
func (m *Model) chosen(path string) bool {
	m.revision().Get()
	i := m.indexOf(path)
	return i >= 0 && m.Items[i].Selected
}

// indexOf is the place of the file at path on the shelf, -1 when it is gone.
func (m *Model) indexOf(path string) int {
	return slices.IndexFunc(m.Items, func(it Item) bool { return it.Path == path })
}

// item is one file of the expanded shelf: a press chooses it (Ctrl adds), a
// drag takes it, or all the chosen ones, out.
func (m *Model) item(f shelfFile, w, h int) {
	it := f.item()
	grid := w > 0
	pad, radius, tile := float32(10), float32(14), float32(34)
	size := s.Width(s.Fill)
	if grid {
		pad, radius, tile = 12, 16, 44
		size = s.Of(s.Width(float32(w)), s.Height(float32(h)))
	}
	look := s.Of(itemLook, s.Padding(pad), s.Radius(radius), size,
		s.Background(func() s.Color {
			if m.chosen(it.Path) {
				return pickBg
			}
			return cardBg
		}),
		s.BorderColor(func() s.Color {
			if m.chosen(it.Path) {
				return pickEdge
			}
			return cardEdge
		}))
	ui.ButtonBase().Label(it.Name).
		OnClick(func() {
			m.Select(m.indexOf(it.Path), ui.Current().Modifiers()&ui.Ctrl != 0)
		}).
		DragDataFrom(func() transfer.Data {
			i := m.indexOf(it.Path)
			if i >= 0 && !m.Items[i].Selected {
				m.Select(i, false)
			}
			return m.dragData(m.PathsOf(i))
		}, m.dragOptions()).
		Style(look).
		Children(func() {
			m.tile(it, tile)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(it.Name).Style(nameText)
				if meta := it.Meta(); meta != "" {
					ui.Text(meta).Style(metaText)
				}
			})
		})
}

// tile is the square of an item: the colour of its type, faint, under the
// icon of the system.
func (m *Model) tile(it Item, size float32) {
	r, g, b := it.TypeColor()
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size/3.6), s.Background(s.RGBA(r, g, b, 0.18)), centred).Children(func() {
		if it.Icon != nil {
			ui.Image(it.Icon).Style(s.Width(size*0.82), s.Height(size*0.82))
			return
		}
		ui.Text(it.Badge()).Style(s.FontWeight(700), s.FontSize(size/3.2), s.TextColor(glyphColor))
	})
}

// icon is the icon of the system when there is one, else a badge with the
// extension in the color of its type.
func (m *Model) icon(it Item, size float32) {
	if it.Icon != nil {
		ui.Image(it.Icon).Style(s.Width(size), s.Height(size))
		return
	}
	r, g, b := it.TypeColor()
	ui.Column().Style(s.Width(size), s.Height(size), s.Radius(10), s.Background(s.RGB(r, g, b)), centred).Children(func() {
		ui.Text(it.Badge()).Style(s.FontWeight(s.Bold), s.FontSize(size/4), s.TextColor(s.RGB(255, 255, 255)))
	})
}

// dragData makes the files a drag takes along, and notes that the drag is
// ours, so that the shelf does not take them in again.
func (m *Model) dragData(paths []string) transfer.Data {
	m.draggingOut = true
	d, err := transfer.FileData(paths...)
	if err != nil {
		m.draggingOut = false
		return transfer.Data{}
	}
	return d
}

func (m *Model) dragOptions() transfer.DragOptions {
	return transfer.DragOptions{Operations: transfer.Copy, Done: func(transfer.Result) { m.draggingOut = false }}
}
