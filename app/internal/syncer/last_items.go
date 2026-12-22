package syncer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"klip/internal/model"
)

// lastItems is the history as it was when this device and the server last
// agreed: the id of each item, with a mark of what it held, its note and pin,
// and how often it had been copied. It is what a three-way merge needs to tell
// an item the other device deleted (it was there, and is not changed here)
// from one this device added.
//
// Fingerprint ties it to the checkpoint in the settings: a file of another
// checkpoint is not used, and the merge then keeps everything of both sides.
type lastItems struct {
	Fingerprint string              `json:"fingerprint"`
	Items       map[string]lastItem `json:"items"`
	// Version ties the items to a checkpoint that waits for an upload
	// (pendingUploadFingerprint) instead: its remote version. After a merge
	// they are the server's items that were merged.
	Version string `json:"version,omitempty"`
	// Unsure says that an upload since then may have arrived. The items still
	// tell what was deleted and edited, but not how often each side has copied
	// one.
	Unsure bool `json:"unsure,omitempty"`
	// First says that the merge that waits is that of a first sync, which the
	// limits must not cut.
	First bool `json:"first,omitempty"`
}

type lastItem struct {
	Mark   string  `json:"mark"`
	Count  int32   `json:"count"`
	Note   *string `json:"note,omitempty"`
	Pinned bool    `json:"pinned,omitempty"`
	// Key finds the item by its content (MergeKey), for one that has another
	// id here.
	Key string `json:"key,omitempty"`
}

