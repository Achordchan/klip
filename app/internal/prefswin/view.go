package prefswin

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/panel"
	"klip/internal/prefs"
)

// Size of the window, which cannot be resized (PreferencesWindow.axaml).
const Width, Height = 520, 620

const (
	labelWidth = 108
	toastFor   = 1100 * time.Millisecond
)

// View is the window's content.
func (m *Model) View() {
	c := ui.Current()
	panel.ApplyTypography()
	p := panel.PaletteFor(c.Theme().Dark)
	// TODO(mygo 1.0): .Background(p.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	c.Root().Style(style.Background(p.Background))
	m.followLogin()
	m.followSettings()
	for _, msg := range m.takeToasts() {
		m.toastMsg, m.toastUntil = msg, c.Now().Add(toastFor)
	}
	if m.toastMsg != "" {
		if left := m.toastUntil.Sub(c.Now()); left > 0 {
			// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
			c.After(left)
		} else {
			m.toastMsg = ""
		}
	}
	// TODO(mygo 1.0): c.OnShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown; for the keys while the focus is inside an element, el.OnShortcut(mods, key, fn)
	c.OnShortcut(0, ui.KeyEscape, func() {
		if m.recording {
			m.stopRecording() // Escape gives up the recording, and only that
		} else if m.forgot || m.change {
			m.closeDialogs()
		} else {
			m.RequestClose()
		}
	})

	ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// TODO(mygo 1.0): .Background(p.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Gap(12), style.Background(p.Background)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("偏好设置").Style(style.FontSize(18), style.FontWeight(600), style.TextColor(p.Text), style.Grow(1))
				status := ""
				if m.Dirty() {
					status = "未保存"
				}
				if status != "" {
					statusChip(p, status, p.Blue)
				}
			})
			// TODO(mygo 1.0): ui.Tabs takes a signal in 1.0, not a pointer: keep m.tab in a *ui.Signal and pass it
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Tabs(&m.tab, "通用", "内容", "货架", "云同步").Style(style.TextColor(p.Text))
			if m.recording && m.tab != 0 {
				// The recorder is on the general page: away from it, nothing
				// would end the wait, and the shortcut would stay let go.
				m.stopRecording()
			}
			ui.ScrollView().Style(style.Grow(1)).Children(func() {
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				ui.Column().Style(style.Width(style.Fill), style.Gap(14)).Padding(12, 0, 8).Children(func() {
					switch m.tab {
					case 0:
						m.general(p)
					case 1:
						m.content(p)
					case 2:
						m.shelf(p)
					default:
						m.cloud(p)
					}
				})
			})
			// TODO(mygo 1.0): .Background(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
			ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(p.Divider)).Margin(10, 0, 0)
			// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Margin(10, 0, 0).Children(func() {
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if m.Dirty() && primaryAction(p, "保存").Clicked() {
					m.Save()
				}
				if panel.Button(p, "关闭", 5, 11, 14).Label("关闭").Clicked() {
					m.RequestClose()
				}
			})
		})
		m.passwordDialog(p)
		m.unsavedDialog(p)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.toastMsg != "" {
			ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(12), style.Justify(style.Center)).PassThrough(true).Children(func() {
				// TODO(mygo 1.0): .Background(p.ToastBg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(style.Padding(8, 12), style.Radius(8), style.Background(p.ToastBg)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.ToastText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.toastMsg).Style(style.FontSize(panel.FontBody), style.TextColor(p.ToastText))
				})
			})
		}
	})
}

// check edits the draft only; persistence is exclusively handled by Save.
func (m *Model) check(p Palette, label string, on *bool) {
	// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Checkbox(on, label).Style(style.TextColor(p.Text))
}

// Palette is the colours of the windows.
type Palette = panel.Palette

// row is a label and a control side by side (StackPanel, Horizontal).
func row(p Palette, label string, muted bool, body func()) {
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		col := p.Text
		if muted {
			col = p.Muted
		}
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.Width(labelWidth), style.TextColor(col))
		body()
	})
}

func heading(p Palette, s string, weight int) {
	// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(s).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(p.Text))
}

// field is a TextBox: a bordered box with the text inside, over the colour
// of the control or of the window.
func field(p Palette, value *string, label, hint string, width float32, over style.Color, password bool) ui.Element {
	var in ui.Element
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	box := ui.Row().Style(style.Height(32), style.Padding(0, 10), style.Align(style.Center), style.Background(over), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(6))
	if width > 0 {
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		box.Width(width)
	} else {
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.FillWidth(…) in the element's Style, given a signal or a function of the state
		box.FillWidth()
	}
	box.Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		in = ui.TextInputBase(value).Placeholder(hint).Style(style.Grow(1), style.FontSize(panel.FontBody), style.TextColor(p.Text)).Label(label)
		if password {
			in.Password()
		}
	})
	return in
}

func optionNames(list []prefs.Option) []string {
	out := make([]string, len(list))
	for i, o := range list {
		out[i] = o.Display
	}
	return out
}

func byDisplay(list []prefs.Option, display string) prefs.Option {
	for _, o := range list {
		if o.Display == display {
			return o
		}
	}
	return list[0]
}

