package panel

import (
	"fmt"
	"runtime"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/model"
)

// View is the window's content.
func (m *Model) View() {
	c := ui.Current()
	ApplyTypography()
	m.refresh()
	p := PaletteFor(c.Theme().Dark)
	// TODO(mygo 1.0): .Background(WindowBackdrop(p.Background)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	c.Root().Style(style.Background(WindowBackdrop(p.Background)))

	var act *action
	if m.dlg == nil {
		act = m.keys()
	}
	if runtime.GOOS == "darwin" {
		// TODO(mygo 1.0): c.OnShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown; for the keys while the focus is inside an element, el.OnShortcut(mods, key, fn)
		c.OnShortcut(ui.Cmd, ui.KeyQ, m.Host.Quit)
		c.OnShortcut(ui.Cmd, ui.KeyComma, m.Host.ShowPrefs)
	}

	var hov *model.Item
	var hovRect ui.Rect
	ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// TODO(mygo 1.0): .Background(p.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.Background), style.BorderWidth(1), style.BorderColor(p.Divider), style.Radius(14), style.Overflow(style.Clip)).Children(func() {
			m.topBar(p)
			m.body(p, &act, &hov, &hovRect)
			m.bottomBar(p, &act)
		})
		m.toastView(p)
		m.dialogView(p)
	})
	m.hovering(hov, hovRect)

	if act != nil {
		m.run(*act)
	}
}

// keys is the keyboard of the window while no box is open (MainWindow's
// KeyBindings): Enter and the arrows belong to the search box while it has
// the focus (see searchKey), and act on the list when it has it.
func (m *Model) keys() *action {
	c := ui.Current()
	var act *action
	cur, ok := m.current()
	ui.Shortcut(0, ui.KeyEscape, func() {
		m.Host.Hide()
	})
	ui.Shortcut(0, ui.KeyDown, func() {
		m.choose(m.chosen + 1)
	})
	ui.Shortcut(0, ui.KeyUp, func() {
		m.choose(m.chosen - 1)
	})
	if ok {
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
		switch {
		case c.Shortcut(0, ui.KeyEnter):
			act = &action{kind: "apply", item: cur}
		case c.Shortcut(0, ui.KeyDelete) && m.query == "":
			act = &action{kind: "delete", item: cur}
		case c.Shortcut(ui.Ctrl, ui.KeyP):
			act = &action{kind: "pin", item: cur}
		}
	}
	ui.Shortcut(ui.Ctrl, ui.KeyF, func() {
		m.input.Focus()
	})
	return act
}

// searchKey takes the keys that move through the list from the search box:
// the box would otherwise keep Enter and the arrows for itself. It runs on
// the UI thread, between frames.
func (m *Model) searchKey(k ui.TextKey) bool {
	m.refresh()
	cur, ok := m.current()
	switch {
	case k.Mods == ui.Ctrl && k.Key == ui.KeyBackspace:
		m.query = ""
	case k.Mods == ui.Ctrl && k.Key == ui.KeyP && m.dlg == nil:
		// The box would take it for "previous line".
		if ok {
			m.run(action{kind: "pin", item: cur})
		}
	case k.Mods == ui.Ctrl && k.Key == ui.KeyF:
		// Already here.
	case k.Mods == 0 && k.Key == ui.KeyDelete && m.query == "" && m.dlg == nil:
		if ok {
			m.run(action{kind: "delete", item: cur})
		}
	case k.Mods != 0:
		return false
	case k.Key == ui.KeyDown:
		m.choose(m.chosen + 1)
	case k.Key == ui.KeyUp:
		m.choose(m.chosen - 1)
	case k.Key == ui.KeyEnter:
		if ok && m.dlg == nil {
			m.run(action{kind: "apply", item: cur})
		}
	default:
		return false
	}
	m.redraw()
	return true
}

// ---- pieces

func hline(p Palette) {
	// TODO(mygo 1.0): .Background(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(p.Divider))
}

