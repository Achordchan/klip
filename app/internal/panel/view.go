package panel

import (
	"fmt"
	"runtime"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/app"
	"klip/internal/look"
	"klip/internal/model"
)

// pal is the palette of the window, each colour following the appearance.
var pal = look.Colors

var (
	divider = s.Of(s.Width(s.Fill), s.Height(1), s.Background(pal.Divider))
	// the face of a button that is a row or a bar of the window: nothing,
	// until the pointer is on it
	quiet = s.Of(s.Background(s.Transparent), s.Hover(s.Background(pal.Hover)), s.Pressed(s.Background(pal.Pressed)))
	// updateHover is the update button under the pointer, a shade darker
	updateHover = s.LightDark(look.PaletteFor(false).UpdateBg.Mix(s.RGB(0, 0, 0), 0.08),
		look.PaletteFor(true).UpdateBg.Mix(s.RGB(0, 0, 0), 0.08))
)

// View is the window's content. It is made once; the model's changes show
// through changed.
func (m *Model) View() {
	c := ui.Current()
	m.ctx.Store(c)
	m.armToast() // one put up before now
	look.Apply(false)
	c.Root().Style(s.Background(look.Backdrop(pal.Background)))
	m.keys()
	if runtime.GOOS == "darwin" {
		ui.Shortcut(ui.Cmd, ui.KeyQ, m.Host.Quit)
		ui.Shortcut(ui.Cmd, ui.KeyComma, m.Host.ShowPrefs)
	}

	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Background), s.BorderWidth(1), s.BorderColor(pal.Divider),
			s.Radius(14), s.Overflow(s.Clip)).Children(func() {
			m.topBar()
			m.body()
			m.bottomBar()
		})
		m.toastView()
		m.dialogView()
	})
}

// keys is the keyboard of the window (MainWindow's KeyBindings): Enter and
// the arrows belong to the search box while it has the focus (see
// searchKey), and act on the list when it has it. A dialog holds them: it
// is modal.
func (m *Model) keys() {
	onItem := func(f func(model.Item)) func() {
		return m.do(func() {
			if cur, ok := m.current(); ok && m.dlg == nil {
				f(cur)
			}
		})
	}
	ui.Shortcut(0, ui.KeyEscape, m.do(m.Host.Hide))
	ui.Shortcut(0, ui.KeyDown, m.do(func() { m.choose(m.chosen + 1) }))
	ui.Shortcut(0, ui.KeyUp, m.do(func() { m.choose(m.chosen - 1) }))
	ui.Shortcut(0, ui.KeyEnter, onItem(func(it model.Item) { m.run(action{kind: "apply", item: it}) }))
	ui.Shortcut(0, ui.KeyDelete, onItem(func(it model.Item) {
		if m.q.Peek() == "" {
			m.run(action{kind: "delete", item: it})
		}
	}))
	ui.Shortcut(ui.Ctrl, ui.KeyP, onItem(func(it model.Item) { m.run(action{kind: "pin", item: it}) }))
	ui.Shortcut(ui.Ctrl, ui.KeyF, m.focusSearch)
}

