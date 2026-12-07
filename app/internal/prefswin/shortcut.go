package prefswin

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/hotkey"
	"klip/internal/look"
)

// goos is runtime.GOOS unless a test sets it.
var goos = runtime.GOOS

// shortcutText is what the recorder shows: the combination being edited,
// or else the one that works now (which may be the second default, when
// the first is taken).
func (m *Model) shortcutText() string {
	if m.v.GlobalShortcut != m.observed.GlobalShortcut {
		acc := m.v.GlobalShortcut
		if acc == "" {
			acc = hotkey.Defaults(goos)[0]
		}
		return hotkey.Display(acc, goos)
	}
	if cur := m.Host.CurrentShortcut(); cur != "" {
		return hotkey.Display(cur, goos)
	}
	return "未生效"
}

// startRecording waits for a combination. The shortcut in use is let go
// meanwhile, so that pressing it again is recorded rather than opening the
// panel.
func (m *Model) startRecording() {
	if m.recording {
		return
	}
	m.recording = true
	_ = m.Host.SuspendShortcut(true)
}

// stopRecording ends the wait, and puts the shortcut in use back.
func (m *Model) stopRecording() {
	if !m.recording {
		return
	}
	m.recording = false
	if err := m.Host.SuspendShortcut(false); err != nil {
		m.toast(err.Error())
	}
}

// recordKey takes a key pressed while recording. Modifiers alone are waited
// past; Escape gives up; a combination that is refused is said and the
// recorder goes on waiting.
func (m *Model) recordKey(ev ui.KeyEvent) bool {
	if !m.recording || ev.Repeat {
		return false
	}
	key := ev.Key
	if goos == "darwin" && ev.Physical != ui.KeyUnknown {
		// The keys of a Mac shortcut are places on the keyboard.
		key = ev.Physical
	}
	if key == ui.KeyUnknown {
		return true // a modifier on its own: the key comes next
	}
	if key == ui.KeyEscape && ev.Mods == 0 {
		m.stopRecording()
		return true
	}
	acc, err := hotkey.FromKey(ev.Mods, key, goos)
	if err != nil {
		m.toast(err.Error())
		return true
	}
	if hotkey.Same(acc, hotkey.Defaults(goos)[0], goos) {
		acc = "" // the default is kept as the default
	}
	m.v.GlobalShortcut = acc
	m.stopRecording()
	// The combination saved already, but another works now (it was taken at
	// the start): there is nothing to save, so it is tried again at once.
	if acc == m.observed.GlobalShortcut {
		want := acc
		if want == "" {
			want = hotkey.Defaults(goos)[0]
		}
		if !hotkey.Same(want, m.Host.CurrentShortcut(), goos) {
			if err := m.Host.ActivateShortcut(acc); err != nil {
				m.toast(err.Error())
			} else {
				m.toast("快捷键已启用")
			}
		}
	}
	return true
}

// shortcutRow is the line of the general page: the recorder and, for a
// shortcut of the user's own, the way back to the default.
func (m *Model) shortcutRow() {
	row("唤出快捷键", false, func() {
		recording := m.is(func() bool { return m.recording })
		// Made once: the recorder keeps the focus it is given, its text and
		// colours following the model.
		var box ui.Element
		box = ui.Row().Style(s.Width(180), s.Height(32), s.Padding(0, 10), s.Align(s.Center), s.Background(pal.Control), s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if recording() {
					return pal.Blue
				}
				return pal.Border
			}), s.Radius(6), s.Cursor(s.CursorPointer)).Focusable().FocusRing(false).Label("唤出快捷键").
			OnKey(func(ev ui.KeyEvent) bool {
				if !m.recording {
					return false
				}
				took := m.recordKey(ev)
				m.changed()
				return took
			}).
			// Clicking elsewhere, or leaving the window, ends the recording.
			OnFocus(func(on bool) {
				if !on && m.recording {
					m.stopRecording()
					m.changed()
				}
			}).
			OnClick(m.do(func() {
				if m.recording {
					m.stopRecording()
				} else {
					m.startRecording()
					box.Focus()
				}
			}))
		box.Children(func() {
			ui.Text(func() string {
				if recording() {
					return "请按下新的快捷键"
				}
				return m.shortcutText()
			}).Style(s.FontSize(look.FontBody), s.SingleLine(true), s.TextColor(func() s.Color {
				if recording() {
					return pal.Muted
				}
				return pal.Text
			}))
		})
		ui.Show(recording, func() {
			ui.Text("Esc 取消").Style(s.FontSize(look.FontCaption), s.TextColor(pal.Muted))
		}, func() {
			ui.Show(m.is(func() bool { return m.v.GlobalShortcut != "" }), func() {
				look.Button("恢复默认", 5, 11, look.FontBody).Label("恢复默认快捷键").
					OnClick(m.do(func() { m.v.GlobalShortcut = "" }))
			})
		})
	})
}
