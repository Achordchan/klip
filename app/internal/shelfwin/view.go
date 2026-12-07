package shelfwin

import (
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

// View is the window's content.
func (m *Model) View() {
	c := ui.Current()
	c.Root().Style(s.Background(s.Transparent))

	root := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(14), s.Radius(18), s.Background(chromeBg), s.BorderWidth(1), s.BorderColor(chromeEdge), s.Overflow(s.Clip)).DragWindow()
	// TODO(mygo 1.0): ui.DataDragOver is gone: use .OnDataDragOver(func(offer transfer.Offer, over bool) { … })
	_, over := ui.DataDragOver(root, dropOptions)
	m.dragOver = over && !m.draggingOut
	// TODO(mygo 1.0): ui.DropData is gone: use .OnDataDrop(options, func(d transfer.Drop) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if drop, ok := ui.DropData(root, dropOptions); ok && !m.draggingOut {
		if files, err := drop.Data.Files(); err == nil {
			m.AddFiles(files)
		}
	}

	root.Children(func() {
		// a soft light from the top
		ui.Box().Style(s.Position(s.Absolute), s.Left(-14), s.Right(-14), s.Top(-14), s.Bottom(-14), ui.GradientFill(ui.LinearGradient{From: s.Hex("#FFFFFF55"), To: s.Hex("#FFFFFF00"), Angle: 180})).PassThrough(true)

		if m.Expanded {
			m.expanded()
		} else {
			m.compact()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.dragOver {
			ui.Column().Style(s.Position(s.Absolute), s.Left(-14), s.Right(-14), s.Top(-14), s.Bottom(-14), s.Radius(18), s.Background(dropBg), s.BorderWidth(2), s.BorderColor(dropEdge), s.Align(s.Center), s.Justify(s.Center)).PassThrough(true).
				Children(func() {
					ui.Text("松开以放入").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(dropText))
				})
		}
		m.closeButton()
	})
}

// closeButton is the × in the corner: a round pill of 28.
func (m *Model) closeButton() {
	b := ui.ButtonBase()
	// TODO(mygo 1.0): .Center is an attribute now: put s.Center(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Absolute is an attribute now: put s.Absolute(…) in the element's Style, given a signal or a function of the state
	b.Absolute().Top(0).Right(0).Size(28, 28).Radius(14).Background(closeBg).Border(1, pillEdge).Center().Label("关闭").Children(func() {
		ui.Text("×").Style(s.FontSize(18), s.TextColor(textStrong))
	})
	b.OnClick(func() {
		m.Close()
	})
}

// pill is a small round button of the header.
func pill(label string, w float32) bool {
	b := ui.ButtonBase()
	bg := pillBg
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case b.Pressed():
		bg = pillPressed
	case b.Hovered():
		bg = pillHover
	}
	// TODO(mygo 1.0): .Center is an attribute now: put s.Center(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	b.Size(w, 28).Radius(14).Background(bg).Border(1, pillEdge).Center().Label(label).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(textStrong), s.SingleLine(true))
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	return b.Clicked()
}

func (m *Model) compact() {
	handle := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(10), s.Radius(18), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(cardEdge), s.Align(s.Center), s.Justify(s.Center))
	if m.Pinned && len(m.Items) > 0 {
		// The whole shelf can be dragged out from here.
		handle.DragDataFrom(func() transfer.Data { return m.dragData(m.AllPaths()) }, m.dragOptions())
	}
	handle.Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch len(m.Items) {
		case 0:
		case 1:
			m.icon(m.Items[0], 56)
			ui.Text(m.Items[0].Name).Style(s.FontSize(12), s.TextColor(textStrong), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(190))
			if pill("展开", 40) { // the details and the choice of grid or list
				m.ToggleExpanded()
			}
		default:
			// A stack: the newest file and how many there are.
			last := m.Items[len(m.Items)-1]
			m.icon(last, 56)
			ui.Text(m.TotalSize()).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(textStrong))
			if pill(m.CountBadge(), 70) {
				m.FoldStack()
			}
		}
	})
}

