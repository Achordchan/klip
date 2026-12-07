package prefswin

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"klip/internal/look"
)

func (m *Model) Dirty() bool { return m.v != m.observed }
func (m *Model) Save() bool {
	m.stopRecording()
	if err := m.Prefs.Save(m.observed, m.v); err != nil {
		m.toast("保存失败：" + err.Error())
		m.changed()
		return false
	}
	m.v = m.Prefs.CurrentView()
	m.observed = m.v
	m.syncThemePreview()
	m.toast("设置已保存")
	m.changed()
	return true
}
func (m *Model) RequestClose() {
	m.stopRecording()
	if !m.Dirty() {
		m.Host.Close()
		return
	}
	m.confirmClose = true
	m.changed()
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
	m.changed()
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

func (m *Model) unsavedDialog() {
	quitting := func() bool { m.watch(); return m.quitAfter != nil }
	ui.Show(m.is(func() bool { return m.confirmClose }), func() {
		ui.Overlay(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Background(s.Hex("#00000066")),
				s.Align(s.Center), s.Justify(s.Center)).Modal().
				OverlayShortcut(0, ui.KeyEscape, m.do(m.stay)).
				Children(func() {
					ui.Column().Style(s.Width(390), s.Padding(20), s.Gap(16), s.Background(pal.Panel), s.BorderWidth(1), s.BorderColor(pal.Border), s.Radius(10)).Children(func() {
						ui.Text("设置尚未保存").Style(s.FontSize(look.FontTitle), s.FontWeight(600), s.TextColor(pal.Text))
						ui.Text(func() string {
							if quitting() {
								return "是否保存修改后退出 Klip？"
							}
							return "是否保存修改后关闭？"
						}).Style(s.FontSize(look.FontBody), s.TextColor(pal.Text))
						ui.Row().Style(s.Gap(8)).Children(func() {
							look.Button("继续编辑", 5, 10, 13).OnClick(m.do(m.stay))
							look.Button("放弃修改", 5, 10, 13).OnClick(m.do(func() {
								m.v = m.Prefs.CurrentView()
								m.observed = m.v
								m.syncThemePreview()
								m.leave()
							}))
							saveLabel := func() string {
								if quitting() {
									return "保存并退出"
								}
								return "保存并关闭"
							}
							look.Button(saveLabel, 5, 10, 13).Label(saveLabel).OnClick(m.do(func() {
								if m.Save() {
									m.leave()
								} else {
									m.stay() // the reason is in the toast; the quit is off
								}
							}))
						})
					})
				})
		})
	})
}
