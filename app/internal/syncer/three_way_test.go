package syncer_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"klip/internal/model"
	"klip/internal/nastest"
	"klip/internal/syncclient"
	"klip/internal/syncer"
)

func twoDevices(t *testing.T) (context.Context, *device, *device, time.Time) {
	t.Helper()
	srv := nastest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	tok := srv.Subscribe(ctx, "threeway@example.com", "password1")
	second, err := syncclient.New(srv.URL).Login(ctx, "threeway@example.com", "password1")
	if err != nil {
		t.Fatal(err)
	}
	return ctx, newDevice(t, srv, "A", tok), newDevice(t, srv, "B", second), time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
}

func (d *device) copyAgain(text string, at time.Time) {
	d.hist.mu.Lock()
	defer d.hist.mu.Unlock()
	for i := range d.hist.items {
		if model.Str(d.hist.items[i].Text) == text {
			d.hist.items[i].CopyCount++
			d.hist.items[i].CapturedAt = tm(at)
		}
	}
}

func (d *device) count(text string) int32 {
	for _, it := range d.hist.Items() {
		if model.Str(it.Text) == text {
			return it.CopyCount
		}
	}
	return 0
}

// The copies made on both sides since the last sync add up; those of before
// are not counted twice.
func TestCopiesOfBothSidesAddUp(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	shared := textItem(guid(1), "shared", base, "h-shared")
	shared.CopyCount = 3
	a.hist.items = []model.Item{shared}
	a.run(ctx)
	b.run(ctx)

	a.copyAgain("shared", base.Add(time.Minute))
	a.hist.add(textItem(guid(2), "same text", base.Add(2*time.Minute), "h-same"))
	b.copyAgain("shared", base.Add(3*time.Minute))
	b.copyAgain("shared", base.Add(4*time.Minute))
	b.hist.add(textItem(guid(3), "same text", base.Add(5*time.Minute), "h-same"))
	a.run(ctx)
	if res := b.run(ctx); res.Decision.Reason != "both_changed_merge" {
		t.Fatalf("%+v", res.Decision)
	}
	a.run(ctx)
	for _, d := range []*device{a, b} {
		if d.count("shared") != 6 || d.count("same text") != 2 || len(d.hist.Items()) != 2 {
			t.Errorf("%s: shared %d, same text %d, %v", d.name, d.count("shared"), d.count("same text"), d.texts())
		}
	}
}

// A history that was emptied here is a change like another: what the other
// device added comes, what went here does not come back.
func TestEmptiedHistoryIsMerged(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "old", base, "h-old")}
	a.run(ctx)
	b.run(ctx)
	b.hist.drop("old")
	a.hist.add(textItem(guid(2), "new from A", base.Add(time.Minute), "h-new"))
	a.run(ctx)
	if res := b.run(ctx); res.Decision.Reason != "both_changed_merge" {
		t.Fatalf("%+v", res.Decision)
	}
	a.run(ctx)
	for _, d := range []*device{a, b} {
		if got := d.texts(); !slices.Equal(got, []string{"new from A"}) {
			t.Errorf("%s has %v", d.name, got)
		}
	}
}

// What is copied while an upload runs does not cost the merge its basis: a
// deletion on the other device still counts.
func TestCopyDuringUploadKeepsTheBasis(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "one", base, "h-1"), textItem(guid(2), "two", base.Add(time.Minute), "h-2")}
	copied := false
	_, err := a.s.Run(ctx, func(p syncer.Progress) {
		if !copied && strings.HasPrefix(p.Code, "upload_snapshot") {
			copied = true
			a.hist.add(textItem(guid(3), "during", base.Add(2*time.Minute), "h-3"))
		}
	}, "test")
	if err != nil || !copied {
		t.Fatalf("err %v, copied %v", err, copied)
	}
	b.run(ctx)
	b.hist.drop("one")
	b.run(ctx)
	if res := a.run(ctx); res.Decision.Reason != "both_changed_merge" {
		t.Fatalf("%+v", res.Decision)
	}
	b.run(ctx)
	for _, d := range []*device{a, b} {
		if got := d.texts(); !slices.Equal(got, []string{"during", "two"}) {
			t.Errorf("%s has %v", d.name, got)
		}
	}
}

