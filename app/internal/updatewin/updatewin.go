// Package updatewin is the windows of an update: the check, the notice of a
// new version, the download and the messages (UpdateCheckWindow,
// UpdatePromptWindow, UpdateProgressWindow and MessageWindow of the C# client).
// They follow the state of the update.Coordinator, one window at a time.
package updatewin

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/panel"
	"klip/internal/update"
)

// Kind is which of the windows the state calls for.
type Kind string

const (
	None     Kind = ""
	Check    Kind = "check"
	Prompt   Kind = "prompt"
	Progress Kind = "progress"
	Message  Kind = "message"
)

// Sizes are content-area dimensions; native title bars are added by the window backend.
var Sizes = map[Kind][2]int{
	Check: {420, 148}, Prompt: {520, 360}, Progress: {520, 170}, Message: {480, 170},
}

// Host is what the windows ask of the program around it.
type Host interface {
	// Quit ends the program (a mandatory update that is declined).
	Quit()
}

// Model is the state of the windows. A window shows only while the user's
// own request is under way: a version that a silent check found is known to
// the main window's button, and nothing more.
type Model struct {
	Coordinator *update.Coordinator
	Host        Host
	// Go runs f in the background (go f()); tests run it at once.
	Go func(f func())
	// Quitting says that the program is quitting (may be nil): windows then
	// close for good.
	Quitting func() bool

	active bool
}

// New returns a Model.
func New(c *update.Coordinator, h Host) *Model {
	return &Model{Coordinator: c, Host: h, Go: func(f func()) { go f() }}
}

// Active says that a request of the user is under way.
func (m *Model) Active() bool { return m.active }

// Kind is the window that has to be on screen now.
func (m *Model) Kind() Kind {
	if !m.active && !m.mandatory() {
		return None
	}
	switch m.Coordinator.State().Phase {
	case update.Checking:
		return Check
	case update.Available:
		return Prompt
	case update.Downloading, update.Applying:
		return Progress
	case update.UpToDateNow, update.Problem:
		return Message
	}
	return None
}

// mandatory says that an update that must be installed is known: until it is
// installed (or the program quit) its window stays, whoever asked for it.
func (m *Model) mandatory() bool { return m.Coordinator.MustUpdate() != nil }

// Title is the title of the window of a kind.
func (m *Model) Title(k Kind) string {
	st := m.Coordinator.State()
	switch k {
	case Prompt:
		if st.Info != nil && m.mandatory() {
			return "需要更新"
		}
		return "发现新版本"
	case Progress:
		return "正在下载更新"
	case Message:
		return st.Title
	}
	return "检查更新"
}

// CheckNow is the user asking for a check (the tray's 检测更新...).
func (m *Model) CheckNow() {
	m.active = true
	m.Go(func() { m.Coordinator.Check(context.Background()) })
}

// ApplyNow is the user pressing the update button of the main window: the
// download starts at once, without the notice (ApplyAvailableUpdateAsync).
func (m *Model) ApplyNow() {
	m.active = true
	if m.Coordinator.Available() == nil {
		m.CheckNow()
		return
	}
	m.apply()
}

func (m *Model) apply() {
	m.Go(func() { m.Coordinator.Apply(context.Background()) })
}

// Finish ends the user's request: a message is read, a notice is put off.
func (m *Model) Finish() {
	m.Coordinator.Dismiss()
	m.active = false
}

// Declined is the window of a notice closed, or its cancel button: for an
// update that must be installed, that ends the program.
func (m *Model) Declined() {
	if m.mandatory() {
		m.Host.Quit()
		return
	}
	m.Finish()
}

// WindowClosed is for the close button of a window of the system.
func (m *Model) WindowClosed(k Kind) {
	switch k {
	case Prompt:
		m.Declined()
	case Message:
		if m.mandatory() {
			m.Host.Quit() // a mandatory update has no way out but the update and leaving
			return
		}
		m.Finish()
	}
}

// ---- views

// card is the Border of the windows: padding 16 over the colour of the
// window.
func frame(p panel.Palette, body func()) {
	c := ui.Current()
	// TODO(mygo 1.0): .Background(p.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	c.Root().Style(s.Background(p.Background))
	// TODO(mygo 1.0): .Background(p.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(10), s.Background(p.Background)).Children(body)
}

func button(p panel.Palette, label string) bool {
	return panel.Button(p, label, 5, 11, panel.FontBody).Label(label).Clicked()
}

func primary(p panel.Palette, label string) bool {
	return panel.PrimaryButton(p, label).Clicked()
}

func footer(p panel.Palette, buttons func()) {
	ui.Row().Style(s.Grow(1))
	buttonRow(p, buttons)
}

// buttonRow is the line and the buttons at the foot of a window, under what
// grows to fill the rest of it.
func buttonRow(p panel.Palette, buttons func()) {
	// TODO(mygo 1.0): .Background(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.Divider)).Margin(10, 0, 0)
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Justify(s.End)).Children(buttons)
}

