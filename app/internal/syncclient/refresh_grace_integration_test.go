package syncclient_test

import (
	"context"
	"testing"
	"time"

	"klip/internal/nastest"
	"klip/internal/syncclient"
)

// A client that never got the answer to a renewal still has the old refresh
// token: it works again until one of the tokens it was traded for is used.
func TestRefreshTokenWorksAgainWhenTheAnswerWasLost(t *testing.T) {
	srv := nastest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cl := syncclient.New(srv.URL)
	login, err := cl.Register(ctx, "grace@example.com", "password1")
	if err != nil {
		t.Fatal(err)
	}
	refresh := func(what, token string) syncclient.TokenSet {
		t.Helper()
		got, err := cl.Refresh(ctx, token)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return got
	}
	refused := func(what, token string) {
		t.Helper()
		if _, err := cl.Refresh(ctx, token); !syncclient.IsStatus(err, 401) {
			t.Fatalf("%s: %v, want 401", what, err)
		}
	}
	lost := refresh("first renewal", login.RefreshToken)
	lostToo := refresh("again, the answer was lost", login.RefreshToken)
	got := refresh("a third time", login.RefreshToken)

	next := refresh("the token that arrived", got.RefreshToken)
	refused("the old token, after its successor was used", login.RefreshToken)
	refused("a token that never arrived", lost.RefreshToken)
	refused("the other one", lostToo.RefreshToken)

	again := refresh("the next one, with its answer lost", next.RefreshToken)
	_ = refresh("and again", next.RefreshToken)
	refresh("the first of the two", again.RefreshToken)
	refused("the used-up one", next.RefreshToken)
}