func (m *Model) expanded() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.PaddingEnd(38)).Children(func() {
			if len(m.Items) <= 1 {
				if pill("收起", 40) {
					m.ToggleExpanded()
				}
			} else if pill("折叠", 40) {
				m.FoldStack()
			}
			ui.Column().Style(s.Grow(1), s.Gap(2), s.Align(s.Center)).Children(func() {
				ui.Text(m.TotalSize()).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(textStrong))
				ui.Text(m.Title()).Style(s.FontSize(11), s.TextColor(textSoft), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(240))
			})
			if len(m.Items) <= 1 {
				label := "列表"
				if !m.Grid {
					label = "网格"
				}
				if pill(label, 40) {
					m.ToggleView()
				}
			}
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.Grid && len(m.Items) <= 1 {
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				ui.Row().Style(s.Wrap(true)).Children(func() {
					for i := range m.Items {
						m.item(i, 210, 96)
					}
				})
			})
			return
		}
		// Dropping thousands of files must not build a row for each of them on
		// every frame: the list makes the visible ones only.
		m.list.Key = func(i int) any { return m.Items[i].Path }
		m.list.Label = func(i int) string { return m.Items[i].Name }
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&m.list, len(m.Items), func(i int) { m.item(i, 0, 0) }).Style(s.Grow(1))
	})
}

// item is one file of the expanded shelf: a press chooses it (Ctrl adds), a
// drag takes it, or all the chosen ones, out.
func (m *Model) item(i, w, h int) {
	it := m.Items[i]
	grid := w > 0
	btn := ui.ButtonBase()
	pad, radius, tile := float32(10), float32(14), float32(34)
	if grid {
		pad, radius, tile = 12, 16, 44
	}
	// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.AlignItems(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	btn.Padding(pad).Gap(10).AlignItems(s.Center).Radius(radius).Background(cardBg).Border(1, cardEdge).
		Margin(0, 12, 12, 0).Label(it.Name)
	if grid {
		// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		btn.Width(float32(w)).Height(float32(h))
	} else {
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.FillWidth(…) in the element's Style, given a signal or a function of the state
		btn.FillWidth()
	}
	if it.Selected {
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(pickBg).Border(1, pickEdge)
	}
	btn.DragDataFrom(func() transfer.Data {
		if !m.Items[i].Selected {
			m.Select(i, false)
		}
		return m.dragData(m.PathsOf(i))
	}, m.dragOptions())
	btn.Children(func() {
		m.tile(it, tile)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(it.Name).Style(s.FontSize(12), s.TextColor(textStrong), s.SingleLine(true), s.Ellipsis("…"))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if meta := it.Meta(); meta != "" {
				ui.Text(meta).Style(s.FontSize(11), s.TextColor(textSoft), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
	btn.OnClick(func() {
		// TODO(mygo 1.0): ClickModifiers is gone: in the element's .OnClick, ui.Current().Modifiers() returns the keys its click was made with
		m.Select(i, btn.ClickModifiers()&ui.Ctrl != 0)
	})
}

// tile is the square of an item: the colour of its type, faint, under the
// icon of the system.
func (m *Model) tile(it Item, size float32) {
	r, g, b := it.TypeColor()
	// TODO(mygo 1.0): .Background(s.RGBA(r, g, b, 0.18)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Size(size, size).Style(s.Radius(size/3.6), s.Background(s.RGBA(r, g, b, 0.18)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		if it.Icon != nil {
			ui.Image(it.Icon).Size(size*0.82, size*0.82)
			return
		}
		ui.Text(it.Badge()).Style(s.FontWeight(700), s.FontSize(size/3.2), s.TextColor(glyphColor))
	})
}

// icon is the icon of the system when there is one, else a badge with the
// extension in the color of its type.
func (m *Model) icon(it Item, size float32) {
	if it.Icon != nil {
		ui.Image(it.Icon).Size(size, size)
		return
	}
	r, g, b := it.TypeColor()
	// TODO(mygo 1.0): .Background(s.RGB(r, g, b)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Size(size, size).Style(s.Radius(10), s.Background(s.RGB(r, g, b)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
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
