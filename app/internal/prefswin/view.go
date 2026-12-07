package prefswin

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/look"
	"klip/internal/prefs"
)

// Size of the window, which cannot be resized (PreferencesWindow.axaml).
const Width, Height = 520, 620

const (
	labelWidth = 108
	toastFor   = 1100 * time.Millisecond
)

// pal is the palette of the windows, each colour following the appearance.
var pal = look.Colors

var (
	cardLook = s.Of(s.Width(s.Fill), s.Padding(14), s.Gap(8), s.Background(pal.Panel), s.BorderWidth(1),
		s.BorderColor(pal.Border), s.Radius(look.CardRadius))
	noteLook  = s.Of(s.Width(s.Fill), s.Background(pal.Control), s.BorderWidth(1), s.BorderColor(pal.Border), s.Radius(10))
	textLook  = s.Of(s.TextColor(pal.Text))
	mutedLook = s.Of(s.TextColor(pal.Muted))
	divider   = s.Of(s.Width(s.Fill), s.Height(1), s.Background(pal.Divider))
)

// View is the window's content. It is made once; the model's changes show
// through changed.
func (m *Model) View() {
	c := ui.Current()
	m.ctx = c
	look.Apply(false)
	c.Root().Style(s.Background(pal.Background))
	l := m.signals()
	ui.Shortcut(0, ui.KeyEscape, m.do(func() {
		if m.recording {
			m.stopRecording() // Escape gives up the recording, and only that
		} else if m.forgot || m.change {
			m.closeDialogs()
		} else {
			m.RequestClose()
		}
	}))
	// The recorder is on the general page: away from it, nothing would end
	// the wait, and the shortcut would stay let go.
	ui.Watch(l.tab.Get, func(tab, _ int) {
		if tab != 0 && m.recording {
			m.stopRecording()
			m.changed()
		}
	})

	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(12), s.Background(pal.Background)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text("偏好设置").Style(s.FontSize(18), s.FontWeight(600), s.TextColor(pal.Text), s.Grow(1))
				ui.Show(m.dirty, func() {
					statusChip("未保存", pal.Blue)
				})
			})
			ui.Tabs(l.tab, "通用", "内容", "货架", "云同步").Style(textLook)
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(14), s.Padding(12, 0, 8)).Children(func() {
					ui.DynamicOn(l.tab.Get, func(tab int) {
						switch tab {
						case 0:
							m.general()
						case 1:
							m.content()
						case 2:
							m.shelf()
						default:
							m.cloud()
						}
					})
				})
			})
			ui.Box().Style(divider, s.Margin(10, 0, 0))
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Margin(10, 0, 0)).Children(func() {
				ui.Show(m.dirty, func() {
					primaryAction("保存").OnClick(m.do(func() { m.Save() }))
				})
				look.Button("关闭", 5, 11, 14).Label("关闭").OnClick(m.do(m.RequestClose))
			})
		})
		m.passwordDialog()
		m.unsavedDialog()
		ui.Show(func() bool { return l.toast.Get() != "" }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(12), s.Justify(s.Center)).PassThrough(true).Children(func() {
				ui.Row().Style(s.Padding(8, 12), s.Radius(8), s.Background(pal.ToastBg)).Children(func() {
					ui.Text(l.toast).Style(s.FontSize(look.FontBody), s.TextColor(pal.ToastText))
				})
			})
		})
	})
}

// dirty says that there are edits to save.
func (m *Model) dirty() bool {
	m.watch()
	return m.Dirty()
}

// is follows a condition on the model, for Show.
func (m *Model) is(cond func() bool) func() bool {
	return func() bool {
		m.watch()
		return cond()
	}
}

// check edits the draft only; persistence is exclusively handled by Save.
func (m *Model) check(label string, on *bool) {
	sig := m.flag(on)
	ui.Checkbox(sig, label).Style(textLook).OnChange(m.do(func() { *on = sig.Peek() }))
}

