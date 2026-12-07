package prefswin

import "github.com/egoist/mygo/ui"

// live is what the view follows: a revision that moves with each change
// of the model's fields, and the values of the controls, each tied to the
// field it edits.
type live struct {
	rev   *ui.Signal[int]
	tab   *ui.Signal[int]
	toast *ui.Signal[string]
	// the two choices, by the name shown; a choice changes the whole option
	// (prefs.Option), not only its name, so they are not tied as the others
	theme, shelfModifier *ui.Signal[string]

	strs  map[*string]*ui.Signal[string]
	bools map[*bool]*ui.Signal[bool]
}

func (m *Model) signals() *live {
	if m.live == nil {
		m.live = &live{
			rev:           ui.NewSignal(0),
			tab:           ui.NewSignal(0),
			toast:         ui.NewSignal(m.toastMsg),
			theme:         ui.NewSignal(m.v.Theme.Display),
			shelfModifier: ui.NewSignal(m.v.ShelfModifier.Display),
			strs:          map[*string]*ui.Signal[string]{},
			bools:         map[*bool]*ui.Signal[bool]{},
		}
	}
	return m.live
}

// watch makes the binding or the memo calling it follow the model.
func (m *Model) watch() { m.signals().rev.Get() }

// changed has the window show the fields as they are now: the controls get
// their fields' values, the queued messages show, and what follows the
// model runs again. On the window's thread.
func (m *Model) changed() {
	l := m.signals()
	for p, sig := range l.strs {
		sig.Set(*p)
	}
	for p, sig := range l.bools {
		sig.Set(*p)
	}
	l.theme.Set(m.v.Theme.Display)
	l.shelfModifier.Set(m.v.ShelfModifier.Display)
	for _, msg := range m.takeToasts() {
		m.showToast(msg)
	}
	l.rev.Set(l.rev.Peek() + 1)
}

// do is a handler of the view: f, then changed.
func (m *Model) do(f func()) func() {
	return func() {
		f()
		m.changed()
	}
}

// text is the value of an input that edits the field at p: the user's
// typing goes to the field, and the field, changed elsewhere, to the input.
func (m *Model) text(p *string) *ui.Signal[string] {
	l := m.signals()
	if sig, ok := l.strs[p]; ok {
		return sig
	}
	sig := ui.NewSignal(*p)
	l.strs[p] = sig
	return sig
}

// flag is text for a check box.
func (m *Model) flag(p *bool) *ui.Signal[bool] {
	l := m.signals()
	if sig, ok := l.bools[p]; ok {
		return sig
	}
	sig := ui.NewSignal(*p)
	l.bools[p] = sig
	return sig
}

// showToast puts msg up at the bottom of the window, for toastFor (only
// shown, not timed, before the view is made).
func (m *Model) showToast(msg string) {
	m.toastMsg = msg
	m.signals().toast.Set(msg)
	if m.toastCancel != nil {
		m.toastCancel()
		m.toastCancel = nil
	}
	if m.ctx == nil {
		return
	}
	m.toastCancel = m.ctx.After(toastFor, func() {
		m.toastCancel = nil
		m.toastMsg = ""
		m.signals().toast.Set("")
	})
}
