package syncer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"klip/internal/durable"
	"klip/internal/model"
	"klip/internal/snapshot"
)

// FirstSync is what the user wants of the first sync with an account when
// this device and the server both have a history.
type FirstSync int

const (
	// FirstSyncAsk is no choice yet.
	FirstSyncAsk FirstSync = iota
	// FirstSyncMerge keeps the items of both sides.
	FirstSyncMerge
	// FirstSyncUseCloud puts the server's history in the place of the local one.
	FirstSyncUseCloud
	// FirstSyncUseLocal puts the local history in the place of the server's.
	FirstSyncUseLocal
)

// ChoiceError ends a sync that needs the user's choice (Config.AskFirstSync):
// nothing was changed on either side. ChooseFirstSync answers it.
type ChoiceError struct {
	Account string
	// Local and Cloud are how many items each side has.
	Local, Cloud int
	// CloudAt is when the server's history was last changed; it may be nil.
	CloudAt *time.Time
	// OtherAccount says that the local history was another account's and that
	// this one has none yet: the question is whether it may go there.
	// FirstSyncMerge is the yes.
	OtherAccount bool
}

func (e *ChoiceError) Error() string { return "the first sync needs a choice" }

// firstChoice is the user's answer, for as long as the sync it is for has
// not gone through. It is not kept on disk: after a restart the question is
// asked again.
type firstChoice struct {
	mu      sync.Mutex
	account string
	choice  FirstSync
	// replaces is the server's snapshot the local history was to replace
	// (FirstSyncUseLocal), once that began.
	replaces string
}

// ChooseFirstSync answers a ChoiceError for its account: the next Run does it.
func (s *Syncer) ChooseFirstSync(account string, c FirstSync) {
	s.first.mu.Lock()
	defer s.first.mu.Unlock()
	s.first.account, s.first.choice, s.first.replaces = account, c, ""
}

// replacing notes the server's snapshot that is about to be replaced.
func (s *Syncer) replacing(sha string) {
	s.first.mu.Lock()
	defer s.first.mu.Unlock()
	s.first.replaces = strings.TrimSpace(sha)
}

// stillReplaces says that the server has the snapshot that was to be replaced.
func (s *Syncer) stillReplaces(sha string) bool {
	s.first.mu.Lock()
	defer s.first.mu.Unlock()
	return s.first.replaces != "" && strings.EqualFold(s.first.replaces, strings.TrimSpace(sha))
}

func (s *Syncer) firstChoiceFor(account string) FirstSync {
	s.first.mu.Lock()
	defer s.first.mu.Unlock()
	if !strings.EqualFold(s.first.account, account) {
		return FirstSyncAsk
	}
	return s.first.choice
}

// ReasonFirstChoice is the reason of the Run that follows the user's choice.
// It is the first sync, though the user asked for it.
const ReasonFirstChoice = "first_choice"

// ForgetFirstSync takes back an answer that was not carried out: it was given
// for the login that is ending.
func (s *Syncer) ForgetFirstSync() { s.ChooseFirstSync("", FirstSyncAsk) }

// firstSync turns the merge of a first sync into what the user chose, after a
// backup of the side that is about to be replaced, or asks for the choice.
//
// An upload that was interrupted leaves a state that asks for a merge
// (pending_upload_remote_changed): putting the local history in the cloud's
// place is then tried again. Once the two have agreed the choice is spent, and
// what changes on both sides later is merged.
func (s *Syncer) firstSync(ctx context.Context, d Decision, local []model.Item, account string) (Decision, error) {
	if st := s.settings(); hasCheckpoint(st) && model.Str(st.SyncLastLocalFingerprint) != pendingUploadFingerprint {
		s.ForgetFirstSync()
		return d, nil
	}
	choice := s.firstChoiceFor(account)
	if d.Direction == Upload && choice == FirstSyncAsk && len(local) > 0 && s.ofOtherAccount(account) {
		return d, &ChoiceError{Account: account, Local: len(local), OtherAccount: true}
	}
	if d.Direction == Upload && choice == FirstSyncUseCloud && len(local) > 0 {
		// There is no cloud history any more. Uploading the local one is the
		// opposite of what was chosen: the next sync starts afresh.
		s.ForgetFirstSync()
		return d, ErrCloudGone
	}
	if d.Direction == Download && choice == FirstSyncUseLocal {
		// The other way round: there is no local history any more.
		s.ForgetFirstSync()
		return d, ErrLocalGone
	}
	if d.Reason != "first_sync_merge" && (d.Reason != "pending_upload_remote_changed" || choice != FirstSyncUseLocal) {
		return d, nil
	}
	switch choice {
	case FirstSyncUseCloud:
		s.gate.Lock()
		defer s.gate.Unlock()
		if _, _, err := s.backupLocal(ctx, local, s.settings(), "pre-merge"); err != nil {
			return d, err
		}
		d.Direction, d.Reason = Download, "first_sync_use_cloud"
	case FirstSyncUseLocal:
		if err := s.backupCloud(ctx, account); err != nil {
			return d, fmt.Errorf("back up the cloud history: %w", err)
		}
		s.replacing(d.Manifest.SnapshotSHA256)
		d.Direction, d.Reason = Upload, "first_sync_use_local"
	case FirstSyncAsk:
		if !s.cfg.AskFirstSync {
			return d, nil
		}
		n, err := s.cloudCount(ctx, account)
		if err != nil {
			return d, err
		}
		if n == 0 && len(local) > 0 && s.ofOtherAccount(account) {
			return d, &ChoiceError{Account: account, Local: len(local), OtherAccount: true}
		}
		if n > 0 {
			return d, &ChoiceError{Account: account, Local: len(local), Cloud: n, CloudAt: d.Manifest.UpdatedAt}
		}
	}
	return d, nil
}