// row is a label and a control side by side (StackPanel, Horizontal).
func row(label string, muted bool, body func()) {
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		col := pal.Text
		if muted {
			col = pal.Muted
		}
		ui.Text(label).Style(s.Width(labelWidth), s.TextColor(col))
		body()
	})
}

func heading(text string) {
	ui.Text(text).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(pal.Text))
}

// field is a TextBox: a bordered box with the text inside, over the colour
// of the control or of the window, editing the field at value.
func (m *Model) field(value *string, label, hint string, width float32, over s.Color, password bool) *ui.TextInputElement {
	var in *ui.TextInputElement
	size := s.Width(s.Fill)
	if width > 0 {
		size = s.Width(width)
	}
	ui.Row().Style(s.Height(32), s.Padding(0, 10), s.Align(s.Center), s.Background(over), s.BorderWidth(1),
		s.BorderColor(pal.Border), s.Radius(6), size).Children(func() {
		sig := m.text(value)
		in = ui.TextInputBase(sig).Placeholder(hint).OnChange(m.do(func() { *value = sig.Peek() }))
		in.Password(password)
		in.Style(s.Grow(1), s.FontSize(look.FontBody), s.TextColor(pal.Text), s.CaretColor(look.Caret)).Label(label)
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

func (m *Model) general() {
	m.card(func() {
		heading("常规")
		m.check("开机启动", &m.v.StartWithWindows)
		row("主题", false, func() {
			theme := m.signals().theme
			ui.Select(theme, optionNames(prefs.Themes)).Label("主题选择").Style(s.Width(180)).
				OnChange(m.do(func() { m.selectTheme(byDisplay(prefs.Themes, theme.Peek())) }))
		})
		m.shortcutRow()
		row("检查更新", false, func() {
			look.Button("检查", 5, 11, 14).Label("检查更新").OnClick(m.do(func() {
				if check := m.Host.CheckUpdates(); check != nil {
					check()
				}
			}))
		})
	})
}

func (m *Model) content() {
	m.card(func() {
		heading("历史")
		m.check("合并重复内容", &m.v.MergeDuplicates)
		m.check("收藏项不计入上限", &m.v.ExcludePinnedFromLimits)
		row("最大条目", false, func() {
			m.field(&m.v.MaxItems, "最大条目数", "", 100, pal.Control, false)
		})
		row("最大容量（MB）", false, func() {
			m.field(&m.v.MaxMegabytes, "最大容量 MB", "", 100, pal.Control, false)
		})
	})
	m.card(func() {
		row("存储位置", false, func() {
			look.Button("打开", 5, 11, 14).Label("打开存储位置").OnClick(m.do(m.Host.OpenStorage))
			look.Button("更改并迁移", 5, 11, look.FontBody).OnClick(m.do(func() {
				if m.Dirty() {
					m.toast("请先保存或放弃设置修改，再迁移存储")
				} else {
					m.Host.ChangeStorage()
				}
			}))
		})
		ui.Text(func() string { m.watch(); return m.Host.StorageLocation() }).
			Style(s.FontSize(look.FontCaption), s.TextColor(pal.Muted), s.Width(s.Fill))
	})
	m.card(func() {
		heading("捕获")
		m.check("捕获文本", &m.v.CaptureText)
		m.check("捕获图片", &m.v.CaptureImages)
		ui.Show(m.flag(&m.v.CaptureImages), func() {
			m.check("图片以 WebP 存储（无损）", &m.v.StoreImagesAsWebP)
		})
		m.check("捕获文件", &m.v.CaptureFiles)
		ui.Show(m.flag(&m.v.CaptureFiles), func() {
			row("文件后缀", false, func() {
				m.field(&m.v.CaptureFileExtensions, "文件后缀列表", ".pdf,.docx,.txt（留空=全部）", 240, pal.Control, false)
			})
			row("单文件上限（MB）", false, func() {
				m.field(&m.v.CaptureFileMaxMegabytes, "单文件上限 MB", "20", 100, pal.Control, false)
			})
		})
	})
}

func (m *Model) shelf() {
	m.card(func() {
		m.check("启用货架", &m.v.ShelfEnabled)
		ui.Show(m.flag(&m.v.ShelfEnabled), func() {
			row("触发键", false, func() {
				mod := m.signals().shelfModifier
				ui.Select(mod, optionNames(prefs.ShelfModifiers)).Label("触发键选择").Style(s.Width(220)).
					OnChange(m.do(func() { m.v.ShelfModifier = byDisplay(prefs.ShelfModifiers, mod.Peek()) }))
			})
			ui.Row().Style(noteLook, s.Padding(10)).Children(func() {
				ui.Text("按住触发键，在任意位置按住鼠标左键并快速左右摇晃，即可唤出货架窗口。").
					Style(s.FontSize(12), s.TextColor(pal.Muted), s.Width(s.Fill))
			})
		})
	})
}

func (m *Model) card(body func()) {
	ui.Column().Style(cardLook).Children(body)
}

// signedInNow is whether the account page shows an account, followed.
func (m *Model) signedInNow() bool {
	m.watch()
	return m.signedIn
}

func (m *Model) cloud() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
		// Made anew only as the user signs in or out: a refresh of the plan
		// leaves the page, and what is typed in it, alone.
		ui.DynamicOn(m.signedInNow, func(signedIn bool) {
			m.account(signedIn)
			if !signedIn {
				ui.Row().Style(noteLook, s.Padding(12)).Children(func() {
					ui.Text("登录后可管理云同步服务。").Style(s.TextColor(pal.Muted), s.Width(s.Fill))
				})
				return
			}
			ui.Show(m.is(func() bool { return m.sub.Subscribed }), func() {
				m.card(func() {
					heading("同步")
					row("手动操作", true, func() {
						primaryAction("立即同步").Label("立即同步").OnClick(m.do(m.Host.SyncNow))
						// How it went: the toast is in the main window, which is
						// hidden while this one is open.
						if m.SyncStatus != nil {
							ui.Text(func() string { m.watch(); return m.SyncStatus() }).Style(s.TextColor(pal.Muted), s.FontSize(12))
						}
					})
				})
			})
			m.subscription()
		})
	})
}

