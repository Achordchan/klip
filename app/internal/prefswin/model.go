// Package prefswin is the preferences window: general, content, shelf and
// cloud-sync pages, with the account (sign in, register, password codes, plan,
// card) on the last. The window is PreferencesWindow.axaml; the rules are in
// packages prefs and account, which this only draws and calls.
package prefswin

import (
	"context"
	"reflect"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"klip/internal/account"
	"klip/internal/prefs"
)

// Host is what the window asks of the program around it.
type Host interface {
	// OpenStorage shows the data folder in the file manager.
	OpenStorage()
	ChangeStorage()
	StorageLocation() string
	// CheckUpdates starts the update check (may be nil).
	CheckUpdates() func()
	// SyncNow starts a sync the user asked for.
	SyncNow()
	// AccountChanged says the user signed in or out (a sign-in starts a sync).
	AccountChanged(signedIn bool)
	// Close hides the window.
	Close()
	// CurrentShortcut is the global shortcut that works now, "" for none.
	CurrentShortcut() string
	// SuspendShortcut lets go of the global shortcut while one is recorded
	// (true), and takes it back (false). Taking it back fails when another
	// program took it meanwhile: the error says what works now.
	SuspendShortcut(on bool) error
	// ActivateShortcut registers the shortcut the settings already hold ("" for
	// the default) in place of the one in use, which a start had to fall back
	// to while it was taken. The error says it is still taken.
	ActivateShortcut(acc string) error
}

// Model is the state of the window. Its fields are the window's: they
// change on its thread, and each change ends with changed, which has the
// window show them (the entry points below call it themselves).
type Model struct {
	Prefs   *prefs.Controller
	Account *account.Service
	Host    Host
	subGen  int // moves whenever the subscription shown stops being the current one
	// Post runs f on the UI thread (Window.Update). Tests may run it at once.
	Post func(f func())
	// SyncStatus is the sync's last result, for the page (may be nil).
	SyncStatus func() string
	// SubscriptionChanged reports a confirmed answer about the subscription
	// to the question BeginSubscriptionCheck named when it was asked (both
	// may be nil).
	SubscriptionChanged    func(c account.SubscriptionCheck, active bool)
	BeginSubscriptionCheck func() account.SubscriptionCheck
	// PreviewTheme applies a temporary appearance; nil restores saved settings.
	PreviewTheme  func(*string)
	previewValue  string
	previewActive bool
	// Now is time.Now unless a test sets it.
	Now func() time.Time

	recording    bool // the shortcut recorder waits for a combination
	v            prefs.View
	observed     prefs.View
	confirmClose bool
	// quitAfter, while the unsaved dialog is up for a quit, finishes the quit
	// once the edits are saved or discarded (RequestQuit).
	quitAfter func()

	// account page
	email, password string
	authBusy        bool
	signedIn        bool
	statusText      string
	sub             account.Subscription
	redeem          string
	redeemBusy      bool

	// password dialogs
	forgot, change bool
	code, pw1, pw2 string
	codeBusy       bool
	cooldown       int
	cooldownGen    int

	mu     sync.Mutex
	toasts []string

	// toastMsg is the message shown at the bottom, for a while.
	toastMsg    string
	toastCancel func()

	wg sync.WaitGroup

	live *live
	// ctx is the window's, once the view is made: it times the toasts.
	ctx *ui.Context
}

// New returns a Model; call Open when the window is shown.
func New(p *prefs.Controller, a *account.Service, h Host) *Model {
	return &Model{Prefs: p, Account: a, Host: h, Now: time.Now, Post: func(f func()) { f() }}
}

// Wait blocks until the calls running in the background are done (tests).
func (m *Model) Wait() { m.wg.Wait() }

// toast queues a message, which the next changed shows.
func (m *Model) toast(msg string) {
	if msg == "" {
		return
	}
	m.mu.Lock()
	m.toasts = append(m.toasts, msg)
	m.mu.Unlock()
}

func (m *Model) takeToasts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.toasts
	m.toasts = nil
	return t
}

// Open is for each time the window is shown: it reads the settings again,
// and, when signed in, asks the server about the plan.
func (m *Model) Open() {
	m.stopRecording()
	m.v = m.Prefs.CurrentView()
	m.observed = m.v
	m.syncThemePreview()
	m.confirmClose = false
	m.refreshAccount()
	m.closeDialogs()
	m.sub = account.None("未登录")
	m.subGen++
	if m.signedIn {
		m.loadSubscription()
	}
	m.changed()
}

// Refresh brings the window up to date with what changed outside it: the
// login, the saved settings, and what the host shows (the storage, the
// shortcut in use, the sync). On the window's thread.
func (m *Model) Refresh() {
	m.followLogin()
	m.followSettings()
	m.changed()
}

// followLogin brings the account page in line with the login as it is: the
// tokens may have been taken away in the background (a refresh the server
// refused), and the page would go on showing the account.
func (m *Model) followLogin() {
	if now := m.Account.SignedIn(); now != m.signedIn {
		m.refreshAccount()
		m.closeDialogs()
		m.sub = account.None("未登录")
		m.subGen++
		if m.signedIn {
			m.loadSubscription()
		}
	}
}

func (m *Model) refreshAccount() {
	m.signedIn = m.Account.SignedIn()
	m.statusText = m.Account.StatusText()
	if e := m.Account.Email(); e != "" {
		m.email = e
	}
	m.password = ""
}

// async runs work off the UI thread and then done on it.
func (m *Model) async(work func(ctx context.Context) (done func())) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		done := work(context.Background())
		m.Post(func() {
			if done != nil {
				done()
			}
			m.changed()
		})
	}()
}