func (m *Model) general(p Palette) {
	m.card(p, func() {
		heading(p, "常规", 600)
		m.check(p, "开机启动", &m.v.StartWithWindows)
		row(p, "主题", false, func() {
			sel := m.v.Theme.Display
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&sel, optionNames(prefs.Themes)).Label("主题选择").Style(style.Width(180)).Changed() {
				m.selectTheme(byDisplay(prefs.Themes, sel))
			}
		})
		m.shortcutRow(p)
		row(p, "检查更新", false, func() {
			if panel.Button(p, "检查", 5, 11, 14).Label("检查更新").Clicked() {
				if check := m.Host.CheckUpdates(); check != nil {
					check()
				}
			}
		})
	})
}

func (m *Model) content(p Palette) {
	m.card(p, func() {
		heading(p, "历史", 700)
		m.check(p, "合并重复内容", &m.v.MergeDuplicates)
		m.check(p, "收藏项不计入上限", &m.v.ExcludePinnedFromLimits)
		row(p, "最大条目", false, func() {
			field(p, &m.v.MaxItems, "最大条目数", "", 100, p.Control, false)
		})
		row(p, "最大容量（MB）", false, func() {
			field(p, &m.v.MaxMegabytes, "最大容量 MB", "", 100, p.Control, false)
		})
	})
	m.card(p, func() {
		row(p, "存储位置", false, func() {
			if panel.Button(p, "打开", 5, 11, 14).Label("打开存储位置").Clicked() {
				m.Host.OpenStorage()
			}
			if panel.Button(p, "更改并迁移", 5, 11, panel.FontBody).Clicked() {
				if m.Dirty() {
					m.toast("请先保存或放弃设置修改，再迁移存储")
				} else {
					m.Host.ChangeStorage()
				}
			}
		})
		// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.Host.StorageLocation()).Style(style.FontSize(panel.FontCaption), style.TextColor(p.Muted), style.Width(style.Fill))
	})
	m.card(p, func() {
		heading(p, "捕获", 700)
		m.check(p, "捕获文本", &m.v.CaptureText)
		m.check(p, "捕获图片", &m.v.CaptureImages)
		if m.v.CaptureImages {
			m.check(p, "图片以 WebP 存储（无损）", &m.v.StoreImagesAsWebP)
		}
		m.check(p, "捕获文件", &m.v.CaptureFiles)
		if m.v.CaptureFiles {
			row(p, "文件后缀", false, func() {
				field(p, &m.v.CaptureFileExtensions, "文件后缀列表", ".pdf,.docx,.txt（留空=全部）", 240, p.Control, false)
			})
			row(p, "单文件上限（MB）", false, func() {
				field(p, &m.v.CaptureFileMaxMegabytes, "单文件上限 MB", "20", 100, p.Control, false)
			})
		}
	})
}

func (m *Model) shelf(p Palette) {
	m.card(p, func() {
		m.check(p, "启用货架", &m.v.ShelfEnabled)
		if !m.v.ShelfEnabled {
			return
		}
		row(p, "触发键", false, func() {
			sel := m.v.ShelfModifier.Display
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&sel, optionNames(prefs.ShelfModifiers)).Label("触发键选择").Style(style.Width(220)).Changed() {
				m.v.ShelfModifier = byDisplay(prefs.ShelfModifiers, sel)
			}
		})
		// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Width(style.Fill), style.Padding(10), style.Background(p.Control), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(10)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("按住触发键，在任意位置按住鼠标左键并快速左右摇晃，即可唤出货架窗口。").
				Style(style.FontSize(12), style.TextColor(p.Muted), style.Width(style.Fill))
		})
	})
}

func (m *Model) card(p Palette, body func()) {
	// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Padding(14), style.Gap(8), style.Background(p.Panel), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(panel.CardRadius)).Children(body)
}

