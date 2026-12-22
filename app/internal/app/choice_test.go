package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"klip/internal/capture"
	"klip/internal/model"
	"klip/internal/nastest"
	"klip/internal/paths"
	"klip/internal/syncer"
)

// logUntilStopped is t.Logf until the program is stopped: a sync that a timer
// starts at that very moment ends, and logs, after the test.
func logUntilStopped(t *testing.T) (logf func(string, ...any), stop func(a *App)) {
	var over atomic.Bool
	return func(format string, args ...any) {
			if !over.Load() {
				t.Logf(format, args...)
			}
		}, func(a *App) {
			over.Store(true)
			a.Stop()
		}
}

// choosing is a program with a history of its own, whose user is asked.
func choosing(t *testing.T, srv *nastest.Server, text string) (*App, *fakeClip, chan SyncQuestion) {
	t.Helper()
	clip, asked := &fakeClip{}, make(chan SyncQuestion, 8)
	logf, stop := logUntilStopped(t)
	a, err := New(Config{
		Layout: paths.Layout{Root: t.TempDir()}, Clipboard: clip, ChangeSeq: clip.seq.Load,
		Foreground: func() *capture.AppIdentity { return nil },
		Interval:   5 * time.Millisecond, BaseURL: srv.URL, Logf: logf,
		ChooseSync: func(q SyncQuestion) { asked <- q },
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Start()
	t.Cleanup(func() { stop(a) })
	time.Sleep(40 * time.Millisecond)
	clip.copy(text)
	waitFor(t, "captured", func() bool { return len(texts(a)) == 1 })
	return a, clip, asked
}

func synced(a *App) func() bool {
	return func() bool { return strings.HasPrefix(a.SyncStatus(), "已同步") && !a.Syncing() }
}

func TestFirstSyncAsksWhatToKeep(t *testing.T) {
	srv := nastest.Start(t)
	ctx := context.Background()
	srv.Subscribe(ctx, "choice@example.com", "password1")
	signIn := func(a *App, email string) {
		t.Helper()
		if r := a.Account.SignIn(ctx, email, "password1"); !r.OK {
			t.Fatal(r)
		}
		a.AccountChanged(true)
	}
	question := func(asked chan SyncQuestion) SyncQuestion {
		t.Helper()
		select {
		case q := <-asked:
			return q
		case <-time.After(20 * time.Second):
			t.Fatal("the user was not asked")
			return SyncQuestion{}
		}
	}
	backups := func(a *App, kind string) int {
		m, _ := filepath.Glob(filepath.Join(a.Layout.Root, "sync", "backups", kind+"-*.sqlite"))
		return len(m)
	}
	has := func(a *App, want ...string) func() bool {
		return func() bool {
			got := texts(a)
			slices.Sort(got)
			slices.Sort(want)
			return slices.Equal(got, want)
		}
	}

	// The cloud is empty: nothing to choose.
	a, _, askedA := choosing(t, srv, "from A")
	signIn(a, "choice@example.com")
	waitFor(t, "A synced", synced(a))
	if len(askedA) != 0 {
		t.Fatal("asked with an empty cloud")
	}

	// Use the cloud. Nothing moves before the answer, whatever happens.
	b, clipB, askedB := choosing(t, srv, "from B")
	signIn(b, "choice@example.com")
	q := question(askedB)
	if q.Local != 1 || q.Cloud != 1 || q.CloudAt == nil {
		t.Fatalf("question %+v", q)
	}
	clipB.copy("second of B")
	waitFor(t, "captured while asked", func() bool { return len(texts(b)) == 2 })
	b.AnswerSync(q, syncer.FirstSyncAsk) // later
	time.Sleep(1500 * time.Millisecond)
	if !has(b, "from B", "second of B")() || !has(a, "from A")() || len(askedB) != 0 || b.SyncStatus() != waitingForChoice {
		t.Fatalf("while put off: B %v, A %v, asked %d, %q", texts(b), texts(a), len(askedB), b.SyncStatus())
	}
	b.SyncNow()
	if q = question(askedB); q.Local != 2 {
		t.Fatalf("asked again: %+v", q)
	}
	b.AnswerSync(q, syncer.FirstSyncUseCloud)
	waitFor(t, "B has the cloud's", func() bool { return has(b, "from A")() && synced(b)() })
	if backups(b, "pre-merge") != 1 {
		t.Error("no backup of B's own history")
	}

	// Use the local one: the cloud, and the devices on it, follow.
	c, _, askedC := choosing(t, srv, "from C")
	signIn(c, "choice@example.com")
	c.AnswerSync(question(askedC), syncer.FirstSyncUseLocal)
	waitFor(t, "C synced", func() bool { return has(c, "from C")() && synced(c)() })
	waitFor(t, "A follows C", has(a, "from C"))
	if backups(c, "pre-replace-cloud") != 1 {
		t.Error("no backup of the cloud's history")
	}

	// Merge.
	d, _, askedD := choosing(t, srv, "from D")
	signIn(d, "choice@example.com")
	d.AnswerSync(question(askedD), syncer.FirstSyncMerge)
	waitFor(t, "D merged", func() bool { return has(d, "from C", "from D")() && synced(d)() })

	// The same account again: not asked.
	d.Account.SignOut()
	d.AccountChanged(false)
	signIn(d, "choice@example.com")
	waitFor(t, "D synced again", func() bool { return model.Str(d.Settings.Get().AuthRefreshToken) != "" && synced(d)() })
	if len(askedD) != 0 {
		t.Error("asked again for the same account")
	}

	// Another account, which has a history: a first sync, so asked.
	srv.Subscribe(ctx, "other@example.com", "password1")
	e, _, _ := choosing(t, srv, "from E")
	signIn(e, "other@example.com")
	waitFor(t, "E synced", synced(e))
	d.Account.SignOut()
	d.AccountChanged(false)
	signIn(d, "other@example.com")
	d.AnswerSync(question(askedD), syncer.FirstSyncUseCloud)
	waitFor(t, "D has the other account's", func() bool { return has(d, "from E")() && synced(d)() })
	if !has(a, "from C", "from D")() {
		t.Errorf("the first account's history changed: %v", texts(a))
	}
}
