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
	// Account and SHA name the snapshot on the server that has the items, for
	// those of a checkpoint. The history alone does not: another account may
	// have had the same.
	Account string `json:"account,omitempty"`
	SHA     string `json:"sha256,omitempty"`
}

type lastItem struct {
	Mark   string  `json:"mark"`
	Count  int32   `json:"count"`
	Note   *string `json:"note,omitempty"`
	Pinned bool    `json:"pinned,omitempty"`
	// As is the id the item has here, when a merge that waits for its upload
	// kept that of the local copy of the same content. An item that only has
	// the same content is another one: copied again after a deletion.
	As string `json:"as,omitempty"`
}

func lastItemsOf(fp string, items []model.Item) lastItems {
	last := lastItems{Fingerprint: fp, Items: make(map[string]lastItem, len(items))}
	for _, it := range items {
		last.Items[strings.ToLower(it.ID)] = lastItem{Mark: itemMark(it), Count: max(1, it.CopyCount), Note: it.Note, Pinned: it.Pinned}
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
// checkpoint.
//
// It comes before the checkpoint, which waits when the write fails: what goes
// once that is saved (pending-merge.json, upload-intent.json) may be the only
// other place that tells the items.
//
// sha is the snapshot of account that has them ("" when it is not known).
func (s *Syncer) rememberItems(fp, account, sha string) error {
	if fp == "" || s.cfg.History == nil || strings.TrimSpace(s.cfg.Layout.Root) == "" {
		return nil
	}
	last, ok, _ := s.readLastItems()
	ok = ok && last.Fingerprint == fp
	if ok && (sha == "" || (last.SHA == sha && last.Account == account)) {
		return nil
	}
	if !ok {
		last, ok = s.notedItems(fp)
	}
	if !ok {
		items := s.cfg.History.Items()
		if Fingerprint(items) != fp {
			return nil
		}
		last = lastItemsOf(fp, items)
	}
	last.Account, last.SHA = account, sha
	return s.writeLastItems(last)
}

// uploadUnsure keeps the items of the checkpoint in st, which is about to be
// replaced because the upload v may have arrived. After an error it must not
// be: the items would be lost. arrived says that it is known to have.
func (s *Syncer) uploadUnsure(st model.Settings, v uploadIntent) (arrived bool, err error) {
	last, ok, err := s.readLastItems()
	if err != nil || !ok {
		return false, err
	}
	of, known := last.of(st)
	// The upload is known to have arrived when its own items were written down
	// for a checkpoint that could not be saved then.
	arrived = !known && v.SHA != "" && last.Fingerprint == v.Fingerprint &&
		strings.EqualFold(last.SHA, v.SHA) && strings.EqualFold(last.Account, v.Account)
	if !known && !arrived {
		return false, nil
	}
	if known {
		last = of
	}
	last.Version, last.Unsure = strings.TrimSpace(v.SHA), !arrived
	return arrived, s.writeLastItems(last)
}

// mergedItems is what was merged from the server, for the record of a merge.
func mergedItems(remote []model.Item, first bool) *lastItems {
	last := lastItemsOf("", remote)
	last.First = first
	return &last
}

// setAs tells which of the merged items hold the ones of last that are not
// there under their own id. theirs is what went into the merge from the
// server, and was the items of the sync before it: one that is unchanged since
// may be left out of theirs because it is already held.
func (last *lastItems) setAs(theirs, merged []model.Item, was map[string]lastItem) {
	ids, keys := make(map[string]bool, len(merged)), make(map[string]string, len(merged))
	for _, it := range merged {
		id := strings.ToLower(it.ID)
		ids[id] = true
		if k := MergeKey(it); k != "" {
			keys[k] = id
		}
	}
	set := func(id, as string) {
		if it, ok := last.Items[id]; ok && !ids[id] && it.As == "" && ids[as] {
			it.As = as
			last.Items[id] = it
		}
	}
	for id, it := range was {
		set(id, it.As)
	}
	for _, it := range theirs {
		set(strings.ToLower(it.ID), keys[MergeKey(it)])
	}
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
	_ = s.rememberItems(strings.TrimSpace(model.Str(s.settings().SyncLastLocalFingerprint)), "", "")
}

// readLastItems says whether there is a file of items (one that is cut or not
// of this format is none). That it could not be read is an error: it may be
// there.
func (s *Syncer) readLastItems() (lastItems, bool, error) {
	b, err := os.ReadFile(s.lastItemsPath())
	if os.IsNotExist(err) {
		return lastItems{}, false, nil
	}
	if err != nil {
		return lastItems{}, false, err
	}
	var last lastItems
	if json.Unmarshal(b, &last) != nil {
		return lastItems{}, false, nil
	}
	return last, true, nil
}

// agreedOf is the items of the checkpoint in st, and whether they are known.
// The copies either side has made since are its own unless they are Unsure:
// an upload may have carried those of this side over.
func (s *Syncer) agreedOf(st model.Settings) (lastItems, bool, error) {
	last, ok, err := s.readLastItems()
	if err != nil || !ok {
		return lastItems{}, false, err
	}
	last, ok = last.of(st)
	return last, ok, nil
}

// of is last as the items of the checkpoint in st, if it is of that one.
func (last lastItems) of(st model.Settings) (lastItems, bool) {
	fp := strings.TrimSpace(model.Str(st.SyncLastLocalFingerprint))
	switch {
	case fp == "" || last.Items == nil:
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
// content) is found by its content when byContent is set.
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
	held := map[string]lastItem{} // by the id here
	for _, was := range agreed {
		if was.As != "" {
			held[was.As] = was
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
			was, ok = held[strings.ToLower(o[i].ID)]
		}
		if !ok {
			continue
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
