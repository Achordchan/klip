package prefs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"klip/internal/model"
	"klip/internal/settings"
)

type fakeAuto struct {
	on  bool
	err error
}

func (f *fakeAuto) IsEnabled() bool { return f.on }
func (f *fakeAuto) SetEnabled(on bool) error {
	if f.err != nil {
		return f.err
	}
	f.on = on
	return nil
}

func newCtl(t *testing.T) (*Controller, *settings.Manager, *fakeAuto, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	m, _ := settings.Open(path)
	a := &fakeAuto{}
	return &Controller{Settings: m, Autostart: a}, m, a, path
}

func TestOpenShowsDefaults(t *testing.T) {
	c, _, _, _ := newCtl(t)
	v := c.Open()
	if v.Theme.Value != "System" || v.MaxItems != "200" || v.MaxMegabytes != "300" || v.CaptureFileMaxMegabytes != "20" ||
		!v.CaptureText || !v.CaptureImages || !v.CaptureFiles || !v.MergeDuplicates || !v.ExcludePinnedFromLimits ||
		!v.ShelfEnabled || v.ShelfModifier.Value != "Ctrl" || v.StartWithWindows || v.CaptureFileExtensions != DefaultCaptureFileExtensions {
		t.Fatalf("%+v", v)
	}
}

func TestOpenRepairsExtensions(t *testing.T) {
	for name, in := range map[string]string{
		"blank":       "  ",
		"old default": " .PDF, .ppt,.pptx,.doc,.docx,.xls,.xlsx,.txt ",
	} {
		c, m, _, _ := newCtl(t)
		_ = m.Update(func(s *model.Settings) { s.CaptureFileExtensions = in })
		v := c.Open()
		if v.CaptureFileExtensions != DefaultCaptureFileExtensions || m.Get().CaptureFileExtensions != DefaultCaptureFileExtensions {
			t.Errorf("%s: %q / %q", name, v.CaptureFileExtensions, m.Get().CaptureFileExtensions)
		}
	}
	c, m, _, _ := newCtl(t)
	_ = m.Update(func(s *model.Settings) { s.CaptureFileExtensions = ".txt,.pdf" })
	if v := c.Open(); v.CaptureFileExtensions != ".txt,.pdf" {
		t.Fatalf("the user's own list was changed: %q", v.CaptureFileExtensions)
	}
}

func TestOpenSyncsAutostartFromSystem(t *testing.T) {
	c, m, a, _ := newCtl(t)
	a.on = true // 1.0.10 had turned it on
	v := c.Open()
	if !v.StartWithWindows || !m.Get().StartWithWindows {
		t.Fatalf("the system's state is the truth: %+v %v", v, m.Get().StartWithWindows)
	}
	a.on = false // the user removed it in the system settings
	if v := c.Open(); v.StartWithWindows || m.Get().StartWithWindows {
		t.Fatal("not followed")
	}
}

func TestOpenShelfDisabledModifier(t *testing.T) {
	c, m, _, _ := newCtl(t)
	_ = m.Update(func(s *model.Settings) { s.ShelfTriggerModifier = "Disabled" })
	v := c.Open()
	if v.ShelfEnabled || v.ShelfModifier.Value != "Ctrl" {
		t.Fatalf("%+v", v)
	}
	_ = m.Update(func(s *model.Settings) { s.ShelfTriggerModifier = "alt" })
	if v := c.Open(); v.ShelfModifier.Value != "Alt" {
		t.Fatalf("case-insensitive: %+v", v.ShelfModifier)
	}
}

