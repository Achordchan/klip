package prefswin

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/panel"
)

// primaryAction is the blue button of the window.
func primaryAction(p Palette, label string) ui.Element {
	return panel.PrimaryButton(p, label)
}

func statusChip(p Palette, label string, color s.Color) {
	// TODO(mygo 1.0): .Background(p.Hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Padding(4, 8), s.Radius(5), s.Background(p.Hover), s.Align(s.Center)).Children(func() { ui.Text(label).Style(s.FontSize(12), s.TextColor(color), s.SingleLine(true)) })
}
