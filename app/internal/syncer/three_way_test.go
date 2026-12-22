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

		to, err := url.Parse(a.settings().NasAgentBaseUrl)
		if err != nil {
			t.Fatal(err)
		}
		var lost atomic.Int32
		proxy := httputil.NewSingleHostReverseProxy(to)
		proxy.ModifyResponse = func(r *http.Response) error {
			if r.Request.Method != http.MethodGet && strings.Contains(r.Request.URL.Path, "snapshot") && r.StatusCode < 300 {
				lost.Add(1)
				return errors.New("lost")
			}
			return nil
		}
		proxy.ErrorHandler = func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) }
		front := httptest.NewServer(proxy)
		direct := a.settings().NasAgentBaseUrl
		a.st.NasAgentBaseUrl = front.URL
		a.start()
		a.copyAgain("shared", base.Add(time.Minute))
		a.hist.add(textItem(guid(3), "new from A", base.Add(time.Minute), "h-3"))
		_, err = a.s.Run(ctx, nil, "test")
		front.Close()
		if err == nil || lost.Load() == 0 {
			t.Fatalf("err %v, lost %d", err, lost.Load())
		}

		b.run(ctx)
		b.copyAgain("shared", base.Add(2*time.Minute))
		b.hist.drop("deleted by B")
		b.run(ctx)
		if b.count("shared") != 3 {
			t.Fatalf("B counts %d: the lost upload did not arrive", b.count("shared"))
		}
		a.st.NasAgentBaseUrl = direct
		a.start()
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
