package panel

import (
	"runtime"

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

func ApplyTypography(c *ui.Context) {
	theme := *c.Theme()
	theme.FontSize = FontBody
	c.SetTheme(&theme)
}

// Windows' GDI surface does not composite alpha. Paint behind rounded content
// and let DWM clip the outer window, rather than exposing transparent black.
func WindowBackdrop(background ui.Color) ui.Color {
	if runtime.GOOS == "windows" {
		return background
	}
	return ui.Transparent
}

// PrimaryButton is the button of the main action of a window or a dialog
// (保存, 确定, 立即更新): the blue of the palette, the size of Button.
func PrimaryButton(c *ui.Context, p Palette, label string) ui.Element {
	return filledButton(c, label, p.Blue, ui.Hex("#2563EB"))
}

// DangerButton is PrimaryButton for an action that destroys (清空).
func DangerButton(c *ui.Context, p Palette, label string) ui.Element {
	return filledButton(c, label, p.Red, p.Red.Mix(ui.RGB(0, 0, 0), 0.12))
}

func filledButton(c *ui.Context, label string, face, hover ui.Color) ui.Element {
	b := ui.ButtonBase(c)
	if b.Hovered() {
		face = hover
	}
	return b.Padding(6, 14).Radius(6).Background(face).Center().Label(label).Children(func() {
		ui.Text(c, label).FontSize(FontBody).FontWeight(600).TextColor(ui.RGB(255, 255, 255)).SingleLine()
	})
}

// UseAccent makes the accent of the framework's own controls (progress bars,
// check boxes) the blue of the palette.
func UseAccent(c *ui.Context, p Palette) {
	t := *c.Theme()
	t.Accent = p.Blue
	c.SetTheme(&t)
}
