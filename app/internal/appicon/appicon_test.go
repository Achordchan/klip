package appicon

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"runtime"
	"testing"
	"time"

	"klip/internal/model"
	"klip/internal/paths"
)

func icon(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestOnlySmallPicturesAreKept(t *testing.T) {
	l := paths.Layout{Root: t.TempDir()}
	Add(l, "text", []byte("not a picture"))
	Add(l, "large", icon(t, maxSide+1))
	Add(l, "long", append(icon(t, 8), make([]byte, MaxBytes)...))
	Add(l, "", icon(t, 8))
	for _, app := range []string{"text", "large", "long", ""} {
		if Read(l, app) != nil {
			t.Errorf("%q was kept", app)
		}
	}
	first := icon(t, 8)
	Add(l, "../../app", first)
	Add(l, "../../app", icon(t, 16))
	if !bytes.Equal(Read(l, "../../app"), first) {
		t.Error("the first icon stays")
	}
}

func TestCollectAsksOnceAndDoesNotWaitForASlowDrive(t *testing.T) {
	root := "/Applications/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	one, none := root+"a", root+"none"
	asked := map[string]int{}
	c := &Collector{Layout: paths.Layout{Root: t.TempDir()}, Icon: func(app string) []byte {
		asked[app]++
		if app == none {
			return nil
		}
		return icon(t, 8)
	}}
	items := []model.Item{{SourceAppPath: &one}, {SourceAppPath: &one}, {SourceAppPath: &none}, {}}
	c.Collect(items, time.Minute)
	c.Collect(items, time.Minute)
	if asked[one] != 1 || asked[none] != 1 || len(asked) != 2 || Read(c.Layout, one) == nil {
		t.Fatalf("asked %v", asked)
	}

	release := make(chan struct{})
	slow := &Collector{Layout: paths.Layout{Root: t.TempDir()}, Icon: func(string) []byte { <-release; return nil }}
	defer close(release)
	began := time.Now()
	slow.Collect(items, 10*time.Millisecond)
	slow.Collect(items, time.Minute) // the first is still at it
	if time.Since(began) > 10*time.Second {
		t.Fatal("waited")
	}
}

func TestCutIconIsRefusedAndReplaced(t *testing.T) {
	l := paths.Layout{Root: t.TempDir()}
	good := icon(t, 64)
	cut := good[:len(good)-20]
	Add(l, "app", cut)
	if Read(l, "app") != nil {
		t.Fatal("a cut icon was kept")
	}
	if err := os.MkdirAll(l.Icons(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file(l, "app"), cut, 0o600); err != nil {
		t.Fatal(err)
	}
	Add(l, "app", good)
	if !bytes.Equal(Read(l, "app"), good) {
		t.Fatal("a cut icon stood in the way of a good one")
	}
}

func TestOnlyLocalProgramsAreLookedAt(t *testing.T) {
	for _, c := range []struct {
		app, goos string
		want      bool
	}{
		{`C:\Tool\tool.exe`, "windows", true},
		{`c:/Tool/tool.exe`, "windows", true},
		{`\\server\share\tool.exe`, "windows", false},
		{`//server/share/tool.exe`, "windows", false},
		{`\\?\UNC\server\share\tool.exe`, "windows", false},
		{`tool.exe`, "windows", false},
		{"/Applications/Safari.app", "darwin", true},
		{"/net/server/Tool.app", "darwin", false},
		{"/Applications/../Network/Servers/x.app", "darwin", false},
		{`C:\Tool\tool.exe`, "darwin", false},
	} {
		if got := local(c.app, c.goos); got != c.want {
			t.Errorf("%s on %s: %v", c.app, c.goos, got)
		}
	}
}

func TestIconsOfOtherDevicesAreNotLookedFor(t *testing.T) {
	path := "/Applications/A.app"
	if runtime.GOOS == "windows" {
		path = `C:\a.exe`
	}
	asked := 0
	c := &Collector{Layout: paths.Layout{Root: t.TempDir()}, Device: func() string { return "here" },
		Icon: func(string) []byte { asked++; return nil }}
	c.Collect([]model.Item{{SourceAppPath: &path, SourceDevice: "there", SourceOS: runtime.GOOS}}, time.Minute)
	if asked != 0 {
		t.Fatal("asked for a program of another device")
	}
	c.Collect([]model.Item{{SourceAppPath: &path, SourceDevice: "here", SourceOS: runtime.GOOS}}, time.Minute)
	if asked != 1 {
		t.Fatal("not asked for its own")
	}
}