// ViewCheck is the small window of a check under way.
func (m *Model) ViewCheck() {
	c := ui.Current()
	panel.ApplyTypography()
	p := panel.PaletteFor(c.Theme().Dark)
	c.Root().Style(s.Background(s.Transparent))
	st := m.Coordinator.State()
	msg := st.Message
	if msg == "" {
		msg = "正在连接更新服务器，请稍候..."
	}
	panel.UseAccent(p)
	// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12), s.Background(p.Panel), s.BorderWidth(1), s.BorderColor(p.Border), s.Radius(panel.CardRadius)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("检查更新中").Style(s.FontSize(panel.FontTitle), s.FontWeight(600), s.TextColor(p.Text))
		ui.ProgressBar(-1).Style(s.Width(s.Fill), s.Height(6)).Label("检查更新")
		// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(msg).Style(s.FontSize(12), s.TextColor(p.Muted))
	})
}

// ViewPrompt is the notice of a new version.
func (m *Model) ViewPrompt() {
	c := ui.Current()
	panel.ApplyTypography()
	p := panel.PaletteFor(c.Theme().Dark)
	info := m.Coordinator.State().Info
	if info == nil {
		return
	}
	frame(p, func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(m.Title(Prompt)).Style(s.FontSize(panel.FontTitle), s.FontWeight(600), s.TextColor(p.Text))
		// The notes take what the window has left above the buttons: the window
		// is of a fixed size, and the buttons must stay inside it.
		// TODO(mygo 1.0): .Background(p.Panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(12), s.Gap(8), s.Background(p.Panel), s.BorderWidth(1), s.BorderColor(p.Border), s.Radius(panel.CardRadius)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("版本：" + info.Version).Style(s.TextColor(p.Text))
			// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("更新内容：").Style(s.TextColor(p.Muted))
			// TODO(mygo 1.0): .Background(p.Control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(10), s.Background(p.Control), s.BorderWidth(1), s.BorderColor(p.Border), s.Radius(6)).Children(func() {
				notes := strings.TrimSpace(info.Notes)
				if notes == "" {
					notes = "（无）"
				}
				ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(notes).Style(s.TextColor(p.Text), s.Width(s.Fill)).Selectable()
				})
			})
		})
		buttonRow(p, func() {
			mandatory := m.mandatory()
			if !mandatory && button(p, "稍后") {
				m.Finish()
			}
			cancel := "取消"
			if mandatory {
				cancel = "退出"
			}
			if button(p, cancel) {
				m.Declined()
			}
			if primary(p, "立即更新") {
				m.apply()
			}
		})
	})
}

// ViewProgress is the download.
func (m *Model) ViewProgress() {
	c := ui.Current()
	panel.ApplyTypography()
	p := panel.PaletteFor(c.Theme().Dark)
	st := m.Coordinator.State()
	panel.UseAccent(p)
	frame(p, func() {
		status := "正在下载..."
		if st.Phase == update.Applying {
			status = st.Message
		}
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(status).Style(s.FontSize(panel.FontBody), s.TextColor(p.Text))
		value, detail := -1.0, ""
		switch {
		case st.Total > 0:
			value = min(1, float64(st.Read)/float64(st.Total))
			detail = size(st.Read) + " / " + size(st.Total)
		case st.Read > 0:
			detail = size(st.Read)
		}
		ui.ProgressBar(value).Style(s.Width(s.Fill), s.Height(6)).Label("下载进度")
		// TODO(mygo 1.0): .TextColor(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(detail).Style(s.FontSize(panel.FontCaption), s.TextColor(p.Muted))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.Message != "" && st.Phase == update.Downloading {
			// TODO(mygo 1.0): .TextColor(p.Red) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(st.Message).Style(s.FontSize(panel.FontCaption), s.TextColor(p.Red))
		}
	})
}

// ViewMessage is a message: that there is nothing newer, or what went wrong.
func (m *Model) ViewMessage() {
	c := ui.Current()
	panel.ApplyTypography()
	p := panel.PaletteFor(c.Theme().Dark)
	st := m.Coordinator.State()
	frame(p, func() {
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(st.Title).Style(s.FontSize(panel.FontTitle), s.FontWeight(600), s.TextColor(p.Text))
		// The message as text, as the other windows say things: a box around
		// one line looked like an empty field. A long one scrolls.
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(st.Detail).Style(s.TextColor(p.Text), s.Width(s.Fill)).Selectable()
		})
		footer(p, func() {
			if st.Phase == update.Problem && st.Info != nil {
				// After a failed look the known update can still be installed.
				retry := "重试"
				if st.Check {
					retry = "立即更新"
				}
				if button(p, retry) {
					m.apply()
				}
			}
			if m.mandatory() {
				if primary(p, "退出") {
					m.Host.Quit()
				}
			} else if primary(p, "确定") {
				m.Finish()
			}
		})
	})
}

// View is the view of the window the state calls for, for a window that is
// the only one (and for the tests).
func (m *Model) View() {
	switch m.Kind() {
	case Check:
		m.ViewCheck()
	case Prompt:
		m.ViewPrompt()
	case Progress:
		m.ViewProgress()
	case Message:
		m.ViewMessage()
	}
}

// size is UpdateProgressWindow.FormatBytes: two decimals.
func size(n int64) string {
	const kb = 1024.0
	const mb, gb = kb * 1024, kb * 1024 * 1024
	switch {
	case float64(n) >= gb:
		return fmt.Sprintf("%.2f GB", float64(n)/gb)
	case float64(n) >= mb:
		return fmt.Sprintf("%.2f MB", float64(n)/mb)
	case float64(n) >= kb:
		return fmt.Sprintf("%.2f KB", float64(n)/kb)
	}
	return fmt.Sprintf("%d B", n)
}
