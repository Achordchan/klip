package app

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"runtime"
	"testing"
	"time"

	"klip/internal/appicon"
	"klip/internal/capture"
	"klip/internal/nastest"
	"klip/internal/paths"
)

// An item says on the other device where it was copied, and brings the icon
// of a program that device does not have.
func TestItemBringsItsDeviceAndIcon(t *testing.T) {
	srv := nastest.Start(t)
	ctx := context.Background()
	srv.Subscribe(ctx, "origin@example.com", "password1")
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	program := "/Applications/Tool.app"
	if runtime.GOOS == "windows" {
		program = `C:\Program Files\Tool\tool.exe`
	}
	device := func(name string, icons bool) (*App, *fakeClip) {
		clip := &fakeClip{}
		logf, stop := logUntilStopped(t)
		a, err := New(Config{
			Layout: paths.Layout{Root: t.TempDir()}, Clipboard: clip, ChangeSeq: clip.seq.Load,
			Interval: 5 * time.Millisecond, BaseURL: srv.URL, Logf: logf,
			Foreground: func() *capture.AppIdentity { return &capture.AppIdentity{Name: "tool", Path: program} },
			Device:     func() string { return name },
			AppIcon: func(path string) []byte {
				if icons && path == program {
					return icon.Bytes()
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if r := a.Account.SignIn(ctx, "origin@example.com", "password1"); !r.OK {
			t.Fatal(r)
		}
		a.Start()
		t.Cleanup(func() { stop(a) })
		waitFor(t, name+" synced", synced(a))
		return a, clip
	}
	a, clip := device("PC-ONE", true)
	b, _ := device("PC-TWO", false)
	time.Sleep(40 * time.Millisecond)
	clip.copy("from one")
	waitFor(t, "B has it", func() bool { return hasText(b, "from one") })
	it := b.History.Items()[0]
	if it.SourceDevice != "PC-ONE" || it.SourceOS != runtime.GOOS {
		t.Errorf("source on B: %q %q", it.SourceDevice, it.SourceOS)
	}
	if !bytes.Equal(appicon.Read(b.Layout, program), icon.Bytes()) {
		t.Error("the icon did not come along")
	}
	waitFor(t, "A idle", synced(a))
}
