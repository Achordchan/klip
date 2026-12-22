package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"klip/internal/nastest"
	"klip/internal/syncer"
)

func signInAs(t *testing.T, a *App, email string) {
	t.Helper()
	if r := a.Account.SignIn(context.Background(), email, "password1"); !r.OK {
		t.Fatal(r)
	}
	a.AccountChanged(true)
}

func nextQuestion(t *testing.T, asked chan SyncQuestion) SyncQuestion {
	t.Helper()
	select {
	case q := <-asked:
		return q
	case <-time.After(20 * time.Second):
		t.Fatal("the user was not asked")
		return SyncQuestion{}
	}
}

// The history of an account that has left does not go to a new, empty one
// unless the user says so.
func TestOtherAccountsHistoryIsNotUploadedUnasked(t *testing.T) {
	srv := nastest.Start(t)
	ctx := context.Background()
	srv.Subscribe(ctx, "first@example.com", "password1")
	srv.Subscribe(ctx, "second@example.com", "password1")
	a, _, asked := choosing(t, srv, "of the first")
	signInAs(t, a, "first@example.com")
	waitFor(t, "synced", synced(a))

	a.Account.SignOut()
	a.AccountChanged(false)
	signInAs(t, a, "second@example.com")
	q := nextQuestion(t, asked)
	if !q.OtherAccount || q.Local != 1 {
		t.Fatalf("question %+v", q)
	}
	a.AnswerSync(q, syncer.FirstSyncAsk)
	time.Sleep(500 * time.Millisecond)

	w, clip, askedW := choosing(t, srv, "of the watcher")
	signInAs(t, w, "second@example.com")
	waitFor(t, "the second account was still empty", synced(w))
	if len(askedW) != 0 || !slices.Equal(texts(w), []string{"of the watcher"}) {
		t.Fatalf("asked %d, has %v", len(askedW), texts(w))
	}
	_ = clip

	// Now that it has something, the usual question comes.
	a.SyncNow()
	if q = nextQuestion(t, asked); q.OtherAccount || q.Cloud != 1 {
		t.Fatalf("question %+v", q)
	}
}

// Once the user has chosen, what they copy next is synced by itself.
func TestCopiesSyncAfterTheChoice(t *testing.T) {
	srv := nastest.Start(t)
	srv.Subscribe(context.Background(), "after@example.com", "password1")
	a, _, _ := choosing(t, srv, "from A")
	signInAs(t, a, "after@example.com")
	waitFor(t, "A synced", synced(a))
	b, clip, asked := choosing(t, srv, "from B")
	signInAs(t, b, "after@example.com")
	b.AnswerSync(nextQuestion(t, asked), syncer.FirstSyncMerge)
	waitFor(t, "B merged", func() bool { return hasText(b, "from A") && synced(b)() })
	time.Sleep(300 * time.Millisecond)
	clip.copy("later from B")
	waitFor(t, "A has it", func() bool { return hasText(a, "later from B") })
}

// An answer belongs to the login it was given in.
func TestChoiceEndsWithTheLogin(t *testing.T) {
	srv := nastest.Start(t)
	srv.Subscribe(context.Background(), "ends@example.com", "password1")
	a, _, _ := choosing(t, srv, "from A")
	signInAs(t, a, "ends@example.com")
	waitFor(t, "A synced", synced(a))
	b, _, asked := choosing(t, srv, "from B")
	signInAs(t, b, "ends@example.com")
	q := nextQuestion(t, asked)
	b.Syncer.ChooseFirstSync(q.account, syncer.FirstSyncUseLocal) // chosen, and not carried out
	b.Account.SignOut()
	b.AccountChanged(false)
	signInAs(t, b, "ends@example.com")
	nextQuestion(t, asked)
	if !hasText(a, "from A") {
		t.Fatal("the cloud was replaced")
	}
}

// An account that was used and emptied is as empty as a new one.
func TestOtherAccountsHistoryAndAnEmptiedCloud(t *testing.T) {
	srv := nastest.Start(t)
	ctx := context.Background()
	srv.Subscribe(ctx, "first@example.com", "password1")
	srv.Subscribe(ctx, "second@example.com", "password1")
	w, _, _ := choosing(t, srv, "gone soon")
	signInAs(t, w, "second@example.com")
	waitFor(t, "synced", synced(w))
	time.Sleep(300 * time.Millisecond)
	version := func() string {
		m, err := w.Syncer.ManifestInfo(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return m.Version
	}
	full := version()
	w.Delete(w.History.Items()[0].ID)
	waitFor(t, "the cloud is empty", func() bool { return version() != full })
	empty := version()

	a, _, asked := choosing(t, srv, "of the first")
	signInAs(t, a, "first@example.com")
	waitFor(t, "synced", synced(a))
	a.Account.SignOut()
	a.AccountChanged(false)
	signInAs(t, a, "second@example.com")
	if q := nextQuestion(t, asked); !q.OtherAccount || q.Local != 1 {
		t.Fatalf("question %+v", q)
	}
	if version() != empty {
		t.Fatal("something was uploaded")
	}
}

// The end of a sync of the login before does not hold back the new one.
func TestQuestionOfAnEndedLogin(t *testing.T) {
	a := newApp(t, t.TempDir(), &fakeClip{}, "http://127.0.0.1:1")
	old := a.acctGen.Load()
	if !a.choice.ask(old) || !a.choice.held() {
		t.Fatal("not held")
	}
	a.endAccountWork()
	a.beginAccountWork()
	if a.choice.ask(old) || a.choice.held() {
		t.Fatal("the old login's question holds the new one back")
	}
	if a.choice.answer(old, false, func() { t.Error("the old answer was taken") }) {
		t.Fatal("answered")
	}
}
