// Package appicon keeps small pictures of the programs items were copied
// from, so that an item can show its program's icon on a device that does not
// have the program. They are named by the path of the program and travel in
// the snapshot.
package appicon

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"klip/internal/durable"
	"klip/internal/model"
	"klip/internal/paths"
)

const (
	// MaxBytes and maxSide bound one icon, MaxCount those of a snapshot: what
	// comes from another device is not taken as it is.
	MaxBytes = 64 << 10
	maxSide  = 256
	MaxCount = 400
	// unused is how long an icon stays that no item refers to.
	unused = 30 * 24 * time.Hour
)

func file(l paths.Layout, app string) string {
	sum := sha256.Sum256([]byte(app))
	return filepath.Join(l.Icons(), hex.EncodeToString(sum[:])+".png")
}

// Read is the icon kept for the program at app, nil when there is none.
func Read(l paths.Layout, app string) []byte {
	if strings.TrimSpace(app) == "" {
		return nil
	}
	b, err := os.ReadFile(file(l, app))
	if err != nil || !valid(b) {
		return nil
	}
	return b
}

// Add keeps an icon, unless there is one or it is not a small PNG.
func Add(l paths.Layout, app string, b []byte) {
	if strings.TrimSpace(app) == "" || !valid(b) || Read(l, app) != nil {
		return
	}
	if os.MkdirAll(l.Icons(), 0o700) != nil {
		return
	}
	f, err := os.CreateTemp(l.Icons(), "tmp-*")
	if err != nil {
		return
	}
	_, werr := f.Write(b)
	cerr := f.Close()
	if werr != nil || cerr != nil || durable.Rename(f.Name(), file(l, app)) != nil {
		_ = os.Remove(f.Name())
	}
}

func valid(b []byte) bool {
	if len(b) == 0 || len(b) > MaxBytes {
		return false
	}
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > maxSide || c.Height > maxSide {
		return false
	}
	// The head may be right and the rest cut off: what is kept is not
	// replaced later, so it must be whole.
	_, err = png.Decode(bytes.NewReader(b))
	return err == nil
}

// Apps are the paths of the programs of items, each once, newest item first.
func Apps(items []model.Item) []string {
	var out []string
	seen := map[string]bool{}
	for _, it := range items {
		app := model.Str(it.SourceAppPath)
		if strings.TrimSpace(app) == "" || seen[app] {
			continue
		}
		seen[app] = true
		if out = append(out, app); len(out) == MaxCount {
			break
		}
	}
	return out
}

// Local says that looking at app stays on this computer. The path may come
// from another device: one of a network share would make Windows (or the
// automounter of macOS) sign in to whatever server it names.
func Local(app string) bool { return local(app, runtime.GOOS) }

func local(app, goos string) bool {
	if goos == "windows" {
		return len(app) > 3 && app[1] == ':' && (app[2] == '\\' || app[2] == '/') &&
			(app[0]|0x20) >= 'a' && (app[0]|0x20) <= 'z'
	}
	p := strings.ToLower(path.Clean(app)) // the disk of a Mac ignores case
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "/net/") && !strings.HasPrefix(p, "/network/") &&
		!strings.HasPrefix(p, "/system/volumes/data/net/") && !strings.HasPrefix(p, "/system/volumes/data/network/")
}

// Collector gets the icons of the programs on this device.
type Collector struct {
	Layout paths.Layout
	// Icon is the icon of a program on this device as a PNG, nil when there
	// is none.
	Icon func(app string) []byte
	// Device is the name of this computer: the icons of what was copied on
	// another one come with the snapshot. nil takes all items for its own.
	Device func() string

	mu   sync.Mutex
	busy bool
	none map[string]bool // asked for in this run, and there was none
}

// Collect gets the icons still missing for items and waits for that, but not
// longer than wait: a program on a slow network drive goes with a later sync.
func (c *Collector) Collect(items []model.Item, wait time.Duration) {
	c.mu.Lock()
	if c.busy || c.Icon == nil {
		c.mu.Unlock()
		return
	}
	c.busy = true
	c.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		used := map[string]bool{}
		for _, app := range Apps(items) {
			used[filepath.Base(file(c.Layout, app))] = true
		}
		for _, app := range Apps(c.own(items)) {
			if Local(app) && !c.none[app] && Read(c.Layout, app) == nil {
				if b := c.Icon(app); valid(b) {
					Add(c.Layout, app, b)
				} else {
					if c.none == nil {
						c.none = map[string]bool{}
					}
					c.none[app] = true
				}
			}
		}
		c.tidy(used)
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()
	select {
	case <-done:
	case <-time.After(wait):
	}
}

// own are the items copied on this computer, and those that do not say where.
func (c *Collector) own(items []model.Item) []model.Item {
	if c.Device == nil {
		return items
	}
	name := c.Device()
	var out []model.Item
	for _, it := range items {
		if (it.SourceDevice == "" && it.SourceOS == "") || (it.SourceDevice == name && it.SourceOS == runtime.GOOS) {
			out = append(out, it)
		}
	}
	return out
}

func (c *Collector) tidy(used map[string]bool) {
	entries, err := os.ReadDir(c.Layout.Icons())
	if err != nil {
		return
	}
	for _, e := range entries {
		if used[e.Name()] {
			continue
		}
		if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > unused {
			_ = os.Remove(filepath.Join(c.Layout.Icons(), e.Name()))
		}
	}
}
