package app

import (
	"errors"
	"sync"
	"time"

	"klip/internal/syncer"
)

// SyncQuestion is what the user is asked before the first sync with an
// account when this device and the cloud both have a history.
type SyncQuestion struct {
	Local, Cloud int
	// CloudAt is when the cloud's history was last changed; it may be nil.
	CloudAt *time.Time
	// OtherAccount asks something else: the history here was another
	// account's, and this one has none. syncer.FirstSyncMerge uploads it.
	OtherAccount bool

	account string
	gen     int64
}

// choiceHold keeps every sync back from when the question is asked until it is
// answered, or, once the user has put it off, until they ask for a sync.
type choiceHold struct {
	mu        sync.Mutex
	open, off bool
}

func (h *choiceHold) held() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open || h.off
}

func (h *choiceHold) set(open, off bool) {
	h.mu.Lock()
	h.open, h.off = open, off
	h.mu.Unlock()
}

func (h *choiceHold) clear() { h.set(false, false) }

// resume ends a putting off. It is false while the question is still open.
func (h *choiceHold) resume() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.open {
		return false
	}
	h.off = false
	return true
}

const waitingForChoice = "等待选择同步方式，点“立即同步”继续"

// askChoice is for the end of a sync: when it needs the user's choice it asks,
// and says so. Changes made meanwhile are part of the sync that the answer
// starts.
func (a *App) askChoice(err error) bool {
	var need *syncer.ChoiceError
	if !errors.As(err, &need) || a.cfg.ChooseSync == nil || a.runGen.Load() != a.acctGen.Load() {
		return false
	}
	q := SyncQuestion{Local: need.Local, Cloud: need.Cloud, CloudAt: need.CloudAt, OtherAccount: need.OtherAccount, account: need.Account, gen: a.runGen.Load()}
	a.choice.set(true, false)
	a.syncMu.Lock()
	a.changedDuringSync.Store(false)
	a.remoteDuringSync.Store(false)
	a.syncOver = true
	a.syncMu.Unlock()
	a.mu.Lock()
	a.status = waitingForChoice
	a.mu.Unlock()
	a.update(func(v *SyncView) {
		v.Syncing = false
		v.Progress, v.Text, v.Percent = false, "", 0
		v.LastStatus = waitingForChoice
	})
	a.cfg.ChooseSync(q)
	return true
}

// AnswerSync is the user's answer to q; syncer.FirstSyncAsk puts it off until
// they ask for a sync, sign in again or restart the program. An answer about
// an account that is no longer signed in does nothing.
func (a *App) AnswerSync(q SyncQuestion, c syncer.FirstSync) {
	if q.gen != a.acctGen.Load() {
		return
	}
	if c == syncer.FirstSyncAsk {
		a.choice.set(false, true)
		return
	}
	a.Syncer.ChooseFirstSync(q.account, c)
	if q.gen != a.acctGen.Load() {
		a.Syncer.ForgetFirstSync() // the login ended while this was answered
		return
	}
	a.choice.clear()
	a.startChosen(0)
}

// startChosen starts the sync that was chosen. The run that asked may still be
// unwinding, and turn it away.
func (a *App) startChosen(try int) {
	ctx := a.acct()
	if ctx.Err() != nil || a.Auto.Trigger(ctx, syncer.ReasonFirstChoice, true) || try >= 100 {
		return
	}
	time.AfterFunc(50*time.Millisecond, func() { a.startChosen(try + 1) })
}