// button is a Button of the window: the face of a control, a border, the
// hover and the pressed colour.
func button(p Palette, label string) ui.Element {
	return Button(p, label, 4, 10, 12)
}

// Button is the Button of the windows of Klip, with the padding and text
// size the window asks for.
func Button(p Palette, label string, padV, padH, font float32) ui.Element {
	b := ui.ButtonBase()
	bg := p.Control
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case b.Pressed():
		bg = p.Pressed
	case b.Hovered():
		bg = p.Hover
	}
	// TODO(mygo 1.0): .Center is an attribute now: put s.Center(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	return b.Padding(padV, padH).Radius(6).Border(1, p.Border).Background(bg).Center().Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(font), style.TextColor(p.Text), style.SingleLine(true))
	})
}

func (m *Model) topBar(p Palette) {
	// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(10), style.Align(style.Center), style.Background(p.Panel)).DragWindow().Children(func() {
		about := ui.ButtonBase()
		bg := p.Control
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if about.Pressed() {
			bg = p.Pressed
		} else if about.Hovered() {
			bg = p.Hover
		}
		// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		about.Padding(4, 10).Radius(8).Border(1, p.Border).Background(bg).Cursor(style.CursorPointer).Label("关于").Justify(style.Center).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("关于").Style(style.FontSize(12), style.TextColor(p.Muted))
		})
		about.OnClick(func() {
			m.Host.ShowAbout(about.Bounds())
		})
		// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Grow(1), style.Height(30), style.Padding(0, 8), style.Align(style.Center), style.Background(p.Control), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(4)).Children(func() {
			// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep m.query in a *ui.Signal and pass it
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			ui.TextInputBase(&m.query).
				Placeholder("搜索").OnTextKey(m.searchKey).Bind(&m.input).Style(style.Grow(1), style.FontSize(14), style.TextColor(p.Text)).
				Label("搜索")
		})
	})
	hline(p)
}

func (m *Model) body(p Palette, act **action, hov **model.Item, hovRect *ui.Rect) {
	ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.sec == sectionAll {
			entry := ui.ButtonBase()
			bg := style.Transparent
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case entry.Pressed():
				bg = p.Pressed
			case entry.Hovered():
				bg = p.Hover
			}
			// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .AlignItems is an attribute now: put s.AlignItems(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .FillWidth is an attribute now: put s.FillWidth(…) in the element's Style, given a signal or a function of the state
			entry.FillWidth().Padding(7, 10).Gap(10).AlignItems(style.Center).Background(bg).Radius(0).
				Cursor(style.CursorPointer).Label("常用剪贴").Tooltip("打开常用剪贴").Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("常用剪贴").Style(style.FontSize(13), style.TextColor(p.Text), style.Grow(1))
				// TODO(mygo 1.0): .TextColor(p.Muted2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("›").Style(style.FontSize(16), style.TextColor(p.Muted2))
			})
			entry.OnClick(func() {
				m.enter(sectionFavorites)
			})
			hline(p)
		} else {
			// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(8), style.Align(style.Center), style.Background(p.Panel)).Children(func() {
				button(p, "返回").Label("返回").OnClick(func() {
					m.enter(sectionAll)
				})
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("常用剪贴").Style(style.TextColor(p.Text), style.FontSize(13))
			})
			hline(p)
		}

		rows := m.rows()
		// The choice is the model's own (m.chosen), drawn by the rows: the
		// list would move it with the item it remembers when the order
		// changes.
		m.list.Key = func(i int) any { return rows[i].ID }
		m.list.Label = func(i int) string { return RowText(rows[i]) }
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&m.list, len(rows), func(i int) {
			if a := m.row(p, rows, i, hov, hovRect); a != nil {
				*act = a
			}
		}).Style(style.Grow(1))
	})
}

