// Package look is the look the windows of Klip share: the colours of
// App.axaml, the sizes of text, the buttons, and the themes of the windows.
package look

import s "github.com/egoist/mygo/style"

// Palette is the set of colours of App.axaml, one for each theme variant. The
// windows of Klip draw with these and not with the colours of the toolkit's
// theme, as the .NET client does. (Avalonia writes #AARRGGBB, MyGo #RRGGBBAA:
// the translucent ones are turned around.)
type Palette struct {
	Background  s.Color // AppBackground: the window
	Panel       s.Color // AppPanelBackground: the bars above and below
	Control     s.Color // AppControlBackground: buttons, inputs, tags
	Hover       s.Color // AppControlHoverBackground
	Pressed     s.Color // AppControlPressedBackground: also the chosen row
	Border      s.Color // AppBorder
	Divider     s.Color // AppDivider
	Text        s.Color // AppForeground
	Muted       s.Color // AppMutedForeground
	Muted2      s.Color // AppMuted2Foreground
	PreviewBg   s.Color // AppPreviewBackground
	PreviewBtn  s.Color // AppPreviewButtonBackground
	ToastBg     s.Color // AppToastBackground
	ToastText   s.Color // AppToastForeground
	Star        s.Color // the gold of a favourite
	UpdateBg    s.Color // the orange of the update button
	UpdateEdge  s.Color
	Blue        s.Color // the save button
	Red         s.Color // the clear button
	WorkingIcon s.Color
	OKIcon      s.Color
	ErrIcon     s.Color
}

// PaletteFor returns the colours of the dark or the light variant.
func PaletteFor(dark bool) Palette {
	p := Palette{
		Star:        s.Hex("#D8C05E"),
		UpdateBg:    s.Hex("#F97316"),
		UpdateEdge:  s.Hex("#EA580C"),
		Blue:        s.Hex("#3B82F6"),
		Red:         s.Hex("#EF4444"),
		WorkingIcon: s.Hex("#F59E0B"),
		OKIcon:      s.Hex("#10B981"),
		ErrIcon:     s.Hex("#EF4444"),
		PreviewBtn:  s.Hex("#00000066"),
	}
	if dark {
		p.Background, p.Panel = s.Hex("#1E1E1E"), s.Hex("#171717")
		p.Control, p.Hover, p.Pressed = s.Hex("#2A2A2A"), s.Hex("#333333"), s.Hex("#3A3A3A")
		p.Border, p.Divider = s.Hex("#3A3A3A"), s.Hex("#2A2A2A")
		p.Text, p.Muted, p.Muted2 = s.Hex("#EAEAEA"), s.Hex("#CFCFCF"), s.Hex("#A8A8A8")
		p.PreviewBg = s.Hex("#111111EE")
		p.ToastBg, p.ToastText = s.Hex("#333333CC"), s.Hex("#F0F0F0")
		return p
	}
	p.Background, p.Panel = s.Hex("#F3F5F7"), s.Hex("#FFFFFF")
	p.Control, p.Hover, p.Pressed = s.Hex("#FFFFFF"), s.Hex("#F0F0F0"), s.Hex("#E8E8E8")
	p.Border, p.Divider = s.Hex("#DCE1E7"), s.Hex("#E7EBF0")
	p.Text, p.Muted, p.Muted2 = s.Hex("#202A36"), s.Hex("#576575"), s.Hex("#738090")
	p.PreviewBg = s.Hex("#FFFFFFEE")
	p.ToastBg, p.ToastText = s.Hex("#111111CC"), s.Hex("#FFFFFF")
	return p
}

// Colors is the palette that follows the window's appearance: each colour is
// the light one's and the dark one's (s.LightDark), which the window resolves
// as it paints. Style with these; PaletteFor is for code that needs one
// side's colours whole.
var Colors = themed()

func themed() Palette {
	l, d := PaletteFor(false), PaletteFor(true)
	pair := func(a, b s.Color) s.Color {
		if a == b {
			return a
		}
		return s.LightDark(a, b)
	}
	return Palette{
		Background: pair(l.Background, d.Background), Panel: pair(l.Panel, d.Panel),
		Control: pair(l.Control, d.Control), Hover: pair(l.Hover, d.Hover), Pressed: pair(l.Pressed, d.Pressed),
		Border: pair(l.Border, d.Border), Divider: pair(l.Divider, d.Divider),
		Text: pair(l.Text, d.Text), Muted: pair(l.Muted, d.Muted), Muted2: pair(l.Muted2, d.Muted2),
		PreviewBg: pair(l.PreviewBg, d.PreviewBg), PreviewBtn: pair(l.PreviewBtn, d.PreviewBtn),
		ToastBg: pair(l.ToastBg, d.ToastBg), ToastText: pair(l.ToastText, d.ToastText),
		Star: pair(l.Star, d.Star), UpdateBg: pair(l.UpdateBg, d.UpdateBg), UpdateEdge: pair(l.UpdateEdge, d.UpdateEdge),
		Blue: pair(l.Blue, d.Blue), Red: pair(l.Red, d.Red),
		WorkingIcon: pair(l.WorkingIcon, d.WorkingIcon), OKIcon: pair(l.OKIcon, d.OKIcon), ErrIcon: pair(l.ErrIcon, d.ErrIcon),
	}
}