// A choice that was carried out, but whose Run ended before it was taken
// back, does not replace what changes later.
func TestSpentChoiceDoesNotReplace(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1")}
	a.run(ctx)
	b.run(ctx)
	b.s.ChooseFirstSync(syncclient.AccountID(model.Str(b.settings().AuthAccessToken)), syncer.FirstSyncUseLocal)
	a.hist.add(textItem(guid(2), "from A", base.Add(time.Minute), "h-2"))
	b.hist.add(textItem(guid(3), "from B", base.Add(2*time.Minute), "h-3"))
	a.run(ctx)
	if res := b.run(ctx); res.Decision.Direction != syncer.Merge {
		t.Fatalf("%+v", res.Decision)
	}
	if got := b.texts(); !slices.Equal(got, []string{"from B", "from A", "shared"}) {
		t.Errorf("B has %v", got)
	}
}

func (d *device) edit(text string, f func(*model.Item)) {
	d.hist.mu.Lock()
	defer d.hist.mu.Unlock()
	for i := range d.hist.items {
		if model.Str(d.hist.items[i].Text) == text {
			f(&d.hist.items[i])
		}
	}
}

// A note or a pin that only one side changed is that side's.
func TestEditsOfOneSideHold(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	for i, text := range []string{"changed", "cleared", "mine", "both"} {
		it := textItem(guid(i+1), text, base.Add(time.Duration(i)*time.Second), "h-"+text)
		it.Note, it.Pinned = model.Ptr("before"), true
		a.hist.items = append(a.hist.items, it)
	}
	a.run(ctx)
	b.run(ctx)
	a.edit("changed", func(it *model.Item) { it.Note, it.Pinned = model.Ptr("by A"), false })
	a.edit("cleared", func(it *model.Item) { it.Note = nil })
	a.edit("both", func(it *model.Item) { it.Note = model.Ptr("by A") })
	b.edit("mine", func(it *model.Item) { it.Note, it.Pinned = nil, false })
	b.edit("both", func(it *model.Item) { it.Note = model.Ptr("by B") })
	b.hist.add(textItem(guid(9), "new", base.Add(time.Minute), "h-new"))
	a.run(ctx)
	if res := b.run(ctx); res.Decision.Reason != "both_changed_merge" {
		t.Fatalf("%+v", res.Decision)
	}
	a.run(ctx)
	want := map[string]struct {
		note   string
		pinned bool
	}{"changed": {"by A", false}, "cleared": {"", true}, "mine": {"", false}, "both": {"by B", true}, "new": {"", false}}
	for _, d := range []*device{a, b} {
		if len(d.hist.Items()) != len(want) {
			t.Errorf("%s has %v", d.name, d.texts())
		}
		for _, it := range d.hist.Items() {
			if w := want[model.Str(it.Text)]; model.Str(it.Note) != w.note || it.Pinned != w.pinned {
				t.Errorf("%s: %q has note %q, pinned %v", d.name, model.Str(it.Text), model.Str(it.Note), it.Pinned)
			}
		}
	}
}

// Version 1.0.16 leaves a checkpoint without its items.
func TestCheckpointOfAnOlderVersion(t *testing.T) {
	for _, adopted := range []bool{true, false} {
		ctx, a, b, base := twoDevices(t)
		a.hist.items = []model.Item{textItem(guid(1), "old", base, "h-old"), textItem(guid(2), "stays", base.Add(time.Second), "h-stays")}
		a.run(ctx)
		b.run(ctx)
		if err := os.Remove(filepath.Join(b.layout.Root, "sync", "last-items.json")); err != nil {
			t.Fatal(err)
		}
		b.start()
		if adopted {
			b.s.AdoptCheckpoint() // the program starts, before anything is copied
		}
		a.hist.drop("old")
		b.hist.add(textItem(guid(3), "from B", base.Add(time.Minute), "h-b"))
		if !adopted {
			b.s.AdoptCheckpoint() // too late
		}
		a.run(ctx)
		b.run(ctx)
		want := []string{"from B", "stays"}
		if !adopted {
			want = append(want, "old") // unknown: kept, not lost
		}
		if got := b.texts(); !slices.Equal(got, want) {
			t.Errorf("adopted %v: B has %v", adopted, got)
		}
	}
}

// Who chose the cloud's history does not get the local one uploaded because
// the cloud's went away.
func TestChosenCloudThatIsGone(t *testing.T) {
	ctx, a, _, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "local", base, "h-1")}
	a.s.ChooseFirstSync(syncclient.AccountID(model.Str(a.settings().AuthAccessToken)), syncer.FirstSyncUseCloud)
	if _, err := a.s.Run(ctx, nil, "test"); !errors.Is(err, syncer.ErrCloudGone) {
		t.Fatalf("err %v", err)
	}
	if _, err := a.s.ManifestInfo(ctx); !syncclient.IsStatus(err, 404) {
		t.Fatalf("something was uploaded: %v", err)
	}
	if got := a.texts(); !slices.Equal(got, []string{"local"}) {
		t.Fatalf("A has %v", got)
	}
}

