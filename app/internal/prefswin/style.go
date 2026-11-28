package prefswin

import (
	"github.com/egoist/mygo/ui"

	"klip/internal/panel"
)

// primaryAction is the blue button of the window.
func primaryAction(c *ui.Context, p Palette, label string) ui.Element {
	return panel.PrimaryButton(c, p, label)
}

func statusChip(c *ui.Context, p Palette, label string, color ui.Color) {
	ui.Row(c).Padding(4, 8).Radius(5).Background(p.Hover).AlignItems(ui.Center).Children(func() { ui.Text(c, label).FontSize(12).TextColor(color).SingleLine() })
}