func TestToggles(t *testing.T) {
	c, m, _, path := newCtl(t)
	type tc struct {
		name string
		set  func(bool) Effect
		get  func(model.Settings) bool
	}
	for _, x := range []tc{
		{"text", c.SetCaptureText, func(s model.Settings) bool { return s.CaptureText }},
		{"images", c.SetCaptureImages, func(s model.Settings) bool { return s.CaptureImages }},
		{"files", c.SetCaptureFiles, func(s model.Settings) bool { return s.CaptureFiles }},
		{"merge", c.SetMergeDuplicates, func(s model.Settings) bool { return s.MergeDuplicates }},
		{"pinned", c.SetExcludePinnedFromLimits, func(s model.Settings) bool { return s.ExcludePinnedFromLimits }},
		{"shelf", c.SetShelfEnabled, func(s model.Settings) bool { return s.ShelfEnabled }},
	} {
		if e := x.set(true); e.Changed {
			t.Errorf("%s: setting what is already so is a change", x.name)
		}
		if e := x.set(false); !e.Changed || e.Err != nil || x.get(m.Get()) {
			t.Errorf("%s: off: %+v", x.name, e)
		}
		if e := x.set(false); e.Changed {
			t.Errorf("%s: twice", x.name)
		}
		if e := x.set(true); !e.Changed || !x.get(m.Get()) {
			t.Errorf("%s: on: %+v", x.name, e)
		}
	}
	if e := c.SetTheme("Dark"); !e.Changed || m.Get().Theme != "Dark" {
		t.Errorf("theme: %+v", e)
	}
	if e := c.SetTheme("dark"); e.Changed {
		t.Errorf("theme, same in another case: %+v", e)
	}
	if e := c.SetShelfModifier("Alt"); !e.Changed || m.Get().ShelfTriggerModifier != "Alt" {
		t.Errorf("modifier: %+v", e)
	}
	if e := c.SetCaptureFileExtensions(" .A , .b"); !e.Changed || m.Get().CaptureFileExtensions != " .A , .b" {
		t.Errorf("extensions are kept as typed: %+v", e)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"Theme":"Dark"`) || !strings.Contains(string(data), `"ShelfTriggerModifier":"Alt"`) {
		t.Fatalf("not written: %s", data)
	}
}

func TestStartWithWindows(t *testing.T) {
	c, m, a, _ := newCtl(t)
	if e := c.SetStartWithWindows(true); !e.Changed || e.Err != nil || !a.on || !m.Get().StartWithWindows {
		t.Fatalf("%+v %v", e, a.on)
	}
	if e := c.SetStartWithWindows(true); e.Changed {
		t.Fatal("twice")
	}
	a.err = errors.New("access denied")
	e := c.SetStartWithWindows(false)
	if e.Err == nil || !strings.Contains(e.Err.Error(), "access denied") || !m.Get().StartWithWindows || !a.on {
		t.Fatalf("a failure must leave the setting as it was: %+v on=%v", e, a.on)
	}
}

func TestNumbers(t *testing.T) {
	c, m, _, _ := newCtl(t)
	for _, bad := range []string{"", "abc", "0", "-5", "1.5", "99999999999"} {
		if e := c.SetMaxItems(bad); e.Changed || m.Get().MaxItems != 200 {
			t.Errorf("SetMaxItems(%q): %+v, now %d", bad, e, m.Get().MaxItems)
		}
	}
	if e := c.SetMaxItems(" 50 "); !e.Changed || m.Get().MaxItems != 50 {
		t.Errorf("SetMaxItems: %+v", e)
	}
	if e := c.SetMaxItems("50"); e.Changed {
		t.Errorf("same number: %+v", e)
	}
}

func TestMaxMegabytesBringsFileLimitDown(t *testing.T) {
	c, m, _, _ := newCtl(t) // history 300, file 20
	if e := c.SetMaxMegabytes("10"); !e.Changed || !e.SetText || e.Text != "10" {
		t.Fatalf("%+v", e)
	}
	if st := m.Get(); st.MaxMegabytes != 10 || st.CaptureFileMaxMegabytes != 10 {
		t.Fatalf("%+v", st)
	}
	if e := c.SetMaxMegabytes("500"); !e.Changed || e.SetText {
		t.Fatalf("raising leaves the file limit alone: %+v", e)
	}
	if st := m.Get(); st.MaxMegabytes != 500 || st.CaptureFileMaxMegabytes != 10 {
		t.Fatalf("%+v", st)
	}
	// Not a number: nothing stored, still a toast (C# shows it after every edit).
	if e := c.SetMaxMegabytes("x"); !e.Changed || m.Get().MaxMegabytes != 500 {
		t.Fatalf("%+v", e)
	}
}

func TestCaptureFileMaxIsKeptInRange(t *testing.T) {
	c, m, _, _ := newCtl(t) // history 300
	if e := c.SetCaptureFileMax("0"); e.Changed || !e.SetText || e.Text != "1" || m.Get().CaptureFileMaxMegabytes != 1 {
		t.Fatalf("below 1: %+v %d", e, m.Get().CaptureFileMaxMegabytes)
	}
	if e := c.SetCaptureFileMax("1000"); e.Changed || !e.SetText || e.Text != "300" || m.Get().CaptureFileMaxMegabytes != 300 {
		t.Fatalf("above the history limit: %+v %d", e, m.Get().CaptureFileMaxMegabytes)
	}
	if e := c.SetCaptureFileMax("40"); !e.Changed || e.SetText || m.Get().CaptureFileMaxMegabytes != 40 {
		t.Fatalf("in range: %+v", e)
	}
	if e := c.SetCaptureFileMax("40"); e.Changed {
		t.Fatalf("same: %+v", e)
	}
	if e := c.SetCaptureFileMax("abc"); e.Changed || e.SetText || m.Get().CaptureFileMaxMegabytes != 40 {
		t.Fatalf("not a number: %+v", e)
	}
	// Written back as typed when it is already right but padded: " 7" is 7.
	if e := c.SetCaptureFileMax(" 7"); e.Changed || !e.SetText || e.Text != "7" || m.Get().CaptureFileMaxMegabytes != 7 {
		t.Fatalf("padded: %+v", e)
	}
}

func TestEnablingShelfReplacesDisabledModifier(t *testing.T) {
	c, m, _, _ := newCtl(t)
	_ = m.Update(func(s *model.Settings) { s.ShelfTriggerModifier = "Disabled"; s.ShelfEnabled = true })
	c.SetShelfEnabled(true)
	if got := m.Get().ShelfTriggerModifier; got != "Ctrl" {
		t.Fatalf("modifier = %q, want the one that is shown", got)
	}
}

func TestAutostartReconcilesPortableSetting(t *testing.T) {
	c, m, a, _ := newCtl(t)
	if err := m.Update(func(s *model.Settings) { s.StartWithWindows = true }); err != nil {
		t.Fatal(err)
	}
	if e := c.SetStartWithWindows(true); e.Err != nil || !a.on {
		t.Fatalf("OS entry not enabled: %+v", e)
	}
}

func TestFailedSaveRollsBackOnlyItsOwnFields(t *testing.T) {
	c, m, _, path := newCtl(t)
	base := c.CurrentView()
	// The file cannot be written: a directory stands where it goes.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	// Somebody else (a sync) changes another setting while the save is under
	// way, after its update and before its rollback.
	once := false
	m.OnChange(func(st model.Settings) {
		if once {
			return
		}
		once = true
		_ = m.Update(func(s *model.Settings) { s.MaxItems = 777 })
	})
	draft := base
	draft.CaptureText = !base.CaptureText
	draft.StoreImagesAsWebP = !base.StoreImagesAsWebP
	if err := c.Save(base, draft); err == nil {
		t.Fatal("a save that cannot be written succeeded")
	}
	got := m.Get()
	if got.CaptureText != base.CaptureText || got.StoreImagesAsWebP() != base.StoreImagesAsWebP {
		t.Fatalf("own fields not rolled back: %+v", got)
	}
	if got.MaxItems != 777 {
		t.Fatalf("rollback undid a concurrent change: MaxItems %d", got.MaxItems)
	}
}

func TestSaveValidatesLimitsMergedWithNewerSettings(t *testing.T) {
	c, m, _, _ := newCtl(t)
	base := c.CurrentView()
	// A sync lowers the total limit after the window read the settings.
	_ = m.Update(func(s *model.Settings) { s.MaxMegabytes = 50 })
	draft := base
	draft.CaptureFileMaxMegabytes = "100"
	if err := c.Save(base, draft); err == nil {
		t.Fatal("a file limit above the newer total limit was saved")
	}
	if got := m.Get(); got.CaptureFileMaxMegabytes != 20 || got.MaxMegabytes != 50 {
		t.Fatalf("settings changed: %d / %d", got.CaptureFileMaxMegabytes, got.MaxMegabytes)
	}
	// An unrelated edit still saves while the limits stay as they are.
	draft = c.CurrentView()
	next := draft
	next.CaptureText = !draft.CaptureText
	if err := c.Save(draft, next); err != nil {
		t.Fatal(err)
	}
}

func TestSaveRechecksLimitsUnderTheLock(t *testing.T) {
	c, m, a, _ := newCtl(t)
	base := c.CurrentView()
	// The total limit is lowered between the first check and the update: the
	// autostart change, which comes in between, does it.
	a2 := &raceAuto{fakeAuto: a, race: func() { _ = m.Update(func(s *model.Settings) { s.MaxMegabytes = 50 }) }}
	c.Autostart = a2
	draft := base
	draft.StartWithWindows = !base.StartWithWindows
	draft.CaptureFileMaxMegabytes = "100"
	if err := c.Save(base, draft); err == nil {
		t.Fatal("a file limit above the newer total limit was saved")
	}
	if got := m.Get(); got.CaptureFileMaxMegabytes != 20 || got.StartWithWindows != base.StartWithWindows {
		t.Fatalf("settings changed: %+v", got)
	}
	if a.on != base.StartWithWindows {
		t.Fatal("autostart not rolled back")
	}
}

type raceAuto struct {
	*fakeAuto
	race func()
}

func (r *raceAuto) SetEnabled(on bool) error {
	if r.race != nil {
		r.race()
		r.race = nil
	}
	return r.fakeAuto.SetEnabled(on)
}

func TestSaveLeavesUntouchedNumbersAlone(t *testing.T) {
	c, m, _, _ := newCtl(t)
	_ = m.Update(func(s *model.Settings) { s.MaxItems = 2147483647 }) // "no limit", set elsewhere
	base := c.CurrentView()
	draft := base
	draft.CaptureText = !base.CaptureText
	if err := c.Save(base, draft); err != nil {
		t.Fatalf("an unrelated edit failed on an untouched number: %v", err)
	}
	if got := m.Get(); got.MaxItems != 2147483647 || got.CaptureText == base.CaptureText {
		t.Fatalf("settings %+v", got)
	}
	// A number the window changes is still checked.
	base = c.CurrentView()
	draft = base
	draft.MaxItems = "0"
	if err := c.Save(base, draft); err == nil {
		t.Fatal("an invalid edited number was saved")
	}
}

// A new shortcut is registered first and the old one let go only after the
// settings are written; a combination that cannot be had fails the save and
// changes nothing; a save failing after the switch takes the new one away.
func TestSaveSwitchesShortcut(t *testing.T) {
	var log []string
	switcher := func(fail error) func(string) (func(), func(), error) {
		return func(acc string) (func(), func(), error) {
			log = append(log, "switch "+acc)
			if fail != nil {
				return nil, nil, fail
			}
			return func() { log = append(log, "commit") }, func() { log = append(log, "abort") }, nil
		}
	}

	c, m, _, _ := newCtl(t)
	c.SwitchShortcut = switcher(nil)
	base := c.Open()
	draft := base
	draft.GlobalShortcut = "Cmd+Shift+V"
	if err := c.Save(base, draft); err != nil {
		t.Fatal(err)
	}
	if m.Get().GlobalShortcut() != "Cmd+Shift+V" || strings.Join(log, ",") != "switch Cmd+Shift+V,commit" {
		t.Fatalf("%q %q", m.Get().GlobalShortcut(), log)
	}

	// Another setting alone does not touch the shortcut.
	log = nil
	base = c.CurrentView()
	draft = base
	draft.CaptureText = !base.CaptureText
	if err := c.Save(base, draft); err != nil || len(log) != 0 {
		t.Fatalf("%v %q", err, log)
	}

	// Taken: nothing is written.
	log = nil
	c.SwitchShortcut = switcher(errors.New("taken"))
	base = c.CurrentView()
	draft = base
	draft.GlobalShortcut = "Ctrl+Alt+K"
	draft.CaptureText = !base.CaptureText
	if err := c.Save(base, draft); err == nil || err.Error() != "taken" {
		t.Fatalf("err %v", err)
	}
	if got := m.Get(); got.GlobalShortcut() != "Cmd+Shift+V" || got.CaptureText != base.CaptureText {
		t.Fatalf("written although the shortcut was taken: %q", got.GlobalShortcut())
	}

	// An invalid number fails before the shortcut is touched.
	log = nil
	c.SwitchShortcut = switcher(nil)
	base = c.CurrentView()
	draft = base
	draft.GlobalShortcut = ""
	draft.MaxMegabytes = "1"
	draft.CaptureFileMaxMegabytes = "5" // more than the maximum: invalid
	if err := c.Save(base, draft); err == nil || len(log) != 0 {
		t.Fatalf("an invalid save: %v %q", err, log)
	}

	// The switch worked but the save fails afterwards: the new one goes.
	log = nil
	c2, m2, auto, _ := newCtl(t)
	c2.SwitchShortcut = switcher(nil)
	auto.err = errors.New("no autostart")
	base = c2.Open()
	draft = base
	draft.GlobalShortcut = "Cmd+Shift+V"
	draft.StartWithWindows = !base.StartWithWindows
	if err := c2.Save(base, draft); err == nil {
		t.Fatal("a failing save succeeded")
	}
	if strings.Join(log, ",") != "switch Cmd+Shift+V,abort" || m2.Get().GlobalShortcut() != "" {
		t.Fatalf("%q %q", log, m2.Get().GlobalShortcut())
	}
}
