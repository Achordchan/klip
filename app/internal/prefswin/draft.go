package prefswin

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"klip/internal/panel"
)

func (m *Model) Dirty() bool { return m.v != m.observed }
func (m *Model) Save() bool {
	m.stopRecording()
	if err := m.Prefs.Save(m.observed, m.v); err != nil {
		m.toast("保存失败：" + err.Error())
		return false
	}
	m.v = m.Prefs.CurrentView()
	m.observed = m.v
	m.syncThemePreview()
	m.toast("设置已保存")
	return true
}
func (m *Model) RequestClose() {
	m.stopRecording()
	if !m.Dirty() {
		m.Host.Close()
		return
	}
	m.confirmClose = true
	if m.Redraw != nil {
		m.Redraw()
	}
}

// RequestQuit is the program about to quit. Without unsaved edits it returns
// false and the quit goes on. With some, it puts up the unsaved dialog and
// returns true: the quit waits, and quit is called once the edits are saved
// or discarded; "继续编辑" calls it off.
func (m *Model) RequestQuit(quit func()) bool {
	m.stopRecording()
	if !m.Dirty() {
		return false
	}
	m.confirmClose = true
	m.quitAfter = quit
	if m.Redraw != nil {
		m.Redraw()
	}
	return true
}

// leave ends the dialog after a save or a discard: the quit it was put up for
// goes on, or the window closes.
func (m *Model) leave() {
	m.confirmClose = false
	if quit := m.quitAfter; quit != nil {
		m.quitAfter = nil
		quit()
		return
	}
	m.Host.Close()
}

func (m *Model) stay() {
	m.confirmClose = false
	m.quitAfter = nil
}

func (m *Model) unsavedDialog(p Palette) {
	if !m.confirmClose {
		return
	}
	question, saveLabel := "是否保存修改后关闭？", "保存并关闭"
	if m.quitAfter != nil {
		question, saveLabel = "是否保存修改后退出 Klip？", "保存并退出"
	}
	ui.Overlay(func() {
		back := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Background(s.Hex("#00000066")), s.Align(s.Center), s.Justify(s.Center)).Modal()
		back.OverlayShortcut(0, ui.KeyEscape, func() {
			m.stay()
		})
		back.Children(func() {
			// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Width(390), s.Padding(20), s.Gap(16), s.Background(p.Panel), s.BorderWidth(1), s.BorderColor(p.Border), s.Radius(10)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("设置尚未保存").Style(s.FontSize(panel.FontTitle), s.FontWeight(600), s.TextColor(p.Text))
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(question).Style(s.FontSize(panel.FontBody), s.TextColor(p.Text))
				ui.Row().Style(s.Gap(8)).Children(func() {
					if panel.Button(p, "继续编辑", 5, 10, 13).Clicked() {
						m.stay()
					}
					if panel.Button(p, "放弃修改", 5, 10, 13).Clicked() {
						m.v = m.Prefs.CurrentView()
						m.observed = m.v
						m.syncThemePreview()
						m.leave()
					}
					if panel.Button(p, saveLabel, 5, 10, 13).Label(saveLabel).Clicked() {
						if m.Save() {
							m.leave()
						} else {
							m.stay() // the reason is in the toast; the quit is off
						}
					}
				})
			})
		})
	})
}
