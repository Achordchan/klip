package look

import (
	"runtime"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPalettes(t *testing.T) {
	d, l := PaletteFor(true), PaletteFor(false)
	if d.Background != s.Hex("#1E1E1E") || l.Background != s.Hex("#F3F5F7") || d.Panel != s.Hex("#171717") {
		t.Fatalf("backgrounds: %+v %+v", d.Background, l.Background)
	}
	// App.axaml writes #EE111111: alpha first.
	if d.PreviewBg.A != 0xEE || d.PreviewBg.R != 0x11 || d.ToastBg.A != 0xCC || d.ToastBg.R != 0x33 {
		t.Fatalf("translucent colours: %+v %+v", d.PreviewBg, d.ToastBg)
	}
	if l.ToastBg.A != 0xCC || l.ToastBg.R != 0x11 || l.Text != s.Hex("#202A36") {
		t.Fatalf("light: %+v", l)
	}
}

func TestColorsFollowTheAppearance(t *testing.T) {
	l, d := PaletteFor(false), PaletteFor(true)
	lt, dt := ui.LightTheme(), ui.DarkTheme()
	for _, c := range []struct {
		name      string
		got, want s.Color
	}{
		{"light background", lt.Resolve(Colors.Background), l.Background},
		{"dark background", dt.Resolve(Colors.Background), d.Background},
		{"light text", lt.Resolve(Colors.Text), l.Text},
		{"dark text", dt.Resolve(Colors.Text), d.Text},
		{"dark toast", dt.Resolve(Colors.ToastBg), d.ToastBg},
		{"blue", dt.Resolve(Colors.Blue), d.Blue},
	} {
		if c.got.R != c.want.R || c.got.G != c.want.G || c.got.B != c.want.B || c.got.A != c.want.A {
			t.Errorf("%s: %+v, want %+v", c.name, c.got, c.want)
		}
	}
}

func TestBackdropMatchesNativeSurface(t *testing.T) {
	for _, dark := range []bool{false, true} {
		bg := PaletteFor(dark).Background
		want := s.Transparent
		if runtime.GOOS == "windows" {
			want = bg
		}
		if got := Backdrop(bg); got != want {
			t.Fatalf("backdrop=%v want %v", got, want)
		}
	}
}

// pixel is the colour at the middle of the element showing label.
func pixel(t *testing.T, tt *ui.Tester, label string) [4]uint8 {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %q", label, tt.Texts())
	}
	img := tt.Image()
	sc := float32(img.Bounds().Dx()) / 200
	c := img.RGBAAt(int((r.X+2)*sc), int((r.Y+2)*sc))
	return [4]uint8{c.R, c.G, c.B, c.A}
}

func TestButtonsFollowThePointerAndTheTheme(t *testing.T) {
	clicks := 0
	tt := ui.NewTester(func() {
		Apply(true)
		ui.Column().Style(s.Padding(20), s.Gap(20)).Children(func() {
			Button("普通", 6, 14, FontBody).OnClick(func() { clicks++ })
			PrimaryButton("保存").OnClick(func() { clicks++ })
		})
	}, 200, 200)
	plain := pixel(t, tt, "普通")
	if l := PaletteFor(false).Control; plain != [4]uint8{l.R, l.G, l.B, 255} {
		t.Errorf("light button %v, want %v", plain, l)
	}
	if err := tt.Hover("普通"); err != nil {
		t.Fatal(err)
	}
	if h := PaletteFor(false).Hover; pixel(t, tt, "普通") != [4]uint8{h.R, h.G, h.B, 255} {
		t.Errorf("hovered button %v, want %v", pixel(t, tt, "普通"), h)
	}
	tt.SetDark(true)
	tt.MoveTo(ui.Point{X: 199, Y: 199})
	if d := PaletteFor(true).Control; pixel(t, tt, "普通") != [4]uint8{d.R, d.G, d.B, 255} {
		t.Errorf("dark button %v, want %v", pixel(t, tt, "普通"), d)
	}
	if b := s.Hex("#3B82F6"); pixel(t, tt, "保存") != [4]uint8{b.R, b.G, b.B, 255} {
		t.Errorf("primary %v", pixel(t, tt, "保存"))
	}
	for _, l := range []string{"普通", "保存"} {
		if err := tt.Click(l); err != nil {
			t.Fatal(err)
		}
	}
	if clicks != 2 {
		t.Fatalf("clicks %d", clicks)
	}
	checkClean(t, tt)
}

func checkClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if u := tt.StaticEffects(); len(u) > 0 {
		t.Errorf("static effects: %v", u)
	}
	if u := tt.OwnedWrites(); len(u) > 0 {
		t.Errorf("owned writes: %v", u)
	}
}
