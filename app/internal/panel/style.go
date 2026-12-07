package panel

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Shared typography is expressed in logical pixels; native DPI scaling remains
// enabled so text stays sharp without giving each window a different baseline.
const (
	FontBody      = 13
	FontCaption   = 12
	FontTitle     = 16
	WindowPadding = 16
	CardRadius    = 10
)

func ApplyTypography() {
	c := ui.Current()
	theme := *c.Theme()
	theme.FontSize = FontBody
	c.SetTheme(&theme)
}

// Windows' GDI surface does not composite alpha. Paint behind rounded content
// and let DWM clip the outer window, rather than exposing transparent black.
func WindowBackdrop(background s.Color) s.Color {
	if runtime.GOOS == "windows" {
		return background
	}
	return s.Transparent
}

// PrimaryButton is the button of the main action of a window or a dialog
// (保存, 确定, 立即更新): the blue of the palette, the size of Button.
func PrimaryButton(p Palette, label string) ui.Element {
	return filledButton(label, p.Blue, s.Hex("#2563EB"))
}

// DangerButton is PrimaryButton for an action that destroys (清空).
func DangerButton(p Palette, label string) ui.Element {
	return filledButton(label, p.Red, p.Red.Mix(s.RGB(0, 0, 0), 0.12))
}

func filledButton(label string, face, hover s.Color) ui.Element {
	b := ui.ButtonBase()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		face = hover
	}
	// TODO(mygo 1.0): .Center is an attribute now: put s.Center(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	return b.Padding(6, 14).Radius(6).Background(face).Center().Label(label).Children(func() {
		ui.Text(label).Style(s.FontSize(FontBody), s.FontWeight(600), s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
	})
}

// UseAccent makes the accent of the framework's own controls (progress bars,
// check boxes) the blue of the palette.
func UseAccent(p Palette) {
	c := ui.Current()
	t := *c.Theme()
	t.Accent = p.Blue
	c.SetTheme(&t)
}
