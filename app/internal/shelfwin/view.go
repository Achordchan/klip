package shelfwin

import (
	"slices"

	"klip/internal/look"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

var dropOptions = transfer.DropOptions{
	Formats:    []transfer.Format{transfer.FileList, transfer.URIList},
	Operations: transfer.Copy,
}

// The look of the shelf is the look of the other windows of Klip: the
// colours of the palette, which follow the system's light or dark
// appearance, an opaque frame with a hairline edge, bordered buttons, and
// cards of files on it.
var (
	col = look.Colors
	// the blue of the palette, faint: a chosen file, files dragged over
	tint = s.LightDark(s.Hex("#3B82F61A"), s.Hex("#3B82F62E"))
	// the window under files dragged over it: opaque, to hide what is there
	dropFill = s.LightDark(look.PaletteFor(false).Background.Mix(look.PaletteFor(false).Blue, 0.1),
		look.PaletteFor(true).Background.Mix(look.PaletteFor(true).Blue, 0.16))
)

const (
	inset    = 12  // the padding of the frame
	gridCard = 184 // the side of the card of the one file in the grid
)

var (
	frame = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(inset), s.Radius(12), s.Background(col.Background),
		s.BorderWidth(1), s.BorderColor(col.Border), s.Overflow(s.Clip))
	// overlay covers the whole frame inside its edge (an absolute element is
	// placed from the frame's edge, not from its padding)
	overlay = s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0))
	dropped = s.Of(overlay, s.Radius(11), s.Background(dropFill), s.BorderWidth(2), s.BorderColor(col.Blue),
		s.Gap(8), s.Align(s.Center), s.Justify(s.Center))
	centred = s.Of(s.Align(s.Center), s.Justify(s.Center))

	closeLook = s.Of(s.Position(s.Absolute), s.Top(inset+2), s.Right(inset), s.Width(28), s.Height(28), s.Radius(8), centred,
		s.Hover(s.Background(col.Hover)), s.Pressed(s.Background(col.Pressed)))
	icon14 = s.Of(s.Width(14), s.Height(14), s.TextColor(col.Muted))

	// buttonLook is look.Button's, at the size of a caption
	buttonLook = s.Of(s.Height(28), s.Padding(0, 12), s.Radius(6), s.BorderWidth(1), s.BorderColor(col.Border),
		s.Background(col.Control), centred,
		s.Hover(s.Background(col.Hover)), s.Pressed(s.Background(col.Pressed)))
	buttonText = s.Of(s.FontSize(look.FontCaption), s.TextColor(col.Text), s.SingleLine(true))

	titleText = s.Of(s.FontSize(look.FontTitle), s.FontWeight(s.Semibold), s.TextColor(col.Text),
		s.SingleLine(true), s.Ellipsis("…"))
	nameText = s.Of(s.FontSize(look.FontBody), s.TextColor(col.Text), s.SingleLine(true), s.Ellipsis("…"))
	sizeText = s.Of(s.FontSize(look.FontBody), s.FontWeight(s.Semibold), s.TextColor(col.Text))
	metaText = s.Of(s.FontSize(look.FontCaption), s.TextColor(col.Muted), s.SingleLine(true), s.Ellipsis("…"))
	hintText = s.Of(s.FontSize(look.FontCaption), s.TextColor(col.Muted))
	dropText = s.Of(s.FontSize(look.FontBody), s.FontWeight(s.Semibold), s.TextColor(col.Blue))

	// the empty shelf: a dashed place to drop on, below the close button
	emptyLook = s.Of(s.Width(s.Fill), s.Grow(1), s.MarginTop(36), s.Gap(8), s.Radius(look.CardRadius),
		s.BorderWidth(1), s.BorderStyle(s.Dashed), s.BorderColor(col.Border), centred)

	itemLook = s.Of(s.BorderWidth(1), s.Radius(look.CardRadius))
	itemFace = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
		s.Radius(look.CardRadius-1), s.Hover(s.Background(s.LightDark(s.Hex("#0000000A"), s.Hex("#FFFFFF0D")))))
)

// View is the window's content. It is made once and follows the fields
// through changed.
func (m *Model) View() {
	look.Apply(false)
	ui.Current().Root().Style(s.Background(look.Backdrop(col.Background)))
	ui.Column().Style(frame).DragWindow().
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
				switch {
				case l.expanded:
					m.expanded(l.list)
				case l.empty:
					empty()
				default:
					ui.Dynamic(m.compact)
				}
			})
			ui.Show(m.draggedOver(), func() {
				ui.Column().Style(dropped).PassThrough(true).Children(func() {
					ui.Icon(glyph(pathDrop)).Style(s.Width(22), s.Height(22), s.TextColor(col.Blue))
					ui.Text("松开以放入").Style(dropText)
				})
			})
			m.closeButton()
		})
}

// layout is what decides the shape of the window: folded or open, and, open,
// a list of the files or a grid of the one; folded, whether there is any.
type layout struct{ expanded, list, empty bool }

func (m *Model) layout() layout {
	m.revision().Get()
	return layout{m.Expanded, !m.Grid || len(m.Items) > 1, len(m.Items) == 0}
}

// empty is the shelf with nothing on it: where to drop.
func empty() {
	ui.Column().Style(emptyLook).Children(func() {
		ui.Icon(glyph(pathDrop)).Style(s.Width(22), s.Height(22), s.TextColor(col.Muted2))
		ui.Text("拖入文件").Style(hintText)
	})
}

// closeButton is the × in the corner, as in the About window.
func (m *Model) closeButton() {
	ui.ButtonBase().Label("关闭").OnClick(m.Close).Style(closeLook).Children(func() {
		ui.Icon(glyph(pathClose)).Style(icon14)
	})
}