func (m *Model) cloud(p Palette) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
		m.card(p, func() {
			heading(p, "账户", 600)
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("登录状态").Style(style.Width(labelWidth), style.TextColor(p.Muted))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.statusText).Style(style.TextColor(p.Text))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !m.signedIn {
						m.card(p, func() {
							field(p, &m.email, "邮箱地址", "请输入邮箱", 0, p.Background, false)
							in := field(p, &m.password, "密码输入", "请输入密码", 0, p.Background, true)
							in.OnSubmit(func() {
								m.signIn(false)
							})
							ui.Row().Style(style.Gap(8)).Children(func() {
								primaryAction(p, "登录").Disabled(m.authBusy).Label("登录").OnClick(func() {
									m.signIn(false)
								})
								if panel.Button(p, "注册", 6, 12, panel.FontBody).Disabled(m.authBusy).Label("注册").Clicked() {
									m.signIn(true)
								}
								if panel.Button(p, "忘记密码", 6, 12, panel.FontBody).Label("忘记密码").Clicked() {
									m.openForgot()
								}
							})
						})
					} else {
						ui.Row().Style(style.Gap(8)).Children(func() {
							if panel.Button(p, "退出登录", 6, 12, panel.FontBody).Label("退出登录").Clicked() {
								m.signOut()
							}
							if panel.Button(p, "修改密码", 6, 12, panel.FontBody).Label("修改密码").Clicked() {
								m.openChange()
							}
						})
					}
				})
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !m.signedIn {
			// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Width(style.Fill), style.Padding(12), style.Background(p.Control), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(10)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("登录后可管理云同步服务。").Style(style.TextColor(p.Muted), style.Width(style.Fill))
			})
			return
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.sub.Subscribed {
			m.card(p, func() {
				heading(p, "同步", 600)
				row(p, "手动操作", true, func() {
					primaryAction(p, "立即同步").Label("立即同步").OnClick(func() {
						m.Host.SyncNow()
					})
					// How it went: the toast is in the main window, which is hidden
					// while this one is open.
					if m.SyncStatus != nil {
						// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.SyncStatus()).Style(style.TextColor(p.Muted), style.FontSize(12))
					}
				})
			})
		}

		m.card(p, func() {
			heading(p, "订阅", 600)
			row(p, "订阅状态", true, func() {
				color := p.Muted
				if m.sub.Subscribed {
					color = p.Blue
				}
				statusChip(p, m.sub.Status, color)
				if panel.Button(p, "刷新", 4, 8, panel.FontBody).Label("刷新").Clicked() {
					m.loadSubscription()
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.sub.Subscribed {
				row(p, "套餐", true, func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.sub.Tier).Style(style.TextColor(p.Text))
				})
				row(p, "存储占用", true, func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.sub.Storage).Style(style.TextColor(p.Text))
				})
				row(p, "保留天数", true, func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.sub.Retention).Style(style.TextColor(p.Text))
				})
				row(p, "超限状态", true, func() {
					col := p.Text
					if m.sub.OverLimit {
						col = p.Red
					}
					// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.sub.Limit).Style(style.TextColor(col))
				})
			}
			row(p, "兑换卡密", true, func() {
				in := field(p, &m.redeem, "卡密输入", "输入卡密", 160, p.Control, false)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				if primaryAction(p, "兑换").Disabled(m.redeemBusy).Label("兑换").Clicked() || in.Submitted() {
					m.redeemCard()
				}
			})
		})
	})
}

func (m *Model) passwordDialog(p Palette) {
	if !m.forgot && !m.change {
		return
	}
	label := func(s string) {
		// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(s).Style(style.FontSize(12), style.TextColor(p.Muted))
	}
	// A dialog in its own right: built over the window and Modal, so that the
	// focus goes into it, Tab goes round inside it, and what is behind it (the
	// sign-in form, whose Enter signs in) takes no keys while it shows.
	ui.Overlay(func() {
		back := ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0), style.Background(style.RGBA(0, 0, 0, 0.6)), style.Align(style.Center), style.Justify(style.Center)).Modal()
		back.OverlayShortcut(0, ui.KeyEscape, func() {
			m.closeDialogs()
		})
		back.Children(func() {
			m.passwordForm(p, label)
		})
	})
}

// passwordForm is the box of the password dialog.
func (m *Model) passwordForm(p Palette, label func(string)) {
	// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(392), style.Padding(18), style.Gap(12), style.Background(p.Panel), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(16)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			title := "找回密码"
			if m.change {
				title = "修改密码"
			}
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(style.FontSize(panel.FontTitle), style.FontWeight(600), style.TextColor(p.Text))
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("验证码会发送到你的邮箱，修改成功后需要重新登录。").Style(style.TextColor(p.Muted))
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.forgot {
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					label("邮箱")
					field(p, &m.email, "找回邮箱", "请输入邮箱", 0, p.Background, false)
				})
			} else {
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					label("当前账号")
					// TODO(mygo 1.0): .Background(p.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Background(p.Background), style.BorderWidth(1), style.BorderColor(p.Border), style.Radius(8)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.statusText).Style(style.TextColor(p.Text))
					})
				})
			}
			ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
				label("验证码")
				ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Row().Style(style.Grow(1)).Children(func() {
						field(p, &m.code, "验证码输入", "6 位邮箱验证码", 0, p.Background, false)
					})
					text := "发送验证码"
					if m.cooldown > 0 {
						text = fmt.Sprintf("%ds 后重发", m.cooldown)
					}
					if panel.Button(p, text, 6, 12, 14).Disabled(m.codeBusy || m.cooldown > 0).Label(text).Clicked() {
						m.sendCode()
					}
				})
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
				label("新密码")
				field(p, &m.pw1, "新密码输入", "至少 8 位", 0, p.Background, true)
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
				label("确认新密码")
				field(p, &m.pw2, "确认新密码输入", "再次输入新密码", 0, p.Background, true)
			})
		})
		// TODO(mygo 1.0): .Background(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(p.Divider)).Margin(6, 0, 0)
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
			if panel.Button(p, "取消", 6, 12, 14).Label("取消").Clicked() {
				m.closeDialogs()
			}
			ok := "确认修改"
			if m.forgot {
				ok = "重置密码"
			}
			ui.PrimaryButton(ok).Disabled(m.codeBusy).OnClick(func() {
				m.submitPassword()
			})
		})
	})
}