// The other way round: the local history that was to replace the cloud's is
// gone.
func TestChosenLocalThatIsGone(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "cloud", base, "h-1")}
	a.run(ctx)
	b.s.ChooseFirstSync(syncclient.AccountID(model.Str(b.settings().AuthAccessToken)), syncer.FirstSyncUseLocal)
	if _, err := b.s.Run(ctx, nil, "test"); !errors.Is(err, syncer.ErrLocalGone) {
		t.Fatalf("err %v", err)
	}
	if len(b.hist.Items()) != 0 {
		t.Fatalf("B has %v", b.texts())
	}
	if res := a.run(ctx); res.Decision.Direction != syncer.None {
		t.Fatalf("the cloud was changed: %+v", res.Decision)
	}
}

// An item without the time of its first copy gets one in a merge. That is not
// an edit that keeps it from being deleted.
func TestFilledInFirstTimeIsNoEdit(t *testing.T) {
	srv := nastest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	tok := srv.Subscribe(ctx, "three@example.com", "password1")
	var ds []*device
	for i := range 3 {
		if i > 0 {
			var err error
			if tok, err = syncclient.New(srv.URL).Login(ctx, "three@example.com", "password1"); err != nil {
				t.Fatal(err)
			}
		}
		ds = append(ds, newDevice(t, srv, string(rune('A'+i)), tok))
	}
	a, b, c := ds[0], ds[1], ds[2]
	a.hist.items = []model.Item{textItem(guid(1), "old", base, "h-old")}
	a.run(ctx)
	b.run(ctx)
	c.run(ctx)
	a.hist.add(textItem(guid(2), "from A", base.Add(time.Minute), "h-a"))
	b.hist.add(textItem(guid(3), "from B", base.Add(2*time.Minute), "h-b"))
	a.run(ctx)
	b.run(ctx) // merges
	c.hist.drop("old")
	c.run(ctx)
	if got := c.texts(); !slices.Equal(got, []string{"from B", "from A"}) {
		t.Errorf("C has %v", got)
	}
}

// Copies made on both sides add up too when the one here is made while the
// other's is being downloaded.
func TestCopyDuringDownloadAddsUp(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1")}
	a.run(ctx)
	b.run(ctx)
	a.copyAgain("shared", base.Add(time.Minute))
	a.run(ctx)
	copied := false
	_, err := b.s.Run(ctx, func(p syncer.Progress) {
		if !copied && p.Code == "download_snapshot" {
			copied = true
			b.copyAgain("shared", base.Add(2*time.Minute))
		}
	}, "test")
	if err != nil || !copied {
		t.Fatalf("err %v, copied %v", err, copied)
	}
	a.run(ctx)
	if a.count("shared") != 3 || b.count("shared") != 3 {
		t.Errorf("A counts %d, B %d", a.count("shared"), b.count("shared"))
	}
}

// Everyday merges keep a few backups, and those of the first sync stay.
func TestBackupsOfMergesAreLimited(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "first", base, "h-1")}
	b.hist.items = []model.Item{textItem(guid(2), "own", base, "h-2")}
	a.run(ctx)
	b.run(ctx) // the first sync, a merge
	a.run(ctx)
	for i := range 5 {
		at := base.Add(time.Duration(i+1) * time.Minute)
		a.hist.add(textItem(guid(10+i), "a"+guid(i), at, "h-a"+guid(i)))
		b.hist.add(textItem(guid(20+i), "b"+guid(i), at, "h-b"+guid(i)))
		a.run(ctx)
		if res := b.run(ctx); res.Decision.Reason != "both_changed_merge" {
			t.Fatalf("%+v", res.Decision)
		}
		a.run(ctx)
	}
	for kind, want := range map[string]int{"pre-merge": 1, "pre-sync-merge": 3} {
		if m, _ := filepath.Glob(filepath.Join(b.layout.Root, "sync", "backups", kind+"-*.sqlite")); len(m) != want {
			t.Errorf("%s: %d backups, want %d", kind, len(m), want)
		}
	}
}