// searchKey takes the keys that move through the list from the search box:
// the box would otherwise keep Enter and the arrows for itself.
func (m *Model) searchKey(k ui.TextKey) bool {
	m.refresh()
	cur, ok := m.current()
	switch {
	case k.Mods == ui.Ctrl && k.Key == ui.KeyBackspace:
		m.q.Set("")
	case k.Mods == ui.Ctrl && k.Key == ui.KeyP && m.dlg == nil:
		// The box would take it for "previous line".
		if ok {
			m.run(action{kind: "pin", item: cur})
		}
	case k.Mods == ui.Ctrl && k.Key == ui.KeyF:
		// Already here.
	case k.Mods == 0 && k.Key == ui.KeyDelete && m.q.Peek() == "" && m.dlg == nil:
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
	m.changed()
	return true
}

// ---- pieces

func hline() { ui.Box().Style(divider) }

// button is a Button of the window.
func button(label string) ui.Element {
	return look.Button(label, 4, 10, 12)
}

func (m *Model) topBar() {
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(10), s.Align(s.Center), s.Background(pal.Panel)).DragWindow().Children(func() {
		var about ui.Element
		about = ui.ButtonBase().Style(s.Padding(4, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(pal.Border),
			s.Background(pal.Control), s.Hover(s.Background(pal.Hover)), s.Pressed(s.Background(pal.Pressed)),
			s.Cursor(s.CursorPointer), s.Justify(s.Center)).Label("关于").Children(func() {
			ui.Text("关于").Style(s.FontSize(12), s.TextColor(pal.Muted))
		}).OnClick(func() { m.Host.ShowAbout(about.Bounds()) })
		ui.Row().Style(s.Grow(1), s.Height(30), s.Padding(0, 8), s.Align(s.Center), s.Background(pal.Control), s.BorderWidth(1),
			s.BorderColor(pal.Border), s.Radius(4)).Children(func() {
			ui.TextInputBase(m.q).Placeholder("搜索").OnTextKey(m.searchKey).OnChange(m.do(func() {})).
				Style(s.Grow(1), s.FontSize(14), s.TextColor(pal.Text), s.CaretColor(look.Caret)).
				Label("搜索").Ref(&m.input).AutoFocus()
		})
	})
	hline()
}

func (m *Model) body() {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Show(func() bool { m.watch(); return m.sec == sectionAll }, func() {
			ui.ButtonBase().Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(10), s.Align(s.Center), quiet, s.Radius(0),
				s.Cursor(s.CursorPointer)).Label("常用剪贴").Tooltip("打开常用剪贴").Children(func() {
				ui.Text("常用剪贴").Style(s.FontSize(13), s.TextColor(pal.Text), s.Grow(1))
				ui.Text("›").Style(s.FontSize(16), s.TextColor(pal.Muted2))
			}).OnClick(func() { m.enter(sectionFavorites) })
			hline()
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Background(pal.Panel)).Children(func() {
				button("返回").Label("返回").OnClick(func() { m.enter(sectionAll) })
				ui.Text("常用剪贴").Style(s.TextColor(pal.Text), s.FontSize(13))
			})
			hline()
		})

		// The choice is the model's own (m.chosen), drawn by the rows: the
		// list would move it with the item it remembers when the order
		// changes.
		m.list = ui.List(func() []rowItem {
			m.rowsRev.Get()
			return m.rowsNow()
		}, func(it rowItem) string { return it.ID }, m.row).
			RowLabel(func(it rowItem) string { return it.Text }).
			Style(s.Grow(1))
	})
}

// row is the row of an item. It is made once for as long as the item looks
// the same; where it is in the list (the colour of its text, whether it is
// chosen, whether it is the last) follows r.Index().
func (m *Model) row(it rowItem, r ui.ListRow) {
	hovered, pressed, dragging, over := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	text := func() s.Color {
		if r.Index()%2 == 0 {
			return pal.Muted // the first row, the third, ...
		}
		return pal.Text
	}
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		var btn ui.Element
		btn = ui.ButtonBase().Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(10), s.Align(s.Center), s.Radius(0),
			s.Background(func() s.Color {
				m.watch()
				switch {
				case m.flashID == it.ID:
					return pal.Hover
				case over.Get():
					return pal.Pressed
				case dragging.Get():
					return s.Transparent
				case r.Index() == m.chosen || pressed.Get():
					return pal.Pressed
				case hovered.Get():
					return pal.Hover
				}
				return s.Transparent
			}),
			s.Opacity(func() float64 {
				if dragging.Get() {
					return 0.55
				}
				return 1
			})).
			Label(it.Text).Drag(dragRow{ID: it.ID}).
			OnDragging(func(on bool) {
				dragging.Set(on)
				if on && m.hoverAt == it.ID {
					m.hoverAt = ""
					m.hoverTick()
				}
			}).
			OnHover(func(in bool) {
				hovered.Set(in)
				switch {
				case in && !dragging.Peek():
					m.hoverAt, m.hoverEl = it.ID, btn
				case m.hoverAt == it.ID:
					m.hoverAt = ""
				}
				m.hoverTick()
			}).
			OnPress(pressed.Set).
			OnDragOver(func(_ dragRow, in bool) { over.Set(in) }).
			OnDrop(func(d dragRow, _ ui.Point) {
				if d.ID != it.ID {
					m.do(func() { m.onItem(it.ID, func(cur model.Item) { m.run(action{kind: "move", item: cur, from: d.ID}) }) })()
				}
			}).
			OnClick(m.do(func() {
				m.chosen = r.Index()
				m.onItem(it.ID, func(cur model.Item) { m.run(action{kind: "apply", item: cur}) })
			})).
			ContextMenu(func(menu *ui.Menu) {
				// the row the menu is for is the one chosen
				m.chosen = r.Index()
				m.changed()
				act := func(kind string) func() {
					return m.do(func() { m.onItem(it.ID, func(cur model.Item) { m.run(action{kind: kind, item: cur}) }) })
				}
				menu.Item("加入收藏/取消收藏").OnClick(act("pin"))
				menu.Item("添加备注").OnClick(act("note"))
				menu.Separator()
				menu.Item("删除").OnClick(act("delete"))
			})
		btn.Children(func() {
			if it.Pinned {
				ui.Text("★").Style(s.FontSize(12), s.TextColor(pal.Star), s.Width(16))
			}
			if it.Image {
				m.imageCell(it, text)
			} else {
				ui.Text(it.Text).Style(s.FontSize(13), s.TextColor(text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			}
			if it.Tag != "" {
				ui.Row().Style(s.Width(44), s.Height(18), s.Radius(4), s.Background(pal.Control), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(it.Tag).Style(s.FontSize(9), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"))
				})
			}
		})
		hline()
		// Below the last row: a dragged row dropped here goes to the end (on
		// a row, it goes before that row).
		ui.Show(func() bool {
			m.rowsRev.Get()
			return r.Index() == len(m.shown)-1
		}, func() {
			endOver := ui.NewSignal(false)
			ui.Row().Style(s.Width(s.Fill), s.Height(16), s.Background(func() s.Color {
				if endOver.Get() {
					return pal.Pressed
				}
				return s.Transparent
			})).
				OnDragOver(func(d dragRow, in bool) { endOver.Set(in && d.ID != it.ID) }).
				OnDrop(func(d dragRow, _ ui.Point) {
					if d.ID != it.ID {
						m.do(func() { m.run(action{kind: "move", from: d.ID, toEnd: true}) })()
					}
				})
		})
	})
}