func (m *Model) loadSubscription() {
	m.sub = account.Loading()
	m.subGen++
	gen := m.subGen         // an answer that comes after the account changed is not for this screen
	check := m.beginCheck() // and the account and the order of the question
	m.async(func(ctx context.Context) func() {
		s := m.Account.Subscription(ctx)
		return func() {
			if gen != m.subGen {
				return
			}
			m.sub = s
			if m.SubscriptionChanged != nil && (s.Subscribed || s.Status == "未订阅") {
				m.SubscriptionChanged(check, s.Subscribed)
			}
			m.refreshAccount() // a token the server refused signs the user out
		}
	})
}

func (m *Model) signIn(register bool) {
	if m.authBusy {
		return
	}
	m.authBusy = true
	email, pw := m.email, m.password
	m.async(func(ctx context.Context) func() {
		var r account.Result
		if register {
			r = m.Account.Register(ctx, email, pw)
		} else {
			r = m.Account.SignIn(ctx, email, pw)
		}
		return func() {
			m.authBusy = false
			m.toast(r.Message)
			if !r.OK {
				return
			}
			m.refreshAccount()
			m.loadSubscription()
			m.Host.AccountChanged(true)
		}
	})
}

func (m *Model) signOut() {
	r := m.Account.SignOut()
	m.refreshAccount()
	m.sub = account.None("未登录")
	m.subGen++
	m.toast(r.Message)
	m.Host.AccountChanged(false)
}

func (m *Model) openForgot() {
	if m.signedIn {
		return
	}
	m.change, m.forgot = false, true
	m.clearCodeInputs()
}

func (m *Model) openChange() {
	if !m.signedIn {
		return
	}
	m.forgot, m.change = false, true
	m.clearCodeInputs()
}

func (m *Model) closeDialogs() {
	m.forgot, m.change = false, false
	m.clearCodeInputs()
}

func (m *Model) clearCodeInputs() { m.code, m.pw1, m.pw2 = "", "", "" }

func (m *Model) sendCode() {
	if m.codeBusy || m.cooldown > 0 {
		return
	}
	purpose := account.Reset
	if m.change {
		purpose = account.Change
	} else if !m.forgot {
		return
	}
	m.codeBusy = true
	email := m.email
	m.async(func(ctx context.Context) func() {
		cd, r := m.Account.SendCode(ctx, purpose, email)
		return func() {
			m.codeBusy = false
			m.toast(r.Message)
			if r.OK {
				m.startCooldown(cd)
			} else {
				m.refreshAccount()
			}
		}
	})
}

// startCooldown counts the seconds down to the next code, one a second. A
// newer countdown replaces an older one.
func (m *Model) startCooldown(seconds int) {
	m.cooldownGen++
	gen := m.cooldownGen
	m.cooldown = max(0, seconds)
	n := m.cooldown
	if n == 0 {
		return
	}
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for ; n > 0; n-- {
			<-t.C
			m.Post(func() {
				if gen != m.cooldownGen || m.cooldown <= 0 {
					return
				}
				m.cooldown--
				m.changed()
			})
		}
	}()
}

func (m *Model) submitPassword() {
	if m.codeBusy {
		return
	}
	forgot := m.forgot
	m.codeBusy = true
	email, code, p1, p2 := m.email, m.code, m.pw1, m.pw2
	m.async(func(ctx context.Context) func() {
		var r account.Result
		if forgot {
			r = m.Account.ResetPassword(ctx, email, code, p1, p2)
		} else {
			r = m.Account.ChangePassword(ctx, email, code, p1, p2)
		}
		return func() {
			m.codeBusy = false
			m.toast(r.Message)
			if r.OK {
				m.closeDialogs()
				m.refreshAccount()
				if m.Account.SignedIn() {
					// Somebody is signed in still: the service left a newer login
					// alone, so there is nothing to show as signed out. (The login
					// state itself is asked, not a counter of this window's.)
					return
				}
				m.sub = account.None("未登录")
				m.subGen++
				m.Host.AccountChanged(false)
			}
		}
	})
}

func (m *Model) redeemCard() {
	if m.redeemBusy {
		return
	}
	m.redeemBusy = true
	code := m.redeem
	gen := m.subGen
	m.async(func(ctx context.Context) func() {
		r := m.Account.Redeem(ctx, code)
		var s account.Subscription
		var check account.SubscriptionCheck
		if r.OK {
			check = m.beginCheck() // asked after the card went through
			s = m.Account.Subscription(ctx)
		}
		return func() {
			m.redeemBusy = false
			m.toast(r.Message)
			if r.OK {
				m.redeem = ""
				if gen == m.subGen { // still the account the card was redeemed for
					m.sub = s
					if m.SubscriptionChanged != nil && s.Subscribed {
						m.SubscriptionChanged(check, true)
					}
				}
				// A card may be what the sign-in's first sync was waiting
				// for (no subscription): sync now, as after a sign-in.
				m.Host.AccountChanged(true)
			}
		}
	})
}

// followSettings updates fields unchanged locally, preserving in-progress edits.
func (m *Model) followSettings() {
	next := m.Prefs.CurrentView()
	cur, old, fresh := reflect.ValueOf(&m.v).Elem(), reflect.ValueOf(m.observed), reflect.ValueOf(next)
	for i := 0; i < cur.NumField(); i++ {
		if reflect.DeepEqual(cur.Field(i).Interface(), old.Field(i).Interface()) {
			cur.Field(i).Set(fresh.Field(i))
		}
	}
	m.observed = next
	m.syncThemePreview()
}

func (m *Model) beginCheck() account.SubscriptionCheck {
	if m.BeginSubscriptionCheck == nil {
		return account.SubscriptionCheck{}
	}
	return m.BeginSubscriptionCheck()
}
