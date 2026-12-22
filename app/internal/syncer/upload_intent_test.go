package syncer

import (
	"klip/internal/model"
	"testing"
)

func TestUploadIntentRecoversPublishedSnapshot(t *testing.T) {
	srv := serveSnapshot(t, nil)
	defer srv.Close()
	st := signedIn(model.DefaultSettings())
	s := unitSyncer(t, srv, st, &unitHistory{})
	if err := s.writeUploadIntent(uploadIntent{Fingerprint: "exported", SHA: "receipt"}); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverUploadIntent(ManifestInfo{Version: "v1", SnapshotSHA256: "receipt"}, ""); err != nil {
		t.Fatal(err)
	}
	if model.Str(st.SyncLastLocalFingerprint) != "exported" {
		t.Fatal("published upload not recovered")
	}
}

// The upload of an emptied history is known to be of nothing, also after a
// restart and a copy; an intent of an older version does not say.
func TestUploadIntentOfAnEmptyHistory(t *testing.T) {
	for _, older := range []bool{false, true} {
		srv := serveSnapshot(t, nil)
		defer srv.Close()
		st := signedIn(model.DefaultSettings())
		s := unitSyncer(t, srv, st, &unitHistory{items: []model.Item{{ID: "copied since", CopyCount: 1}}})
		fp := Fingerprint(nil)
		v := uploadIntent{Fingerprint: fp, SHA: "receipt", Items: lastItemsOf(fp, nil).Items}
		if older {
			v.Items = nil
		}
		if err := s.writeUploadIntent(v); err != nil {
			t.Fatal(err)
		}
		if err := s.recoverUploadIntent(ManifestInfo{Version: "v1", SnapshotSHA256: "receipt"}, ""); err != nil {
			t.Fatal(err)
		}
		last, known, err := s.agreedOf(*st)
		if err != nil || known == older || last.Unsure || len(last.Items) != 0 {
			t.Errorf("older %v: %+v, %v, %v", older, last, known, err)
		}
	}
}

// The items written down prove that an upload arrived only when they are of
// that upload: another account, or another snapshot, may have had the same.
func TestItemsProveTheirOwnUploadOnly(t *testing.T) {
	for _, c := range []struct {
		name, account, sha string
		proof              bool
	}{
		{"this upload", "", "receipt", true},
		{"another account", "other", "receipt", false},
		{"another snapshot", "", "older", false},
		{"not known", "", "", false},
	} {
		srv := serveSnapshot(t, nil)
		defer srv.Close()
		st := signedIn(model.DefaultSettings())
		items := []model.Item{{ID: "a", CopyCount: 1}}
		s := unitSyncer(t, srv, st, &unitHistory{items: items})
		last := lastItemsOf(Fingerprint(items), items)
		if err := s.writeUploadIntent(uploadIntent{Fingerprint: last.Fingerprint, SHA: "receipt", Items: last.Items}); err != nil {
			t.Fatal(err)
		}
		last.Account, last.SHA = c.account, c.sha
		if err := s.writeLastItems(last); err != nil {
			t.Fatal(err)
		}
		if err := s.recoverUploadIntent(ManifestInfo{Version: "v2", SnapshotSHA256: "changed since"}, ""); err != nil {
			t.Fatal(err)
		}
		if _, known, err := s.agreedOf(*st); err != nil || known != c.proof {
			t.Errorf("%s: known %v, %v", c.name, known, err)
		}
	}
}