// onItem runs f with the item of the row id as it is now, if it is still
// on show.
func (m *Model) onItem(id string, f func(model.Item)) {
	if cur, ok := m.itemByID(id); ok {
		f(cur)
	}
}

// imageCell is the middle of the row of an image: a small picture and what
// is known of the file.
func (m *Model) imageCell(it rowItem, text func() s.Color) {
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.Width(36), s.Height(36), s.Radius(6), s.Background(pal.Control), s.Overflow(s.Clip)).Children(func() {
			ui.DynamicOn(func() *ui.Bitmap {
				m.bgRev.Get()
				return m.thumbs.get(it.Path, m.rowsMark, m.pictureCame)
			}, func(bm *ui.Bitmap) {
				if bm != nil {
					ui.Image(bm).Fit(ui.Cover).Style(s.Width(36), s.Height(36))
				}
			})
		})
		ui.Text(func() string {
			m.bgRev.Get()
			if info := m.infos.get(it.Path, m.pictureCame); info != "" {
				return info
			}
			return "IMG"
		}).Style(s.FontSize(13), s.TextColor(text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
	})
}

func (m *Model) bottomBar() {
	c := ui.Current()
	sv := func() app.SyncView { m.watch(); return m.Host.Sync() }
	hline()
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Background(pal.Panel)).DragWindow().Children(func() {
		ui.Text(func() string { m.watch(); return m.Host.Version() }).Style(s.FontSize(11), s.TextColor(pal.Muted2), s.SingleLine(true))

		ui.Show(func() bool { m.watch(); return m.Host.UpdateAvailable() != "" }, func() {
			applying := func() bool { m.watch(); return m.Host.UpdateApplying() }
			label := func() string {
				if applying() {
					return "更新中..."
				}
				return "更新"
			}
			hovered := ui.NewSignal(false)
			ui.ButtonBase().Style(s.Padding(3, 8), s.Radius(4), s.BorderWidth(1), s.BorderColor(pal.UpdateEdge),
				s.Background(func() s.Color {
					if hovered.Get() && !applying() {
						return updateHover
					}
					return pal.UpdateBg
				})).Disabled(applying).Label(label).
				Tooltip(func() string {
					if applying() {
						return "正在下载并应用更新，请稍候"
					}
					m.watch()
					return "发现新版本 " + m.Host.UpdateAvailable() + "，点击立即更新"
				}).
				Children(func() {
					ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
				}).
				OnHover(hovered.Set).
				OnClick(m.Host.ShowUpdate)
		})

		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return sv().Progress }, func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(6, 10), s.Gap(10), s.Align(s.Center), s.Background(pal.Control),
					s.BorderWidth(1), s.BorderColor(pal.Border), s.Radius(8), s.Overflow(s.Clip)).Children(func() {
					ui.Text(func() string { return sv().ProgressText() }).
						Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(120))
					ui.ProgressBar(func() float64 { return float64(sv().Percent) / 100 }).Style(s.Grow(1), s.Height(12), s.MinWidth(0))
				})
			})
		})

		ui.Image(func() ui.ImageSource {
			return cloudIcon(sv().Icon(), look.PaletteFor(c.Theme().Dark))
		}).Style(s.Width(18), s.Height(18)).Tooltip(func() string { return sv().Tip() }).Label("云同步")

		button("设置").Label("设置").OnClick(m.Host.ShowPrefs)
		button("清除").Label("清除").OnClick(m.do(func() { m.run(action{kind: "clear"}) }))
	})
}