// While the new account is not bound the history stays marked as another's.
func TestOtherAccountMarkOutlivesAFailedBinding(t *testing.T) {
	ctx, a, _, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "of another", base, "h-1")}
	mark := filepath.Join(a.layout.Root, "sync", "other-account")
	bound := filepath.Join(a.layout.Root, "sync", "account")
	if err := os.MkdirAll(filepath.Dir(mark), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mark, []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.s.ChooseFirstSync(syncclient.AccountID(model.Str(a.settings().AuthAccessToken)), syncer.FirstSyncMerge)
	_, err := a.s.Run(ctx, func(p syncer.Progress) {
		if p.Code == "upload_snapshot" { // a folder in its place: it cannot be written
			_ = os.Remove(bound)
			_ = os.MkdirAll(filepath.Join(bound, "x"), 0o700)
		}
	}, "test")
	if err == nil {
		t.Fatal("the binding was written")
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("the mark is gone: %v", err)
	}
	if err := os.RemoveAll(bound); err != nil {
		t.Fatal(err)
	}
	a.run(ctx)
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Fatalf("the mark is still there: %v", err)
	}
}

// The cloud's history that was chosen has been emptied by another device.
func TestChosenCloudThatWasEmptied(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "cloud", base, "h-1")}
	a.run(ctx)
	b.hist.items = []model.Item{textItem(guid(2), "local", base, "h-2")}
	b.s.ChooseFirstSync(syncclient.AccountID(model.Str(b.settings().AuthAccessToken)), syncer.FirstSyncUseCloud)
	a.hist.drop("cloud")
	a.run(ctx)
	if _, err := b.s.Run(ctx, nil, "test"); !errors.Is(err, syncer.ErrCloudGone) {
		t.Fatalf("err %v", err)
	}
	if got := b.texts(); !slices.Equal(got, []string{"local"}) {
		t.Fatalf("B has %v", got)
	}
}

// The local history that was chosen is emptied while the sync runs.
func TestChosenLocalEmptiedMeanwhile(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "cloud", base, "h-1")}
	a.run(ctx)
	b.hist.items = []model.Item{textItem(guid(2), "local", base, "h-2")}
	b.s.ChooseFirstSync(syncclient.AccountID(model.Str(b.settings().AuthAccessToken)), syncer.FirstSyncUseLocal)
	_, err := b.s.Run(ctx, func(p syncer.Progress) {
		if p.Code == "prepare_local" { // the cloud's is backed up by now
			b.hist.drop("local")
		}
	}, "test")
	if !errors.Is(err, syncer.ErrLocalGone) {
		t.Fatalf("err %v", err)
	}
	if res := a.run(ctx); res.Decision.Direction != syncer.None {
		t.Fatalf("the cloud was changed: %+v", res.Decision)
	}
}

// The counts of a history that is replaced do not come back with a copy made
// during the download; that copy itself counts.
func TestReplacedCountsStayReplaced(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	one, two := textItem(guid(1), "one", base, "h-1"), textItem(guid(2), "two", base, "h-2")
	one.CopyCount, two.CopyCount = 2, 2
	a.hist.items = []model.Item{one, two}
	a.run(ctx)
	one.CopyCount, two.CopyCount = 10, 10
	alone := textItem(guid(4), "only here", base, "h-4")
	alone.CopyCount = 10
	b.hist.items = []model.Item{one, two, alone}
	b.s.ChooseFirstSync(syncclient.AccountID(model.Str(b.settings().AuthAccessToken)), syncer.FirstSyncUseCloud)
	copied := false
	_, err := b.s.Run(ctx, func(p syncer.Progress) {
		if !copied && p.Code == "download_snapshot" {
			copied = true
			b.hist.add(textItem(guid(3), "during", base.Add(time.Minute), "h-3"))
			b.copyAgain("two", base.Add(2*time.Minute))
			b.copyAgain("only here", base.Add(3*time.Minute))
		}
	}, "test")
	if err != nil || !copied {
		t.Fatalf("err %v, copied %v", err, copied)
	}
	a.run(ctx)
	for _, d := range []*device{a, b} {
		if d.count("one") != 2 || d.count("two") != 3 || d.count("during") != 1 || d.count("only here") != 1 {
			t.Errorf("%s: %d, %d, %d, %d", d.name, d.count("one"), d.count("two"), d.count("during"), d.count("only here"))
		}
	}
}

