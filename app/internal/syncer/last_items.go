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
// agreed: the id of each item, with a mark of what it held and how often it
// had been copied. It is what a three-way merge needs to tell an item the other device deleted (it was
// there, and is not changed here) from one this device added.
//
// Fingerprint ties it to the checkpoint in the settings: a file of another
// checkpoint is not used, and the merge then keeps everything of both sides.
type lastItems struct {
	Fingerprint string              `json:"fingerprint"`
	Items       map[string]lastItem `json:"items"`
}

type lastItem struct {
	Mark  string `json:"mark"`
	Count int32  `json:"count"`
}

func lastItemsOf(fp string, items []model.Item) lastItems {
	last := lastItems{Fingerprint: fp, Items: make(map[string]lastItem, len(items))}
	for _, it := range items {
		last.Items[strings.ToLower(it.ID)] = lastItem{itemMark(it), max(1, it.CopyCount)}
	}
	return last
}

// noteItems keeps the history that fp is of for the checkpoint that may
// follow: by then the user may have copied something else.
func (s *Syncer) noteItems(last lastItems) {
	s.notedMu.Lock()
	defer s.notedMu.Unlock()
	s.noted = append(s.noted, last)
	if n := len(s.noted) - 4; n > 0 {
		s.noted = append([]lastItems(nil), s.noted[n:]...)
	}
}

func (s *Syncer) notedItems(fp string) (lastItems, bool) {
	s.notedMu.Lock()
	defer s.notedMu.Unlock()
	for _, last := range s.noted {
		if last.Fingerprint == fp {
			return last, true
		}
	}
	return lastItems{}, false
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

// rememberItems writes down the history the checkpoint fp is of: the one
// noted for it, else the current one. A history that is not it is not used: nothing is
// written, and the file
// that is there no longer matches the checkpoint. The same goes for a failed
// write, so it is not an error of the sync.
func (s *Syncer) rememberItems(fp string) {
	if s.cfg.History == nil || strings.TrimSpace(s.cfg.Layout.Root) == "" {
		return
	}
	last, ok := s.notedItems(fp)
	if !ok {
		items := s.cfg.History.Items()
		if fp == "" || Fingerprint(items) != fp {
			return
		}
		last = lastItemsOf(fp, items)
	}
	if old, ok := s.readLastItems(); ok && old.Fingerprint == fp {
		return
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
func (s *Syncer) agreedItems(st model.Settings) map[string]lastItem {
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
func withoutGone(items, other []model.Item, agreed map[string]lastItem) []model.Item {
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
		if was, ok := agreed[id]; ok && !has[id] && was.Mark == itemMark(it) {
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