func (m *Model) toastView() {
	ui.Show(func() bool { m.watch(); return m.toast != "" }, func() {
		ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(12), s.Justify(s.Center)).PassThrough(true).Children(func() {
			ui.Row().Style(s.Padding(8, 12), s.Radius(8), s.Background(pal.ToastBg)).Children(func() {
				ui.Text(func() string { m.watch(); return m.toast }).Style(s.FontSize(13), s.TextColor(pal.ToastText))
			})
		})
	})
}

// closeDialog takes the dialog away, and gives the search box the focus.
func (m *Model) closeDialog() {
	m.dlg = nil
	m.focusSearch()
}

// dialogView is the note box or the question, over the window.
func (m *Model) dialogView() {
	ui.DynamicOn(func() *dialog { m.watch(); return m.dlg }, func(d *dialog) {
		if d == nil {
			return
		}
		// Modal, over the window: the focus goes into the dialog and Tab goes
		// round inside it; the rows and buttons behind it (which apply an item
		// and hide the window, losing a note being written) take no keys.
		ui.Overlay(func() {
			ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Background(s.RGBA(0, 0, 0, 0.25)),
				s.Align(s.Center), s.Justify(s.Center)).Modal().
				OverlayShortcut(0, ui.KeyEscape, m.do(m.closeDialog)).
				Children(func() { m.dialogBox(d) })
		})
	})
}

// dialogBox is the box of the dialog d, in the style of the other windows:
// the radius of a card, a field and buttons as everywhere else.
func (m *Model) dialogBox(d *dialog) {
	ui.Column().Style(s.Width(328), s.Padding(16), s.Gap(0), s.Background(pal.Panel), s.BorderWidth(1), s.BorderColor(pal.Border),
		s.Radius(look.CardRadius)).Children(func() {
		ui.Text(d.title).Style(s.FontSize(look.FontTitle), s.FontWeight(600), s.TextColor(pal.Text))
		switch d.kind {
		case "note":
			ui.Text(d.hint).Style(s.FontSize(look.FontCaption), s.TextColor(pal.Muted), s.Margin(6, 0, 0))
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 10), s.Background(pal.Control), s.BorderWidth(1), s.BorderColor(pal.Border),
				s.Radius(6), s.Margin(10, 0, 0)).Children(func() {
				ui.TextAreaBase(d.text).Style(s.Width(s.Fill), s.MinHeight(80), s.FontSize(look.FontBody), s.TextColor(pal.Text),
					s.CaretColor(look.Caret)).Label("备注").AutoFocus()
			})
		default:
			ui.Text(d.hint).Style(s.FontSize(look.FontBody), s.TextColor(pal.Muted), s.Width(s.Fill), s.Margin(8, 0, 0))
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Margin(14, 0, 0)).Children(func() {
			look.Button("取消", 5, 11, look.FontBody).Label("取消").OnClick(m.do(m.closeDialog))
			ok := look.PrimaryButton[string]
			if d.danger {
				ok = look.DangerButton[string]
			}
			ok(d.ok).OnClick(m.do(func() {
				m.closeDialog()
				m.finish(d)
			}))
		})
	})
}

// finish carries out what the box was asked for.
func (m *Model) finish(d *dialog) {
	switch d.kind {
	case "note":
		m.History.UpdateNote(d.item.ID, d.text.Peek())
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

func hex(c s.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// cloudIcon is the cloud of the bar in one of its four states: an outline
// alone when idle, with two arrows (orange) while it works, with a tick
// (green) when the last sync went well, with a cross (red) when it did not.
func cloudIcon(kind string, p look.Palette) *ui.SVG {
	key := kind + hex(p.Muted2)
	cloudMu.Lock()
	defer cloudMu.Unlock()
	if s, ok := cloudCache[key]; ok {
		return s
	}
	path := func(color s.Color, w float64, d string) string {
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
	svg := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">` + body + `</svg>`))
	cloudCache[key] = svg
	return svg
}
