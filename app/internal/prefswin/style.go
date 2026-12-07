package prefswin

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/look"
)

// primaryAction is the blue button of the window.
func primaryAction(label string) ui.Element {
	return look.PrimaryButton(label)
}

// statusChip is a small label in a colour: a text and a colour, each fixed
// or following the model.
func statusChip[V ui.StringValue, C s.ColorValue](label V, color C) {
	ui.Row().Style(s.Padding(4, 8), s.Radius(5), s.Background(pal.Hover), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(color), s.SingleLine(true))
	})
}
