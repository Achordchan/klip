package syncer_test

import (
	"context"
	"slices"
	"strings"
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