// row builds one row and returns what the user did to it.
func (m *Model) row(p Palette, rows []model.Item, i int, hov **model.Item, hovRect *ui.Rect) *action {
	it := rows[i]
	text := p.Text
	if i%2 == 0 {
		text = p.Muted // the first row, the third, ...
	}
	var act *action
	ui.Column().Style(style.Width(style.Fill)).Children(func() {
		btn := ui.ButtonBase()
		bg := style.Transparent
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		switch {
		case btn.Dragging():
		case i == m.chosen || btn.Pressed():
			bg = p.Pressed
		case btn.Hovered():
			bg = p.Hover
		}
		// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if _, over := ui.DragOver[dragRow](btn); over {
			bg = p.Pressed
		}
		if m.flashID == it.ID && m.Now().Before(m.flashUntil) {
			bg = p.Hover
		}
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .AlignItems is an attribute now: put s.AlignItems(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.FillWidth(…) in the element's Style, given a signal or a function of the state
		btn.FillWidth().Padding(7, 10).Gap(10).AlignItems(style.Center).Radius(0).Background(bg).
			Label(RowText(it)).Drag(dragRow{ID: it.ID})
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		if btn.Dragging() {
			// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
			btn.Style(ui.LiveOpacity(0.55))
		}
		btn.Children(func() {
			if it.Pinned {
				// TODO(mygo 1.0): .TextColor(p.Star) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("★").Style(style.FontSize(12), style.TextColor(p.Star), style.Width(16))
			}
			if it.Kind == model.KindImage {
				m.imageCell(p, it, text)
			} else {
				// TODO(mygo 1.0): .TextColor(text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(RowText(it)).Style(style.FontSize(13), style.TextColor(text), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if tag := Tag(it); tag != "" {
				// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Size(44, 18).Style(style.Radius(4), style.Background(p.Control), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tag).Style(style.FontSize(9), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
			}
		})
		btn.ContextMenu(func(menu *ui.Menu) {
			if menu.Item("加入收藏/取消收藏").Chosen() {
				act = &action{kind: "pin", item: it}
			}
			if menu.Item("添加备注").Chosen() {
				act = &action{kind: "note", item: it}
			}
			menu.Separator()
			if menu.Item("删除").Chosen() {
				act = &action{kind: "delete", item: it}
			}
		})
		// TODO(mygo 1.0): RightClicked() is gone: use .ContextMenu or .OnPointer
		if btn.RightClicked() {
			m.chosen = i
		}
		// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d, ok := ui.Drop[dragRow](btn); ok && d.ID != it.ID {
			act = &action{kind: "move", item: it, from: d.ID}
		} else if btn.Clicked() {
			m.chosen = i
			act = &action{kind: "apply", item: it}
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		if btn.Hovered() && !btn.Dragging() {
			cp := it
			*hov, *hovRect = &cp, btn.Bounds()
		}
		hline(p)
		if i == len(rows)-1 {
			// Below the last row: a dragged row dropped here goes to the end
			// (on a row, it goes before that row).
			end := ui.Row().Style(style.Width(style.Fill), style.Height(16))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d, over := ui.DragOver[dragRow](end); over && d.ID != it.ID {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				end.Background(p.Pressed)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d, ok := ui.Drop[dragRow](end); ok && d.ID != it.ID {
				act = &action{kind: "move", from: d.ID, toEnd: true}
			}
		}
	})
	return act
}

// imageCell is the middle of the row of an image: a small picture and what
// is known of the file.
func (m *Model) imageCell(p Palette, it model.Item, text style.Color) {
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(10), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Size(36, 36).Style(style.Radius(6), style.Background(p.Control), style.Overflow(style.Clip)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bm := m.thumbs.get(model.Str(it.ImageFilePath), m.rowsMark, m.Redraw); bm != nil {
				ui.Image(bm).Fit(ui.Cover).Size(36, 36)
			}
		})
		info := m.infos.get(model.Str(it.ImageFilePath), m.Redraw)
		if info == "" {
			info = "IMG"
		}
		ui.Text(info).Style(style.FontSize(13), style.TextColor(text), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
	})
}