// button is a small button of the shelf: look.Button at the size of a
// caption.
func button[V ui.StringValue](label V, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(buttonLook).Children(func() {
		ui.Text(label).Style(buttonText)
	})
}

// compact is the folded shelf, made anew with each change (read in a
// Dynamic): it shows one file, or the newest of several.
func (m *Model) compact() {
	m.revision().Get()
	handle := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10), centred)
	if m.Pinned && len(m.Items) > 0 {
		// The whole shelf can be dragged out from here.
		handle.DragDataFrom(func() transfer.Data { return m.dragData(m.AllPaths()) }, m.dragOptions())
	}
	handle.Children(func() {
		switch len(m.Items) {
		case 0:
		case 1:
			m.icon(m.Items[0], 56)
			ui.Text(m.Items[0].Name).Style(nameText, s.MaxWidth(180))
			button("展开", m.ToggleExpanded) // the details and the choice of grid or list
		default:
			// A stack: the newest file on the cards of the others, and
			// how many there are.
			m.stack(m.Items[len(m.Items)-1])
			ui.Text(m.TotalSize()).Style(sizeText)
			button(m.CountBadge(), m.FoldStack)
		}
	})
}

// stack is the icon of the newest file on two cards, the others.
func (m *Model) stack(top Item) {
	const size = 56
	card := func(off float32) {
		ui.Box().Style(s.Position(s.Absolute), s.Left(off), s.Top(-off), s.Width(size), s.Height(size),
			s.Radius(12), s.Background(col.Panel), s.BorderWidth(1), s.BorderColor(col.Border))
	}
	ui.Box().Style(s.Width(size), s.Height(size), s.MarginTop(8)).Children(func() {
		card(8)
		card(4)
		ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Children(func() {
			m.icon(top, size)
		})
	})
}

// several says that the shelf holds more than one file.
func (m *Model) several() bool {
	m.revision().Get()
	return len(m.Items) > 1
}

func (m *Model) expanded(list bool) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12)).Children(func() {
		// the title, its actions, and room for the close button
		ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Gap(8), s.Align(s.Center), s.PaddingEnd(36)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(func() string { m.revision().Get(); return m.Title() }).Style(titleText)
				ui.Text(func() string { m.revision().Get(); return m.TotalSize() }).Style(metaText)
			})
			ui.Show(func() bool { return !m.several() }, func() {
				button(func() string {
					m.revision().Get()
					if m.Grid {
						return "列表"
					}
					return "网格"
				}, m.ToggleView)
			})
			ui.Show(m.several, func() {
				button("折叠", m.FoldStack)
			}, func() {
				button("收起", m.ToggleExpanded)
			})
		})

		if !list {
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingTop(40)).Children(func() {
					ui.DynamicOn(m.lone, func(f shelfFile) {
						if f.Path != "" {
							m.item(f, true)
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
			m.item(f, false)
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
// drag takes it, or all the chosen ones, out. Its being chosen shows in the
// colours of its card, which follow it without making the card anew.
// In the grid the one file is a big square card, in the list a row.
func (m *Model) item(f shelfFile, grid bool) {
	it := f.item()
	size := s.Of(s.Width(s.Fill), s.MarginBottom(6))
	if grid {
		size = s.Of(s.Width(gridCard), s.Height(gridCard))
	}
	pick := func(on, off s.Color) func() s.Color {
		return func() s.Color {
			if m.chosen(it.Path) {
				return on
			}
			return off
		}
	}
	look := s.Of(itemLook, size,
		s.Background(pick(tint, col.Panel)),
		s.BorderColor(pick(col.Blue, col.Border)))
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
			// The light of the pointer is a wash on the card's colour,
			// whichever it is: the attributes of a state are constants.
			if grid {
				ui.Column().Style(itemFace, s.Padding(14), s.Gap(4), s.Justify(s.Center)).Children(func() {
					m.tile(it, 72)
					ui.Text(it.Name).Style(nameText, s.MarginTop(8), s.MaxWidth(gridCard-28))
					if meta := it.Meta(); meta != "" {
						ui.Text(meta).Style(metaText, s.MaxWidth(gridCard-28))
					}
				})
				return
			}
			ui.Row().Style(itemFace, s.Padding(8), s.Gap(10), s.Justify(s.Start)).Children(func() {
				m.tile(it, 36)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(it.Name).Style(nameText)
					if meta := it.Meta(); meta != "" {
						ui.Text(meta).Style(metaText)
					}
				})
			})
		})
}

// typeColors are the colour of an item's type, and that colour faint, for
// a badge on a tint; the dark theme has the letters lighter.
func typeColors(it Item) (ink, wash s.Color) {
	r, g, b := it.TypeColor()
	c := s.RGB(r, g, b)
	return s.LightDark(c, c.Mix(s.RGB(255, 255, 255), 0.45)), s.LightDark(s.RGBA(r, g, b, 0.12), s.RGBA(r, g, b, 0.24))
}

// tile is the square of an item: the icon of the system, or the extension
// on a faint square of the colour of its type.
func (m *Model) tile(it Item, size float32) {
	if it.Icon != nil {
		ui.Image(it.Icon).Style(s.Width(size), s.Height(size))
		return
	}
	ink, wash := typeColors(it)
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(8), s.Background(wash), centred).Children(func() {
		ui.Text(it.Badge()).Style(s.FontWeight(s.Bold), s.FontSize(size/3.6), s.TextColor(ink))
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
	ui.Column().Style(s.Width(size), s.Height(size), s.Radius(12), s.Background(s.RGB(r, g, b)), centred).Children(func() {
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