func (m *Model) account(signedIn bool) {
	m.card(func() {
		heading("账户")
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
			ui.Text("登录状态").Style(s.Width(labelWidth), s.TextColor(pal.Muted))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
				ui.Text(func() string { m.watch(); return m.statusText }).Style(textLook)
				busy := m.is(func() bool { return m.authBusy })
				if !signedIn {
					m.card(func() {
						m.field(&m.email, "邮箱地址", "请输入邮箱", 0, pal.Background, false)
						m.field(&m.password, "密码输入", "请输入密码", 0, pal.Background, true).
							OnSubmit(m.do(func() { m.signIn(false) }))
						ui.Row().Style(s.Gap(8)).Children(func() {
							primaryAction("登录").Disabled(busy).Label("登录").OnClick(m.do(func() { m.signIn(false) }))
							look.Button("注册", 6, 12, look.FontBody).Disabled(busy).Label("注册").OnClick(m.do(func() { m.signIn(true) }))
							look.Button("忘记密码", 6, 12, look.FontBody).Label("忘记密码").OnClick(m.do(m.openForgot))
						})
					})
					return
				}
				ui.Row().Style(s.Gap(8)).Children(func() {
					look.Button("退出登录", 6, 12, look.FontBody).Label("退出登录").OnClick(m.do(m.signOut))
					look.Button("修改密码", 6, 12, look.FontBody).Label("修改密码").OnClick(m.do(m.openChange))
				})
			})
		})
	})
}