func (m *Model) bottomBar(p Palette, act **action) {
	hline(p)
	sv := m.Host.Sync()
	// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Background(p.Panel)).DragWindow().Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Muted2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.Host.Version()).Style(style.FontSize(11), style.TextColor(p.Muted2), style.SingleLine(true))

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v := m.Host.UpdateAvailable(); v != "" {
			label, tip := "更新", "发现新版本 "+v+"，点击立即更新"
			applying := m.Host.UpdateApplying()
			if applying {
				label, tip = "更新中...", "正在下载并应用更新，请稍候"
			}
			b := ui.ButtonBase()
			bg := p.UpdateBg
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if b.Hovered() && !applying {
				bg = p.UpdateBg.Mix(style.RGB(0, 0, 0), 0.08)
			}
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			b.Padding(3, 8).Radius(4).Border(1, p.UpdateEdge).Background(bg).Disabled(applying).Label(label).Tooltip(tip).Children(func() {
				ui.Text(label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(style.RGB(255, 255, 255)), style.SingleLine(true))
			})
			b.OnClick(func() {
				m.Host.ShowUpdate()
			})
		}

		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if sv.Progress {
				// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Padding(6, 10), style.Gap(10), style.Align(style.Center), style.Background(p.Control), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(8), style.Overflow(style.Clip)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(sv.ProgressText()).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(120))
					ui.ProgressBar(float64(sv.Percent)/100).Style(style.Grow(1), style.Height(12), style.MinWidth(0))
				})
			}
		})

		ui.Image(cloudIcon(sv.Icon(), p)).Size(18, 18).Tooltip(sv.Tip()).Label("云同步")

		button(p, "设置").Label("设置").OnClick(func() {
			m.Host.ShowPrefs()
		})
		// TODO(mygo 1.0): this handler changes *act, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		button(p, "清除").Label("清除").OnClick(func() {
			*act = &action{kind: "clear"}
		})
	})
}

func (m *Model) toastView(p Palette) {
	if m.toast == "" || !m.Now().Before(m.toastUntil) {
		return
	}
	ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(12), style.Justify(style.Center)).PassThrough(true).Children(func() {
		// TODO(mygo 1.0): .Background(p.ToastBg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Padding(8, 12), style.Radius(8), style.Background(p.ToastBg)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.ToastText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.toast).Style(style.FontSize(13), style.TextColor(p.ToastText))
		})
	})
}

// dialogView is the note box or the question, over the window.
func (m *Model) dialogView(p Palette) {
	d := m.dlg
	if d == nil {
		return
	}
	// Modal, over the window: the focus goes into the dialog and Tab goes
	// round inside it; the rows and buttons behind it (which apply an item
	// and hide the window, losing a note being written) take no keys.
	ui.Overlay(func() {
		back := ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0), style.Background(style.RGBA(0, 0, 0, 0.25)), style.Align(style.Center), style.Justify(style.Center)).Modal()
		// TODO(mygo 1.0): OverlayShortcut(mods, key) is gone: use .OverlayShortcut(mods, key, func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		if back.OverlayShortcut(0, ui.KeyEscape) {
			m.dlg = nil
			m.input.Focus()
			return
		}
		back.Children(func() { m.dialogBox(p, d) })
	})
}