// An upload that arrived, but whose answer was lost, is not counted again
// when another device has gone on from it, and what that one deleted stays
// deleted.
func TestLostAnswerIsNotCountedTwice(t *testing.T) {
	for _, mutation := range []bool{false, true} {
		ctx, a, b, base := twoDevices(t)
		a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1"), textItem(guid(2), "deleted by B", base, "h-2")}
		a.run(ctx)
		b.run(ctx)

		a.copyAgain("shared", base.Add(time.Minute))
		a.hist.add(textItem(guid(3), "new from A", base.Add(time.Minute), "h-3"))
		a.runLosingTheAnswer(ctx)

		b.run(ctx)
		b.copyAgain("shared", base.Add(2*time.Minute))
		b.hist.drop("deleted by B")
		b.run(ctx)
		if b.count("shared") != 3 {
			t.Fatalf("B counts %d: the lost upload did not arrive", b.count("shared"))
		}
		if mutation {
			if _, err := a.s.UploadAfterLocalMutation(ctx); err != nil {
				t.Fatal(err)
			}
		} else {
			a.run(ctx)
		}
		if a.count("shared") != 3 {
			t.Errorf("mutation %v: A counts %d", mutation, a.count("shared"))
		}
		if got := a.texts(); !slices.Equal(got, []string{"shared", "new from A"}) {
			t.Errorf("mutation %v: A has %v", mutation, got)
		}
	}
}

// A merge that was applied but could not be uploaded: what the other device
// deletes before the next try stays deleted, and the copies are counted once.
func TestMergeThatWasNotUploaded(t *testing.T) {
	for _, restart := range []bool{false, true} {
		for _, mutation := range []bool{false, true} {
			ctx, a, b, base := twoDevices(t)
			a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1"), textItem(guid(2), "deleted by B", base, "h-2")}
			a.run(ctx)
			b.run(ctx)
			b.copyAgain("shared", base.Add(time.Minute))
			b.run(ctx)

			a.copyAgain("shared", base.Add(2*time.Minute))
			a.hist.add(textItem(guid(3), "new from A", base.Add(2*time.Minute), "h-3"))
			stopped, stop := context.WithCancel(ctx)
			_, err := a.s.Run(stopped, func(p syncer.Progress) {
				if p.Code == "export_snapshot" {
					stop()
				}
			}, "test")
			stop()
			if err == nil || a.count("shared") != 3 {
				t.Fatalf("err %v, A counts %d: the merge was not applied", err, a.count("shared"))
			}

			b.copyAgain("shared", base.Add(3*time.Minute))
			b.hist.drop("deleted by B")
			b.run(ctx)
			if restart {
				a.start()
			}
			if mutation {
				if _, err := a.s.UploadAfterLocalMutation(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				a.run(ctx)
			}
			b.run(ctx)
			for _, d := range []*device{a, b} {
				got := d.texts()
				slices.Sort(got)
				if !slices.Equal(got, []string{"new from A", "shared"}) || d.count("shared") != 4 {
					t.Errorf("restart %v, mutation %v: %s has %v, counts %d", restart, mutation, d.name, got, d.count("shared"))
				}
			}
		}
	}
}

// What a merge was made from is kept until it is written down: a failure to
// write it does not bring back what the other device deletes later.
func TestMergeWhoseItemsCannotBeWritten(t *testing.T) {
	for _, restart := range []bool{false, true} {
		ctx, a, b, base := twoDevices(t)
		a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1"), textItem(guid(2), "deleted by B", base, "h-2")}
		a.run(ctx)
		b.run(ctx)
		b.copyAgain("shared", base.Add(time.Minute))
		b.run(ctx)

		a.hist.add(textItem(guid(3), "new from A", base.Add(2*time.Minute), "h-3"))
		path := filepath.Join(a.layout.Root, "sync", "last-items.json")
		_, err := a.s.Run(ctx, func(p syncer.Progress) {
			if p.Code == "persist_local" { // a folder in its place: it cannot be written
				os.Remove(path)
				os.MkdirAll(filepath.Join(path, "in the way"), 0o700)
			}
		}, "test")
		if err == nil {
			t.Fatal("the merge went on without its items")
		}
		if _, err := a.s.Run(ctx, nil, "test"); err == nil {
			t.Fatal("the recovery went on without its items")
		}
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}

		b.hist.drop("deleted by B")
		b.run(ctx)
		if restart {
			a.start()
		}
		a.run(ctx)
		b.run(ctx)
		for _, d := range []*device{a, b} {
			got := d.texts()
			slices.Sort(got)
			if !slices.Equal(got, []string{"new from A", "shared"}) || d.count("shared") != 2 {
				t.Errorf("restart %v: %s has %v, counts %d", restart, d.name, got, d.count("shared"))
			}
		}
	}
}