func (m *Model) subscription() {
	m.card(func() {
		heading("订阅")
		row("订阅状态", true, func() {
			statusChip(func() string { m.watch(); return m.sub.Status }, func() s.Color {
				if m.watch(); m.sub.Subscribed {
					return pal.Blue
				}
				return pal.Muted
			})
			look.Button("刷新", 4, 8, look.FontBody).Label("刷新").OnClick(m.do(m.loadSubscription))
		})
		ui.Show(m.is(func() bool { return m.sub.Subscribed }), func() {
			detail := func(label string, value func() string) {
				row(label, true, func() {
					ui.Text(func() string { m.watch(); return value() }).Style(textLook)
				})
			}
			detail("套餐", func() string { return m.sub.Tier })
			detail("存储占用", func() string { return m.sub.Storage })
			detail("保留天数", func() string { return m.sub.Retention })
			row("超限状态", true, func() {
				ui.Text(func() string { m.watch(); return m.sub.Limit }).Style(s.TextColor(func() s.Color {
					if m.watch(); m.sub.OverLimit {
						return pal.Red
					}
					return pal.Text
				}))
			})
		})
		row("兑换卡密", true, func() {
			redeem := m.do(m.redeemCard)
			m.field(&m.redeem, "卡密输入", "输入卡密", 160, pal.Control, false).OnSubmit(redeem)
			primaryAction("兑换").Disabled(m.is(func() bool { return m.redeemBusy })).Label("兑换").OnClick(redeem)
		})
	})
}

func (m *Model) passwordDialog() {
	label := func(text string) {
		ui.Text(text).Style(s.FontSize(12), s.TextColor(pal.Muted))
	}
	ui.Show(m.is(func() bool { return m.forgot || m.change }), func() {
		// A dialog in its own right: built over the window and Modal, so that
		// the focus goes into it, Tab goes round inside it, and what is behind
		// it (the sign-in form, whose Enter signs in) takes no keys while it
		// shows.
		ui.Overlay(func() {
			ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Background(s.RGBA(0, 0, 0, 0.6)),
				s.Align(s.Center), s.Justify(s.Center)).Modal().
				OverlayShortcut(0, ui.KeyEscape, m.do(m.closeDialogs)).
				Children(func() {
					m.passwordForm(label)
				})
		})
	})
}

// passwordForm is the box of the password dialog.
func (m *Model) passwordForm(label func(string)) {
	ui.Column().Style(s.Width(392), s.Padding(18), s.Gap(12), s.Background(pal.Panel), s.BorderWidth(1), s.BorderColor(pal.Border), s.Radius(16)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(func() string {
				if m.watch(); m.change {
					return "修改密码"
				}
				return "找回密码"
			}).Style(s.FontSize(look.FontTitle), s.FontWeight(600), s.TextColor(pal.Text))
			ui.Text("验证码会发送到你的邮箱，修改成功后需要重新登录。").Style(mutedLook)
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Show(m.is(func() bool { return m.forgot }), func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					label("邮箱")
					m.field(&m.email, "找回邮箱", "请输入邮箱", 0, pal.Background, false)
				})
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					label("当前账号")
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Background(pal.Background), s.BorderWidth(1), s.BorderColor(pal.Border), s.Radius(8)).Children(func() {
						ui.Text(func() string { m.watch(); return m.statusText }).Style(textLook)
					})
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				label("验证码")
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Grow(1)).Children(func() {
						m.field(&m.code, "验证码输入", "6 位邮箱验证码", 0, pal.Background, false)
					})
					text := func() string {
						if m.watch(); m.cooldown > 0 {
							return fmt.Sprintf("%ds 后重发", m.cooldown)
						}
						return "发送验证码"
					}
					look.Button(text, 6, 12, 14).Disabled(m.is(func() bool { return m.codeBusy || m.cooldown > 0 })).Label(text).
						OnClick(m.do(m.sendCode))
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				label("新密码")
				m.field(&m.pw1, "新密码输入", "至少 8 位", 0, pal.Background, true)
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				label("确认新密码")
				m.field(&m.pw2, "确认新密码输入", "再次输入新密码", 0, pal.Background, true)
			})
		})
		ui.Box().Style(divider, s.Margin(6, 0, 0))
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
			look.Button("取消", 6, 12, 14).Label("取消").OnClick(m.do(m.closeDialogs))
			ui.PrimaryButton(func() string {
				if m.watch(); m.forgot {
					return "重置密码"
				}
				return "确认修改"
			}).Disabled(m.is(func() bool { return m.codeBusy })).OnClick(m.do(m.submitPassword))
		})
	})
}
