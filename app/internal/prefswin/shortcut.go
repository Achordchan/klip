package prefswin

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"klip/internal/hotkey"
	"klip/internal/panel"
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
	m.recording, m.recordFocused = true, false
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
func (m *Model) recordKey(ev ui.InputEvent) bool {
	if !m.recording || ev.Kind != ui.InputKeyDown || ev.Repeat {
		return false
	}
	key := ev.Key
	if goos == "darwin" && ev.PhysicalKey != ui.KeyUnknown {
		// The keys of a Mac shortcut are places on the keyboard.
		key = ev.PhysicalKey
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
func (m *Model) shortcutRow(c *ui.Context, p Palette) {
	row(c, p, "唤出快捷键", false, func() {
		text, col, edge := m.shortcutText(), p.Text, p.Border
		if m.recording {
			text, col, edge = "请按下新的快捷键", p.Muted, p.Blue
		}
		box := ui.Row(c).Width(180).Height(32).Padding(0, 10).AlignItems(ui.Center).
			Background(p.Control).Border(1, edge).Radius(6).
			Focusable().FocusRing(false).Cursor(ui.CursorPointer).Label("唤出快捷键").
			HandleInput(m.recordKey)
		box.Children(func() {
			ui.Text(c, text).FontSize(panel.FontBody).TextColor(col).SingleLine()
		})
		if box.Clicked() {
			if m.recording {
				m.stopRecording()
			} else {
				m.startRecording()
				box.Focus()
			}
		}
		// Clicking elsewhere, or leaving the window, ends the recording.
		if m.recording {
			if box.Focused() {
				m.recordFocused = true
			} else if m.recordFocused {
				m.stopRecording()
			}
		}
		if m.recording {
			ui.Text(c, "Esc 取消").FontSize(panel.FontCaption).TextColor(p.Muted)
		} else if m.v.GlobalShortcut != "" {
			if panel.Button(c, p, "恢复默认", 5, 11, panel.FontBody).Label("恢复默认快捷键").Clicked() {
				m.v.GlobalShortcut = ""
			}
		}
	})
}