// The two copied the same content, and the merge that kept the local id could
// not be uploaded: what the other device then changes of it holds.
func TestEditsAfterAMergeThatWasNotUploaded(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "old", base, "h-1")}
	a.run(ctx)
	b.run(ctx)
	theirs := textItem(guid(2), "same", base.Add(time.Minute), "h-same")
	theirs.Note, theirs.Pinned = model.Ptr("before"), true
	b.hist.add(theirs)
	b.run(ctx)
	a.hist.add(textItem(guid(3), "same", base.Add(2*time.Minute), "h-same"))
	stopped, stop := context.WithCancel(ctx)
	defer stop()
	_, err := a.s.Run(stopped, func(p syncer.Progress) {
		if p.Code == "export_snapshot" {
			stop()
		}
	}, "test")
	if err == nil {
		t.Fatal("the merge was uploaded")
	}
	a.edit("same", func(it *model.Item) {
		if it.ID != guid(3) || !it.Pinned || model.Str(it.Note) != "before" {
			t.Fatalf("merged: %+v", it)
		}
	})

	b.edit("same", func(it *model.Item) { it.Note, it.Pinned = model.Ptr("after"), false })
	b.run(ctx)
	a.start()
	a.run(ctx)
	b.run(ctx)
	for _, d := range []*device{a, b} {
		d.edit("same", func(it *model.Item) {
			if it.Pinned || model.Str(it.Note) != "after" {
				t.Errorf("%s: pinned %v, note %q", d.name, it.Pinned, model.Str(it.Note))
			}
		})
		if d.count("same") != 2 {
			t.Errorf("%s counts %d", d.name, d.count("same"))
		}
	}
}

// breakUploads starts the program again behind a proxy that breaks the
// connection of the next upload of a snapshot, before it reaches the server or
// (arrive) after. The function returned runs it once and checks that.
func (d *device) breakUploads(arrive bool) (run func(context.Context)) {
	d.t.Helper()
	to, err := url.Parse(d.settings().NasAgentBaseUrl)
	if err != nil {
		d.t.Fatal(err)
	}
	var armed atomic.Bool
	isUpload := func(r *http.Request) bool {
		return r.Method != http.MethodGet && strings.Contains(r.URL.Path, "snapshot")
	}
	proxy := httputil.NewSingleHostReverseProxy(to)
	proxy.ModifyResponse = func(r *http.Response) error {
		if arrive && isUpload(r.Request) && r.StatusCode < 300 && armed.Load() {
			armed.Store(false)
			return errors.New("lost")
		}
		return nil
	}
	proxy.ErrorHandler = func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) }
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !arrive && isUpload(r) && armed.CompareAndSwap(true, false) {
			panic(http.ErrAbortHandler)
		}
		proxy.ServeHTTP(w, r)
	}))
	d.t.Cleanup(front.Close)
	d.st.NasAgentBaseUrl = front.URL
	d.start()
	return func(ctx context.Context) {
		d.t.Helper()
		armed.Store(true)
		if _, err := d.s.Run(ctx, nil, "test"); err == nil || armed.Load() {
			d.t.Fatalf("err %v, not broken %v", err, armed.Load())
		}
	}
}

// runLosingTheAnswer is a run whose upload arrives, but not the answer to it;
// the program is started again after it.
func (d *device) runLosingTheAnswer(ctx context.Context) {
	d.t.Helper()
	direct := d.settings().NasAgentBaseUrl
	d.breakUploads(true)(ctx)
	d.st.NasAgentBaseUrl = direct
	d.start()
}

// runStopped is a run that ends before anything is uploaded.
func (d *device) runStopped(ctx context.Context) {
	d.t.Helper()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	_, err := d.s.Run(ctx, func(p syncer.Progress) {
		if p.Code == "export_snapshot" {
			stop()
		}
	}, "test")
	if err == nil {
		d.t.Fatal("the run was not stopped")
	}
}

// blockItems puts a folder in the place of the items of the last sync, so that
// they can be neither read nor written; the function returned puts them back.
func (d *device) blockItems() (unblock func()) {
	d.t.Helper()
	path := filepath.Join(d.layout.Root, "sync", "last-items.json")
	if err := os.Rename(path, path+".aside"); err != nil {
		d.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "in the way"), 0o700); err != nil {
		d.t.Fatal(err)
	}
	return func() {
		d.t.Helper()
		if err := os.RemoveAll(path); err != nil {
			d.t.Fatal(err)
		}
		if err := os.Rename(path+".aside", path); err != nil {
			d.t.Fatal(err)
		}
	}
}

