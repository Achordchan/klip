package syncer

import (
	"encoding/json"
	"klip/internal/durable"
	"klip/internal/model"
	"os"
	"path/filepath"
	"strings"
)

type uploadIntent struct {
	Account, Fingerprint, SHA string
	Baseline                  *syncBaseline
	// Items are those of Fingerprint: after a restart the history may have
	// changed. None (an intent of an older version) is not the same as an
	// empty history.
	Items map[string]lastItem
}

func (s *Syncer) uploadIntentPath() string {
	return filepath.Join(s.cfg.Layout.Root, "sync", "upload-intent.json")
}
func (s *Syncer) writeUploadIntent(v uploadIntent) error {
	if v.Baseline == nil {
		b := syncBaselineOf(s.settings())
		v.Baseline = &b
	}
	path := s.uploadIntentPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "upload-intent-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return durable.Rename(f.Name(), path)
}
func (s *Syncer) recoverUploadIntent(m ManifestInfo, account string) error {
	b, err := os.ReadFile(s.uploadIntentPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var v uploadIntent
	if err = json.Unmarshal(b, &v); err != nil {
		return err
	}
	if !strings.EqualFold(v.Account, account) {
		return nil
	}
	if v.Baseline != nil && syncBaselineOf(s.settings()) != *v.Baseline {
		if err := s.cfg.Settings.Update(func(*model.Settings) {}); err != nil {
			return err
		}
		return os.Remove(s.uploadIntentPath())
	}
	if strings.EqualFold(v.SHA, m.SnapshotSHA256) && v.SHA != "" {
		if v.Items != nil {
			s.noteItems(lastItems{Fingerprint: v.Fingerprint, Items: v.Items})
		}
		if err = s.PersistSyncState(v.Fingerprint, m, account); err != nil {
			return err
		}
	}
	if !strings.EqualFold(v.SHA, m.SnapshotSHA256) && (v.Baseline == nil || !sameRemoteSnapshot(v.Baseline.Version, m.Version, v.Baseline.SHA256, m.SnapshotSHA256)) {
		arrived, err := s.uploadUnsure(s.settings(), v)
		if err != nil {
			return err
		}
		if !arrived && s.firstChoiceFor(account) == FirstSyncUseLocal {
			// It is not known whether the local history has replaced the
			// server's. If that is still there it has not, and is tried again.
			// Else what is there now may have come after it: it is not
			// replaced on the old answer, the question is asked again.
			if !s.stillReplaces(m.SnapshotSHA256) {
				s.ForgetFirstSync()
			}
			if !hasCheckpoint(s.settings()) {
				return os.Remove(s.uploadIntentPath())
			}
		}
		if err := s.PersistSyncState(pendingUploadFingerprint, ManifestInfo{Version: v.SHA, SnapshotSHA256: v.SHA}, account); err != nil {
			return err
		}
		if arrived {
			// The choice of the first sync is carried out with it: what the
			// other devices have uploaded since is merged, not replaced.
			s.ForgetFirstSync()
		}
	}
	return os.Remove(s.uploadIntentPath())
}