// dialogBox is the box of the dialog d, in the style of the other windows:
// the radius of a card, a field and buttons as everywhere else.
func (m *Model) dialogBox(p Palette, d *dialog) {
	// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(328), style.Padding(16), style.Gap(0), style.Background(p.Panel), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(CardRadius)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(d.title).Style(style.FontSize(FontTitle), style.FontWeight(600), style.TextColor(p.Text))
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch d.kind {
		case "note":
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
			ui.Text(d.hint).Style(style.FontSize(FontCaption), style.TextColor(p.Muted)).Margin(6, 0, 0)
			// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
			ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Background(p.Control), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(6)).Margin(10, 0, 0).Children(func() {
				if d.focus {
					d.focus = false
					m.noteHand.Focus()
				}
				// TODO(mygo 1.0): ui.TextAreaBase takes a signal in 1.0, not a pointer: keep d.text in a *ui.Signal and pass it
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
				ui.TextAreaBase(&d.text).Bind(&m.noteHand).Style(style.Width(style.Fill), style.MinHeight(80), style.FontSize(FontBody), style.TextColor(p.Text)).Label("备注")
			})
		default:
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
			ui.Text(d.hint).Style(style.FontSize(FontBody), style.TextColor(p.Muted), style.Width(style.Fill)).Margin(8, 0, 0)
		}
		// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Margin(14, 0, 0).Children(func() {
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			cancel := Button(p, "取消", 5, 11, FontBody).Label("取消").Clicked()
			okButton := PrimaryButton
			if d.danger {
				okButton = DangerButton
			}
			ok := okButton(p, d.ok).Clicked()
			if cancel {
				m.dlg = nil
				m.input.Focus()
			} else if ok {
				m.dlg = nil
				m.finish(d)
				m.input.Focus()
			}
		})
	})
}

// finish carries out what the box was asked for.
func (m *Model) finish(d *dialog) {
	switch d.kind {
	case "note":
		m.History.UpdateNote(d.item.ID, d.text)
	case "confirm":
		if d.onOK != nil {
			d.onOK()
		}
	}
}

// ---- the cloud of the bar

var (
	cloudMu    sync.Mutex
	cloudCache = map[string]*ui.SVG{}
)

const cloudPath = "M 7.5 18.8 C 5.0 18.8 3.0 16.8 3.0 14.4 C 3.0 12.1 4.6 10.2 6.9 9.8 C 7.5 6.9 10.0 4.8 13.0 4.8 " +
	"C 16.4 4.8 19.1 7.2 19.7 10.4 C 21.7 10.8 23.2 12.5 23.2 14.8 C 23.2 17.0 21.4 18.8 19.1 18.8 L 7.5 18.8"

func hex(c style.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// cloudIcon is the cloud of the bar in one of its four states: an outline
// alone when idle, with two arrows (orange) while it works, with a tick
// (green) when the last sync went well, with a cross (red) when it did not.
func cloudIcon(kind string, p Palette) *ui.SVG {
	key := kind + hex(p.Muted2)
	cloudMu.Lock()
	defer cloudMu.Unlock()
	if s, ok := cloudCache[key]; ok {
		return s
	}
	path := func(color style.Color, w float64, d string) string {
		return fmt.Sprintf(`<path d="%s" fill="none" stroke="%s" stroke-width="%g" stroke-linecap="round"/>`, d, hex(color), w)
	}
	var body string
	switch kind {
	case "working":
		body = path(p.WorkingIcon, 1.8, cloudPath) +
			path(p.WorkingIcon, 1.7, "M 8.0 13.2 C 9.0 11.3 11.1 10.3 13.1 10.6 L 12.1 9.5 M 13.2 10.6 L 12.1 9.5 M 16.0 11.0 C 15.5 13.2 13.5 14.7 11.3 14.6 L 12.4 15.7 M 11.2 14.6 L 12.4 15.7")
	case "success":
		body = path(p.OKIcon, 1.8, cloudPath) + path(p.OKIcon, 2.0, "M 9.0 13.0 L 11.6 15.5 L 16.0 10.8")
	case "error":
		body = path(p.ErrIcon, 1.8, cloudPath) + path(p.ErrIcon, 2.0, "M 10.0 10.8 L 15.0 15.8 M 15.0 10.8 L 10.0 15.8")
	default:
		body = path(p.Muted2, 1.8, cloudPath)
	}
	s := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">` + body + `</svg>`))
	cloudCache[key] = s
	return s
}