func (d *device) wantTexts(want ...string) {
	d.t.Helper()
	got := d.texts()
	slices.Sort(got)
	if !slices.Equal(got, want) {
		d.t.Errorf("%s has %v, want %v", d.name, got, want)
	}
}

// While the items of the last sync cannot be read, a lost answer is not
// settled without them.
func TestLostAnswerWhileTheItemsCannotBeRead(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1"), textItem(guid(2), "deleted by B", base, "h-2")}
	a.run(ctx)
	b.run(ctx)
	a.hist.add(textItem(guid(3), "new from A", base.Add(time.Minute), "h-3"))
	a.runLosingTheAnswer(ctx)
	b.run(ctx)
	b.hist.drop("deleted by B")
	b.run(ctx)

	unblock := a.blockItems()
	if _, err := a.s.Run(ctx, nil, "test"); err == nil {
		t.Fatal("the run went on without the items")
	}
	unblock()
	a.start()
	a.run(ctx)
	b.run(ctx)
	a.wantTexts("new from A", "shared")
	b.wantTexts("new from A", "shared")
}

// An upload that is found to have arrived is settled only once its items are
// written down: the history has changed since and does not tell them.
func TestLostAnswerWhoseItemsCannotBeWritten(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1")}
	a.run(ctx)
	b.run(ctx)
	a.hist.add(textItem(guid(2), "deleted by B", base.Add(time.Minute), "h-2"))
	a.runLosingTheAnswer(ctx)
	a.hist.add(textItem(guid(3), "new from A", base.Add(2*time.Minute), "h-3"))

	unblock := a.blockItems()
	if _, err := a.s.Run(ctx, nil, "test"); err == nil {
		t.Fatal("the run went on without the items")
	}
	unblock()
	a.start()
	a.runStopped(ctx) // the lost answer is settled, and no more
	a.start()

	b.run(ctx)
	b.hist.drop("deleted by B")
	b.run(ctx)
	a.run(ctx)
	b.run(ctx)
	a.wantTexts("new from A", "shared")
	b.wantTexts("new from A", "shared")
}

// Three devices copied the same content. The id that the merge of the first
// was made from is gone from both sides by the time it is tried again.
func TestCopiesOfThreeDevicesAddUp(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	st := b.settings()
	c := newDevice(t, &nastest.Server{URL: st.NasAgentBaseUrl}, "C", syncclient.TokenSet{
		AccessToken: model.Str(st.AuthAccessToken), RefreshToken: model.Str(st.AuthRefreshToken),
		ExpiresAt: time.UnixMilli(st.AuthExpiresAtUnixMs),
	})
	a.hist.items = []model.Item{textItem(guid(1), "old", base, "h-1")}
	for _, d := range []*device{a, b, c} {
		d.run(ctx)
	}
	b.hist.add(textItem(guid(2), "same", base.Add(time.Minute), "h-same"))
	b.run(ctx)
	a.hist.add(textItem(guid(3), "same", base.Add(3*time.Minute), "h-same"))
	a.runStopped(ctx)
	if a.count("same") != 2 {
		t.Fatalf("A counts %d: the merge was not applied", a.count("same"))
	}
	c.hist.add(textItem(guid(4), "same", base.Add(2*time.Minute), "h-same"))
	c.run(ctx)
	c.edit("same", func(it *model.Item) {
		if it.ID != guid(4) || it.CopyCount != 2 {
			t.Fatalf("C: %+v", it)
		}
	})
	a.start()
	for _, d := range []*device{a, b, c} {
		d.run(ctx)
		if d.count("same") != 3 {
			t.Errorf("%s counts %d", d.name, d.count("same"))
		}
	}
}

