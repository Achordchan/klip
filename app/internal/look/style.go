package look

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

// Apply gives the window being made the themes of Klip: the system's light
// and dark ones with the size of text of FontBody, and, with accent, the
// blue of the palette as the accent of the framework's own controls
// (progress bars, check boxes). The window still follows the system's
// appearance. Call it in a view.
func Apply(accent bool) {
	light, dark := *ui.LightTheme(), *ui.DarkTheme()
	for _, t := range []*ui.Theme{&light, &dark} {
		t.FontSize = FontBody
		if accent {
			t.Accent = blue
		}
	}
	ui.Current().SetThemes(&light, &dark)
}

var blue = s.Hex("#3B82F6")

// Caret is the colour of the caret of Klip's text inputs: the framework's
// accent, as before 1.0, which paints it in the colour of the text. Give it
// to each input, s.CaretColor(look.Caret).
var Caret = s.LightDark(ui.LightTheme().Accent, ui.DarkTheme().Accent)

// Backdrop is what the window's root paints behind the rounded content.
// Windows' GDI surface does not composite alpha: paint the background there
// and let DWM clip the outer window, rather than exposing transparent black.
func Backdrop(background s.Color) s.Color {
	if runtime.GOOS == "windows" {
		return background
	}
	return s.Transparent
}

// Button is the button of the windows of Klip, with the padding and text
// size the window asks for.
func Button[V ui.StringValue](label V, padV, padH, font float32) ui.Element {
	return ui.ButtonBase().Style(
		s.Padding(padV, padH), s.Radius(6), s.BorderWidth(1), s.BorderColor(Colors.Border),
		s.Background(Colors.Control),
		s.Hover(s.Background(Colors.Hover)),
		s.Pressed(s.Background(Colors.Pressed)),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(font), s.TextColor(Colors.Text), s.SingleLine(true))
	})
}

// PrimaryButton is the button of the main action of a window or a dialog
// (保存, 确定, 立即更新): the blue of the palette, the size of Button.
func PrimaryButton[V ui.StringValue](label V) ui.Element {
	return filledButton(label, primary)
}

// DangerButton is PrimaryButton for an action that destroys (清空).
func DangerButton[V ui.StringValue](label V) ui.Element {
	return filledButton(label, danger)
}

var (
	filled = s.Of(s.Padding(6, 14), s.Radius(6))
	// the face and, under the pointer, a darker one
	primary = s.Of(filled, s.Background(blue), s.Hover(s.Background(s.Hex("#2563EB"))))
	danger  = s.Of(filled, s.Background(s.Hex("#EF4444")), s.Hover(s.Background(s.Hex("#EF4444").Mix(s.RGB(0, 0, 0), 0.12))))

	filledText = s.Of(s.FontSize(FontBody), s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
)

func filledButton[V ui.StringValue](label V, look s.Attr) ui.Element {
	return ui.ButtonBase().Label(label).Style(look).Children(func() {
		ui.Text(label).Style(filledText)
	})
}
