package thumbs

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func withDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "thumbs")
	SetDir(d)
	t.Cleanup(func() { SetDir("") })
	return d
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestShrinkAveragesAndKeepsAspect(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			c := color.NRGBA{255, 0, 0, 255}
			if x >= 200 {
				c = color.NRGBA{0, 0, 255, 255}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	out := Shrink(src, 72)
	if w, h := out.Bounds().Dx(), out.Bounds().Dy(); w != 72 || h != 36 {
		t.Fatalf("size %dx%d", w, h)
	}
	if c := out.RGBAAt(0, 0); c != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("left %v", c)
	}
	if c := out.RGBAAt(71, 35); c != (color.RGBA{0, 0, 255, 255}) {
		t.Fatalf("right %v", c)
	}
	// a half transparent picture stays premultiplied and half transparent
	half := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for i := 0; i < len(half.Pix); i += 4 {
		half.Pix[i], half.Pix[i+3] = 200, 128
	}
	if c := Shrink(half, 72).RGBAAt(5, 5); c.A != 128 || c.R != uint8(200*128/255) {
		t.Fatalf("premultiplied %v", c)
	}
	// a smaller picture keeps its size
	if b := Shrink(image.NewGray(image.Rect(0, 0, 30, 20)), 72).Bounds(); b.Dx() != 30 || b.Dy() != 20 {
		t.Fatalf("small %v", b)
	}
}

func TestStoreLoadAndStaleness(t *testing.T) {
	d := withDir(t)
	src := filepath.Join(t.TempDir(), "a.png")
	writePNG(t, src, image.NewRGBA(image.Rect(0, 0, 300, 100)))
	if _, _, _, ok := Load(src, ListSide); ok {
		t.Fatal("nothing stored yet")
	}
	small := Shrink(image.NewRGBA(image.Rect(0, 0, 300, 100)), ListSide)
	Store(src, ListSide, small, 300, 100)
	img, ow, oh, ok := Load(src, ListSide)
	if !ok || ow != 300 || oh != 100 || img.Bounds().Dx() != 72 || img.Bounds().Dy() != 24 {
		t.Fatalf("load: ok=%v %dx%d %v", ok, ow, oh, img)
	}
	if info, err := os.Stat(d); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		t.Fatalf("folder not private: %v %v", info, err)
	}
	// the picture changes: the thumbnail is no longer it
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(src, later, later); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := Load(src, ListSide); ok {
		t.Fatal("a thumbnail of a changed picture was used")
	}
	Sweep()
	if m, _ := filepath.Glob(filepath.Join(d, "*.kth")); len(m) != 0 {
		t.Fatalf("stale thumbnail kept: %v", m)
	}
}

func TestForgetAndSweepRemoveThumbnailsOfDeletedPictures(t *testing.T) {
	d := withDir(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png")
	for _, p := range []string{a, b} {
		writePNG(t, p, image.NewRGBA(image.Rect(0, 0, 50, 50)))
		Make(p, image.NewRGBA(image.Rect(0, 0, 50, 50)))
	}
	if m, _ := filepath.Glob(filepath.Join(d, "*.kth")); len(m) != 2 {
		t.Fatalf("made %v", m)
	}
	os.Remove(a)
	Forget(a)
	if _, _, _, ok := Load(b, ListSide); !ok {
		t.Fatal("forgetting a took b")
	}
	os.Remove(b) // deleted while the program was not running
	os.WriteFile(filepath.Join(d, ".part-123"), []byte("x"), 0o600)
	Sweep()
	if m, _ := filepath.Glob(filepath.Join(d, "*")); len(m) != 0 {
		t.Fatalf("left behind: %v", m)
	}
}

func TestBrokenThumbnailIsIgnored(t *testing.T) {
	d := withDir(t)
	src := filepath.Join(t.TempDir(), "a.png")
	writePNG(t, src, image.NewRGBA(image.Rect(0, 0, 50, 50)))
	Make(src, image.NewRGBA(image.Rect(0, 0, 50, 50)))
	f := fileOf(d, src, ListSide)
	data, _ := os.ReadFile(f)
	os.WriteFile(f, data[:len(data)-10], 0o600)
	if _, _, _, ok := Load(src, ListSide); ok {
		t.Fatal("a cut off thumbnail was used")
	}
}

func TestDisabledKeepsNothing(t *testing.T) {
	SetDir("")
	src := filepath.Join(t.TempDir(), "a.png")
	writePNG(t, src, image.NewRGBA(image.Rect(0, 0, 50, 50)))
	Make(src, image.NewRGBA(image.Rect(0, 0, 50, 50)))
	if _, _, _, ok := Load(src, ListSide); ok {
		t.Fatal("kept without a folder")
	}
}

func BenchmarkShrinkScreenshot(b *testing.B) {
	src := image.NewNRGBA(image.Rect(0, 0, 3024, 1964))
	for i := range src.Pix {
		src.Pix[i] = byte(i)
	}
	b.ResetTimer()
	for range b.N {
		Shrink(src, ListSide)
	}
}