// Content that was deleted and copied again is a new item: the count of the
// old one does not come back.
func TestCopiedAgainAfterADeletion(t *testing.T) {
	for _, both := range []bool{false, true} {
		ctx, a, b, base := twoDevices(t)
		old := textItem(guid(1), "same", base, "h-same")
		old.CopyCount = 10
		a.hist.items = []model.Item{old, textItem(guid(2), "other", base, "h-2")}
		a.run(ctx)
		b.run(ctx)
		a.hist.drop("same")
		a.hist.add(textItem(guid(3), "same", base.Add(time.Minute), "h-same"))
		want := int32(1)
		if both {
			want = 2
			b.hist.drop("same")
			b.hist.add(textItem(guid(4), "same", base.Add(2*time.Minute), "h-same"))
		}
		b.hist.add(textItem(guid(5), "new from B", base.Add(3*time.Minute), "h-5"))
		b.run(ctx)
		a.runStopped(ctx) // and once more from the merge that waits
		b.hist.add(textItem(guid(6), "later from B", base.Add(4*time.Minute), "h-6"))
		b.run(ctx)
		a.start()
		a.run(ctx)
		b.run(ctx)
		for _, d := range []*device{a, b} {
			if d.count("same") != want {
				t.Errorf("both %v: %s counts %d, want %d", both, d.name, d.count("same"), want)
			}
		}
	}
}

// A download whose items could not be written down is settled with them later,
// though the history has changed since.
func TestDownloadWhoseItemsCannotBeWritten(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	a.hist.items = []model.Item{textItem(guid(1), "shared", base, "h-1")}
	a.run(ctx)
	b.run(ctx)
	a.hist.add(textItem(guid(2), "deleted by A", base.Add(time.Minute), "h-2"))
	a.run(ctx)
	var unblock func()
	_, err := b.s.Run(ctx, func(p syncer.Progress) {
		if p.Code == "persist_local" {
			unblock = b.blockItems()
		}
	}, "test")
	if err == nil || unblock == nil {
		t.Fatalf("err %v: the download went on without its items", err)
	}
	b.hist.add(textItem(guid(3), "new from B", base.Add(2*time.Minute), "h-3"))
	unblock()
	b.start()
	b.runStopped(ctx) // the download is settled, and no more
	b.start()

	a.hist.drop("deleted by A")
	a.run(ctx)
	b.run(ctx)
	a.run(ctx)
	a.wantTexts("new from B", "shared")
	b.wantTexts("new from B", "shared")
}

// The local history has replaced the cloud's, but that could not be saved:
// what another device adds then is not replaced too.
func TestChosenLocalIsUploadedOnce(t *testing.T) {
	ctx, a, b, base := twoDevices(t)
	b.hist.items = []model.Item{textItem(guid(1), "cloud", base, "h-1")}
	b.run(ctx)
	a.hist.items = []model.Item{textItem(guid(2), "local", base, "h-2")}
	a.s.ChooseFirstSync(syncclient.AccountID(model.Str(a.settings().AuthAccessToken)), syncer.FirstSyncUseLocal)
	stick := func(on bool) { a.mu.Lock(); a.stuck = on; a.mu.Unlock() }
	_, err := a.s.Run(ctx, func(p syncer.Progress) {
		if p.Code == "upload_snapshot" {
			stick(true)
		}
	}, "test")
	stick(false)
	if err == nil {
		t.Fatal("the checkpoint was saved")
	}
	b.run(ctx)
	b.wantTexts("local")
	b.hist.add(textItem(guid(3), "new from B", base.Add(time.Minute), "h-3"))
	b.run(ctx)

	a.run(ctx) // the program was not started again: the choice is still there
	b.run(ctx)
	a.wantTexts("local", "new from B")
	b.wantTexts("local", "new from B")
}

// The local history was to replace the cloud's, and the upload broke. When it
// had not arrived it is tried again; when the cloud has changed since, what is
// there is not replaced on the old answer.
func TestChosenLocalWhoseUploadBroke(t *testing.T) {
	for _, arrived := range []bool{false, true} {
		ctx, a, b, base := twoDevices(t)
		b.hist.items = []model.Item{textItem(guid(1), "cloud", base, "h-1")}
		b.run(ctx)
		a.hist.items = []model.Item{textItem(guid(2), "local", base, "h-2")}
		runBroken := a.breakUploads(arrived)
		a.s.ChooseFirstSync(syncclient.AccountID(model.Str(a.settings().AuthAccessToken)), syncer.FirstSyncUseLocal)
		runBroken(ctx)
		want := []string{"local"}
		if arrived {
			b.run(ctx)
			b.wantTexts("local")
			b.hist.add(textItem(guid(3), "new from B", base.Add(time.Minute), "h-3"))
			b.run(ctx)
			want = append(want, "new from B")
		}
		a.run(ctx) // the program was not started again
		b.run(ctx)
		a.wantTexts(want...)
		b.wantTexts(want...)
	}
}
