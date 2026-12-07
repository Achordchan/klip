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

	"klip/internal/look"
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
	live   *live
}

// live is what the windows show, in signals: the state of the coordinator,
// as Refresh last read it.
type live struct {
	state  *ui.Signal[update.State]
	active *ui.Signal[bool]
	must   *ui.Signal[bool]
}

func (m *Model) signals() *live {
	if m.live == nil {
		m.live = &live{state: ui.NewSignal(m.Coordinator.State()), active: ui.NewSignal(m.active), must: ui.NewSignal(m.mandatory())}
	}
	return m.live
}

// Refresh has the windows show the state of the coordinator as it is now.
// Call it on the UI thread, when the state changed (the Manager's Sync does).
func (m *Model) Refresh() {
	l := m.signals()
	l.state.Set(m.Coordinator.State())
	l.active.Set(m.active)
	l.must.Set(m.mandatory())
}

// New returns a Model.
func New(c *update.Coordinator, h Host) *Model {
	return &Model{Coordinator: c, Host: h, Go: func(f func()) { go f() }}
}

// Active says that a request of the user is under way.
func (m *Model) Active() bool { return m.active }

// Kind is the window that has to be on screen now.
func (m *Model) Kind() Kind { return kindOf(m.active, m.mandatory(), m.Coordinator.State().Phase) }