func lastItemsOf(fp string, items []model.Item) lastItems {
	last := lastItems{Fingerprint: fp, Items: make(map[string]lastItem, len(items))}
	for _, it := range items {
		last.Items[strings.ToLower(it.ID)] = lastItem{itemMark(it), max(1, it.CopyCount), it.Note, it.Pinned, MergeKey(it)}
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
// out: each device has its own for the same files. What a merge fills in
// (mergeDuplicate, countOfBoth) is no change either.
func itemMark(it model.Item) string {
	it.ID = strings.ToLower(it.ID)
	it.FilePaths = nil
	if it.FirstCapturedAt == nil {
		it.FirstCapturedAt = &it.CapturedAt
	}
	it.CopyCount = max(1, it.CopyCount)
	if strings.TrimSpace(model.Str(it.Note)) == "" {
		it.Note = nil
	}
	return fingerprint([]model.Item{it}, false)[:16]
}

func (s *Syncer) lastItemsPath() string {
	return filepath.Join(s.cfg.Layout.Root, "sync", "last-items.json")
}

// rememberItems writes down the history the checkpoint fp is of: the one
// noted for it, else the current one. A history that is not it is not used:
// nothing is written, and the file that is there no longer matches the
// checkpoint. The same goes for a failed write, so it is not an error of the
// sync.
func (s *Syncer) rememberItems(fp string) {
	if fp == "" || s.cfg.History == nil || strings.TrimSpace(s.cfg.Layout.Root) == "" {
		return
	}
	if old, ok := s.readLastItems(); ok && old.Fingerprint == fp {
		return
	}
	last, ok := s.notedItems(fp)
	if !ok {
		items := s.cfg.History.Items()
		if Fingerprint(items) != fp {
			return
		}
		last = lastItemsOf(fp, items)
	}
	_ = s.writeLastItems(last)
}

// uploadUnsure keeps the items of the checkpoint in st, which is about to be
// replaced because the upload of the snapshot sha may have arrived. After an
// error it must not be: the items would be lost.
func (s *Syncer) uploadUnsure(st model.Settings, sha string) error {
	if items, _ := s.agreedItems(st); items == nil {
		return nil
	}
	if last, ok := s.readLastItems(); ok {
		last.Version, last.Unsure = strings.TrimSpace(sha), true
		return s.writeLastItems(last)
	}
	return nil
}

// mergedItems is what was merged from the server, for the record of a merge.
func mergedItems(remote []model.Item, first bool) *lastItems {
	last := lastItemsOf("", remote)
	last.First = first
	return &last
}

// rememberMerged writes down the server's items of the merge p, which waits
// for its upload with the checkpoint version. Without them the file that is
// there must not be taken for theirs. After an error the record of the merge
// has to stay: nothing else has them.
func (s *Syncer) rememberMerged(p pendingMergeState, version string) error {
	if p.Fingerprint != pendingUploadFingerprint {
		return nil
	}
	if p.Remote == nil || strings.TrimSpace(version) == "" {
		if err := os.Remove(s.lastItemsPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	last := *p.Remote
	last.Version = strings.TrimSpace(version)
	return s.writeLastItems(last)
}

func (s *Syncer) writeLastItems(last lastItems) error {
	b, err := json.Marshal(last)
	if err != nil {
		return err
	}
	return writeWhole(s.lastItemsPath(), string(b))
}

// AdoptCheckpoint is for the start of the program, before anything is copied:
// version 1.0.16 and older leave a checkpoint without its items, and while the
// history is still the one it is of they can be written down.
//
// When it has changed since, they are lost: the first merge then keeps
// everything of both sides, so that something deleted meanwhile may come back
// once, but nothing is lost.
func (s *Syncer) AdoptCheckpoint() {
	s.workflow.Lock()
	defer s.workflow.Unlock()
	s.rememberItems(strings.TrimSpace(model.Str(s.settings().SyncLastLocalFingerprint)))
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
// known. counts says that the copies either side has made since are its own:
// not when an upload may have carried those of this side over (Unsure).
func (s *Syncer) agreedItems(st model.Settings) (items map[string]lastItem, counts bool) {
	last, ok := s.agreedOf(st)
	if !ok {
		return nil, false
	}
	return last.Items, !last.Unsure
}

func (s *Syncer) agreedOf(st model.Settings) (lastItems, bool) {
	fp := strings.TrimSpace(model.Str(st.SyncLastLocalFingerprint))
	last, ok := s.readLastItems()
	switch {
	case !ok || fp == "":
		return lastItems{}, false
	case last.Fingerprint == fp:
		last.Unsure, last.First = false, false
		return last, true
	case fp == pendingUploadFingerprint && last.Version != "" && last.Version == strings.TrimSpace(model.Str(st.SyncLastRemoteVersion)):
		return last, true
	}
	return lastItems{}, false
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

// settleEdits gives an item both sides have the note and the pin that one of
// them changed since agreed, on both, so that the merge does not take the
// other side's old ones. Where both changed the note the rule of the merge
// holds. An item that got another id on the other device (its copy of the same
// content) is found by its content when byContent is set, and so is what it was
// at the last sync: after a merge that was not uploaded (rememberMerged) that
// has the server's ids.
func settleEdits(theirs, ours []model.Item, agreed map[string]lastItem, byContent bool) (t, o []model.Item) {
	if len(agreed) == 0 {
		return theirs, ours
	}
	t, o = append([]model.Item(nil), theirs...), append([]model.Item(nil), ours...)
	ids, keys := map[string]int{}, map[string]int{}
	for i, it := range t {
		ids[strings.ToLower(it.ID)] = i
		if k := MergeKey(it); k != "" {
			keys[k] = i
		}
	}
	wasOf := map[string]*lastItem{} // by content; nil when several had it
	if byContent {
		for _, was := range agreed {
			if _, twice := wasOf[was.Key]; twice {
				wasOf[was.Key] = nil
			} else if was.Key != "" {
				wasOf[was.Key] = &was
			}
		}
	}
	for i := range o {
		j, ok := ids[strings.ToLower(o[i].ID)]
		if !ok && byContent {
			j, ok = keys[MergeKey(o[i])]
		}
		if !ok {
			continue
		}
		was, ok := agreed[strings.ToLower(o[i].ID)]
		if !ok {
			was, ok = agreed[strings.ToLower(t[j].ID)]
		}
		if !ok {
			p := wasOf[MergeKey(o[i])]
			if p == nil {
				continue
			}
			was = *p
		}
		switch {
		case sameNote(o[i].Note, was.Note):
			o[i].Note = t[j].Note
		case sameNote(t[j].Note, was.Note):
			t[j].Note = o[i].Note
		}
		if o[i].Pinned == was.Pinned {
			o[i].Pinned = t[j].Pinned
		} else {
			t[j].Pinned = o[i].Pinned
		}
	}
	return t, o
}

// hasCheckpoint says that this device has synced with the account before: a
// merge then is of two histories that share a past.
func hasCheckpoint(s model.Settings) bool {
	return strings.TrimSpace(model.Str(s.SyncLastLocalFingerprint)) != "" && strings.TrimSpace(model.Str(s.SyncLastRemoteVersion)) != ""
}
