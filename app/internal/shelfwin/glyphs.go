package shelfwin

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// The stroked icons of the shelf, in the manner of the About window's:
// ui.Icon paints them in the colour of the text, so one serves both themes.
const (
	pathClose = "M 3 3 L 21 21 M 21 3 L 3 21"
	// a tray with an arrow coming down into it
	pathDrop = "M 12 3 L 12 14 M 7.5 9.5 L 12 14 L 16.5 9.5 M 4 14 L 4 18.5 C 4 19.3 4.7 20 5.5 20 L 18.5 20 C 19.3 20 20 19.3 20 18.5 L 20 14"
)

var (
	glyphMu    sync.Mutex
	glyphCache = map[string]*ui.SVG{}
)

func glyph(path string) *ui.SVG {
	glyphMu.Lock()
	defer glyphMu.Unlock()
	if svg, ok := glyphCache[path]; ok {
		return svg
	}
	svg := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">` +
		`<path d="` + path + `" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
	glyphCache[path] = svg
	return svg
}