// cloudCount is how many items the server's history has.
func (s *Syncer) cloudCount(ctx context.Context, account string) (int, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	token, err := s.connection(ctx)
	if err != nil {
		return 0, err
	}
	path, err := s.tempSnapshotPath()
	if err != nil {
		return 0, err
	}
	defer tryDelete(path)
	if _, err := s.downloadSnapshot(ctx, token, path, account); err != nil {
		return 0, err
	}
	return snapshot.Count(ctx, path)
}

// backupLocal writes the local history to a snapshot in the backups folder,
// with everything it takes to read it back.
func (s *Syncer) backupLocal(ctx context.Context, items []model.Item, st model.Settings, kind string) (string, snapshot.ExportResult, error) {
	path, err := s.backupPath(kind)
	if err != nil {
		return "", snapshot.ExportResult{}, err
	}
	exp, err := snapshot.Export(ctx, s.cfg.Layout, path, items, st)
	if err != nil {
		return "", exp, err
	}
	if err := s.ensureLocalBackupBlobs(ctx, exp); err != nil {
		// The local history is about to be replaced: a backup that cannot be
		// read back is not a backup, so stop before anything is changed.
		return "", exp, fmt.Errorf("pre-merge backup: %w", err)
	}
	if err := durable.SyncTree(path); err != nil {
		return "", exp, err
	}
	return path, exp, durable.SyncParent(path)
}

// routineMerge is the kind of the backups of merges after the first sync.
// Two devices in use make them often, so only the newest few are kept. No
// recovery reads them: an interrupted merge is finished from its own journal.
// Those of a first sync (pre-merge, pre-replace-cloud) stay.
const (
	routineMerge     = "pre-sync-merge"
	routineMergeKept = 3
)

func (s *Syncer) pruneRoutineBackups() {
	dir := filepath.Join(s.cfg.Layout.Root, "sync", "backups")
	entries, err := os.ReadDir(dir) // by name, which is by time
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), routineMerge+"-") && strings.HasSuffix(e.Name(), ".sqlite") {
			names = append(names, e.Name())
		}
	}
	for i := 0; i < len(names)-routineMergeKept; i++ {
		tryDelete(filepath.Join(dir, names[i]))
	}
}

// backupCloud keeps the server's snapshot in the backups folder and its
// pictures and files in the blob store. Reading it whole is the proof that it
// can be read back.
func (s *Syncer) backupCloud(ctx context.Context, account string) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	token, err := s.connection(ctx)
	if err != nil {
		return err
	}
	path, err := s.backupPath("pre-replace-cloud")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			tryDelete(path)
		}
	}()
	if token, err = s.downloadSnapshot(ctx, token, path, account); err != nil {
		return err
	}
	root := filepath.Join(s.cfg.Layout.Root, ".backup-"+guidN())
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(root)
	if _, err := snapshot.ReadDetached(ctx, s.cfg.Layout, root, path, s.ensureBlob(ctx, &token, account)); err != nil {
		return err
	}
	if err := durable.SyncTree(path); err != nil {
		return err
	}
	if err := durable.SyncParent(path); err != nil {
		return err
	}
	keep = true
	return nil
}

// ReleaseAccount lets the account signed in now sync this folder when the one
// it was bound to has left: a sign-in to another account drops the
// checkpoints, and only then is there nothing of the old one left that could
// be taken for the new one's. The history is still the old one's: that is
// written down first, and nothing of it goes to the new account unasked.
// Without anybody to ask the folder stays bound.
func (s *Syncer) ReleaseAccount() error {
	s.workflow.Lock()
	defer s.workflow.Unlock()
	st := s.settings()
	account, bound := s.currentAccount(), s.boundAccount()
	if !s.cfg.AskFirstSync || account == "" || bound == "" || strings.EqualFold(account, bound) ||
		model.Str(st.SyncLastLocalFingerprint) != "" || model.Str(st.SyncLastRemoteVersion) != "" {
		return nil
	}
	if err := writeWhole(s.otherAccountFile(), strings.TrimSpace(strings.Join(append(s.otherAccounts(), bound), "\n"))); err != nil {
		return err
	}
	if err := os.Remove(s.accountFile()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// otherAccountFile names, a line each, the accounts that have left and whose
// history may be the one here. It goes once an account has synced.
func (s *Syncer) otherAccountFile() string {
	return filepath.Join(s.cfg.Layout.Root, "sync", "other-account")
}

func (s *Syncer) otherAccounts() []string {
	b, _ := os.ReadFile(s.otherAccountFile())
	return strings.Fields(string(b))
}

// ofOtherAccount says that the history here may be that of another account
// than the one signed in now. A file that cannot be read says so too.
func (s *Syncer) ofOtherAccount(account string) bool {
	b, err := os.ReadFile(s.otherAccountFile())
	if err != nil {
		return !os.IsNotExist(err)
	}
	names := strings.Fields(string(b))
	for _, name := range names {
		if !strings.EqualFold(name, account) {
			return true
		}
	}
	return len(names) == 0
}
