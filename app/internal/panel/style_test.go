package panel

import (
	s "github.com/egoist/mygo/style"
	"runtime"
	"testing"
)

func TestWindowBackdropMatchesNativeSurface(t *testing.T) {
	for _, dark := range []bool{false, true} {
		bg := PaletteFor(dark).Background
		want := s.Transparent
		if runtime.GOOS == "windows" {
			want = bg
		}
		if got := WindowBackdrop(bg); got != want {
			t.Fatalf("backdrop=%v want %v", got, want)
		}
	}
}
