package appicon

import (
	"bytes"
	"image"
	"image/png"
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
	Add(l, "long", append(icon(t, 8), make([]byte, maxBytes)...))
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
	asked := map[string]int{}
	c := &Collector{Layout: paths.Layout{Root: t.TempDir()}, Icon: func(app string) []byte {
		asked[app]++
		if app == "none" {
			return nil
		}
		return icon(t, 8)
	}}
	items := []model.Item{{SourceAppPath: model.Ptr("a")}, {SourceAppPath: model.Ptr("a")}, {SourceAppPath: model.Ptr("none")}, {}}
	c.Collect(items, time.Minute)
	c.Collect(items, time.Minute)
	if asked["a"] != 1 || asked["none"] != 1 || len(asked) != 2 || Read(c.Layout, "a") == nil {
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
