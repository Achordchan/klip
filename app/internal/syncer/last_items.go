package syncer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"klip/internal/durable"
	"klip/internal/model"
)

// lastItems is the history as it was when this device and the server last
// agreed: the id of each item, with a mark of what it held. It is what a
// three-way merge needs to tell an item the other device deleted (it was
// there, and is not changed here) from one this device added.
//
// Fingerprint ties it to the checkpoint in the settings: a file of another
// checkpoint is not used, and the merge then keeps everything of both sides.
type lastItems struct {
	Fingerprint string            `json:"fingerprint"`
	Items       map[string]string `json:"items"`
}

// itemMark tells whether an item changed. The paths of a file item are left
// out: each device has its own for the same files.
func itemMark(it model.Item) string {
	it.ID = strings.ToLower(it.ID)
	it.FilePaths = nil
	return fingerprint([]model.Item{it}, false)[:16]
}

func (s *Syncer) lastItemsPath() string {
	return filepath.Join(s.cfg.Layout.Root, "sync", "last-items.json")
}

// rememberItems writes down the history the checkpoint fp is of. A history
// that has changed since is not it: then nothing is written, and the file
// that is there no longer matches the checkpoint. The same goes for a failed
// write, so it is not an error of the sync.
func (s *Syncer) rememberItems(fp string) {
	if s.cfg.History == nil || strings.TrimSpace(s.cfg.Layout.Root) == "" {
		return
	}
	items := s.cfg.History.Items()
	if fp == "" || Fingerprint(items) != fp {
		return
	}
	if old, ok := s.readLastItems(); ok && old.Fingerprint == fp {
		return
	}
	last := lastItems{Fingerprint: fp, Items: make(map[string]string, len(items))}
	for _, it := range items {
		last.Items[strings.ToLower(it.ID)] = itemMark(it)
	}
	b, err := json.Marshal(last)
	if err != nil {
		return
	}
	path := s.lastItemsPath()
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) != nil || durable.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
	}
}

func (s *Syncer) readLastItems() (lastItems, bool) {
	var last lastItems
	b, err := os.ReadFile(s.lastItemsPath())
	if err != nil || json.Unmarshal(b, &last) != nil {
		return lastItems{}, false
	}
	return last, true
}

// agreedItems is the items of the checkpoint in st, nil when they are not
// known.
func (s *Syncer) agreedItems(st model.Settings) map[string]string {
	fp := strings.TrimSpace(model.Str(st.SyncLastLocalFingerprint))
	last, ok := s.readLastItems()
	if !ok || fp == "" || last.Fingerprint != fp {
		return nil
	}
	return last.Items
}

// withoutGone leaves out of items the ones the other side no longer has
// though both had them at the last sync, unless they were changed here since:
// they were deleted there (or fell out of the limits).
func withoutGone(items, other []model.Item, agreed map[string]string) []model.Item {
	if len(agreed) == 0 {
		return items
	}
	has := make(map[string]bool, len(other))
	for _, it := range other {
		has[strings.ToLower(it.ID)] = true
	}
	out := make([]model.Item, 0, len(items))
	for _, it := range items {
		id := strings.ToLower(it.ID)
		if mark, ok := agreed[id]; ok && !has[id] && mark == itemMark(it) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// hasCheckpoint says that this device has synced with the account before: a
// merge then is of two histories that share a past.
func hasCheckpoint(s model.Settings) bool {
	return strings.TrimSpace(model.Str(s.SyncLastLocalFingerprint)) != "" && strings.TrimSpace(model.Str(s.SyncLastRemoteVersion)) != ""
}