func kindOf(active, mandatory bool, phase update.Phase) Kind {
	if !active && !mandatory {
		return None
	}
	switch phase {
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
func (m *Model) Title(k Kind) string { return titleOf(k, m.Coordinator.State(), m.mandatory()) }

func titleOf(k Kind, st update.State, mandatory bool) string {
	switch k {
	case Prompt:
		if st.Info != nil && mandatory {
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

// finish, decline, apply and quit are the buttons: what they change shows at
// once, before the Manager hears of it.
func (m *Model) finish()  { m.Finish(); m.Refresh() }
func (m *Model) decline() { m.Declined(); m.Refresh() }
func (m *Model) quit()    { m.Host.Quit() }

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

var (
	col = look.Colors

	page      = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(10), s.Background(col.Background))
	checkCard = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12), s.Background(col.Panel),
		s.BorderWidth(1), s.BorderColor(col.Border), s.Radius(look.CardRadius))
	title    = s.Of(s.FontSize(look.FontTitle), s.FontWeight(s.Semibold), s.TextColor(col.Text))
	text     = s.TextColor(col.Text)
	muted    = s.TextColor(col.Muted)
	small    = s.Of(s.FontSize(12), s.TextColor(col.Muted))
	caption  = s.Of(s.FontSize(look.FontCaption), s.TextColor(col.Muted))
	failure  = s.Of(s.FontSize(look.FontCaption), s.TextColor(col.Red))
	bar      = s.Of(s.Width(s.Fill), s.Height(6))
	fill     = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	notesBox = s.Of(fill, s.Padding(12), s.Gap(8), s.Background(col.Panel), s.BorderWidth(1), s.BorderColor(col.Border), s.Radius(look.CardRadius))
	notesIn  = s.Of(fill, s.Padding(10), s.Background(col.Control), s.BorderWidth(1), s.BorderColor(col.Border), s.Radius(6))
	wide     = s.Of(s.Width(s.Fill), text)
	rule     = s.Of(s.Width(s.Fill), s.Height(1), s.Background(col.Divider), s.MarginTop(10))
	buttons  = s.Of(s.Direction(s.Horizontal), s.Width(s.Fill), s.Gap(10), s.Justify(s.End))
)

// frame is the Border of the windows: padding 16 over the colour of the
// window.
func frame(body func()) {
	ui.Current().Root().Style(s.Background(col.Background))
	ui.Column().Style(page).Children(body)
}

func button[V ui.StringValue](label V, onClick func()) {
	look.Button(label, 5, 11, look.FontBody).Label(label).OnClick(onClick)
}

func primary(label string, onClick func()) {
	look.PrimaryButton(label).OnClick(onClick)
}

func footer(buttons func()) {
	ui.Row().Style(s.Grow(1))
	buttonRow(buttons)
}

// buttonRow is the line and the buttons at the foot of a window, under what
// grows to fill the rest of it.
func buttonRow(row func()) {
	ui.Box().Style(rule)
	ui.Row().Style(buttons).Children(row)
}

// ViewCheck is the small window of a check under way.
func (m *Model) ViewCheck() {
	look.Apply(true)
	l := m.signals()
	ui.Current().Root().Style(s.Background(s.Transparent))
	ui.Column().Style(checkCard).Children(func() {
		ui.Text("检查更新中").Style(title)
		ui.ProgressBar(-1).Label("检查更新").Style(bar)
		ui.Text(func() string {
			if msg := l.state.Get().Message; msg != "" {
				return msg
			}
			return "正在连接更新服务器，请稍候..."
		}).Style(small)
	})
}

// ViewPrompt is the notice of a new version.
func (m *Model) ViewPrompt() {
	look.Apply(false)
	l := m.signals()
	frame(func() {
		ui.Show(func() bool { return l.state.Get().Info != nil }, func() {
			ui.Text(func() string { return titleOf(Prompt, l.state.Get(), l.must.Get()) }).Style(title)
			// The notes take what the window has left above the buttons: the
			// window is of a fixed size, and the buttons must stay inside it.
			ui.Column().Style(notesBox).Children(func() {
				ui.Text(func() string { return "版本：" + version(l.state.Get()) }).Style(text)
				ui.Text("更新内容：").Style(muted)
				ui.Column().Style(notesIn).Children(func() {
					ui.ScrollView().Style(fill).Children(func() {
						ui.Text(func() string { return notes(l.state.Get()) }).Selectable().Style(wide)
					})
				})
			})
			buttonRow(func() {
				ui.Show(func() bool { return !l.must.Get() }, func() {
					button("稍后", m.finish)
				})
				button(func() string {
					if l.must.Get() {
						return "退出"
					}
					return "取消"
				}, m.decline)
				primary("立即更新", m.apply)
			})
		})
	})
}

func version(st update.State) string {
	if st.Info == nil {
		return ""
	}
	return st.Info.Version
}

func notes(st update.State) string {
	if st.Info == nil {
		return ""
	}
	if n := strings.TrimSpace(st.Info.Notes); n != "" {
		return n
	}
	return "（无）"
}

// ViewProgress is the download.
func (m *Model) ViewProgress() {
	look.Apply(true)
	l := m.signals()
	frame(func() {
		ui.Text(func() string {
			if st := l.state.Get(); st.Phase == update.Applying {
				return st.Message
			}
			return "正在下载..."
		}).Style(s.FontSize(look.FontBody), text)
		ui.ProgressBar(func() float64 {
			if st := l.state.Get(); st.Total > 0 {
				return min(1, float64(st.Read)/float64(st.Total))
			}
			return -1
		}).Label("下载进度").Style(bar)
		ui.Text(func() string {
			switch st := l.state.Get(); {
			case st.Total > 0:
				return size(st.Read) + " / " + size(st.Total)
			case st.Read > 0:
				return size(st.Read)
			}
			return ""
		}).Style(caption)
		ui.Show(func() bool { st := l.state.Get(); return st.Message != "" && st.Phase == update.Downloading }, func() {
			ui.Text(func() string { return l.state.Get().Message }).Style(failure)
		})
	})
}

// ViewMessage is a message: that there is nothing newer, or what went wrong.
func (m *Model) ViewMessage() {
	look.Apply(false)
	l := m.signals()
	frame(func() {
		ui.Text(func() string { return l.state.Get().Title }).Style(title)
		// The message as text, as the other windows say things: a box around
		// one line looked like an empty field. A long one scrolls.
		ui.ScrollView().Style(fill).Children(func() {
			ui.Text(func() string { return l.state.Get().Detail }).Selectable().Style(wide)
		})
		footer(func() {
			// After a failed look the known update can still be installed.
			ui.Show(func() bool { st := l.state.Get(); return st.Phase == update.Problem && st.Info != nil }, func() {
				button(func() string {
					if l.state.Get().Check {
						return "立即更新"
					}
					return "重试"
				}, m.apply)
			})
			ui.Show(l.must, func() {
				primary("退出", m.quit)
			}, func() {
				primary("确定", m.finish)
			})
		})
	})
}

// View is the view of the window the state calls for, for a window that is
// the only one (and for the tests).
func (m *Model) View() {
	l := m.signals()
	ui.DynamicOn(func() Kind { return kindOf(l.active.Get(), l.must.Get(), l.state.Get().Phase) }, func(k Kind) {
		switch k {
		case Check:
			m.ViewCheck()
		case Prompt:
			m.ViewPrompt()
		case Progress:
			m.ViewProgress()
		case Message:
			m.ViewMessage()
		}
	})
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
