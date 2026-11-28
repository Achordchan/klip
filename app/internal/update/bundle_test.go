package update

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAppBundle(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/Klip.app/Contents/MacOS/Klip":                                "/Applications/Klip.app",
		"/Users/me/Applications/Klip.app/Contents/MacOS/Klip":                       "/Users/me/Applications/Klip.app",
		"/private/var/folders/x/AppTranslocation/AB/d/Klip.app/Contents/MacOS/Klip": "",
		"/tmp/go-build123/b001/exe/klip":                                            "",
		"/Applications/Klip/Contents/MacOS/Klip":                                    "",
		"":                                                                          "",
	} {
		got, ok := AppBundle(exe)
		if got != want || ok != (want != "") {
			t.Errorf("AppBundle(%q) = %q, %v; want %q", exe, got, ok, want)
		}
	}
	if !selfUpdates("windows", `C:\Klip\Klip.exe`) || !selfUpdates("darwin", "/Applications/Klip.app/Contents/MacOS/Klip") ||
		selfUpdates("darwin", "/tmp/go-build/klip") || selfUpdates("linux", "/opt/klip/klip") {
		t.Fatal("selfUpdates")
	}
}

func needMac(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("application bundles are macOS")
	}
}

// makeBundle makes a Klip.app of version in dir, signed ad hoc as the
// release is, whose program writes its version to marker when started.
func makeBundle(t *testing.T, dir, version, id string) string {
	t.Helper()
	app := filepath.Join(dir, "Klip.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "Klip"), []byte("#!/bin/sh\necho "+version+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + id + `</string>
<key>CFBundleExecutable</key><string>Klip</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>` + version + `</string>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--deep", "--sign", "-", app).CombinedOutput(); err != nil {
		t.Fatalf("codesign: %v %s", err, out)
	}
	return app
}

func zipBundle(t *testing.T, app string) string {
	t.Helper()
	z := filepath.Join(t.TempDir(), "Klip.zip")
	if out, err := exec.Command("/usr/bin/ditto", "-c", "-k", "--keepParent", app, z).CombinedOutput(); err != nil {
		t.Fatalf("ditto: %v %s", err, out)
	}
	return z
}

func bundleVersion(t *testing.T, app string) string {
	t.Helper()
	v, err := plistValue(app, "CFBundleShortVersionString")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPrepareBundle(t *testing.T) {
	needMac(t)
	good := zipBundle(t, makeBundle(t, t.TempDir(), "1.0.13", BundleID))
	prep, err := prepareBundle(Info{Version: "1.0.13"}, good, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if bundleVersion(t, prep.AppBundle) != "1.0.13" || prep.Manifest != nil {
		t.Fatalf("%+v", prep)
	}
	st, err := os.Stat(filepath.Join(prep.AppBundle, "Contents", "MacOS", "Klip"))
	if err != nil || st.Mode().Perm()&0o100 == 0 {
		t.Fatalf("the program lost its mode: %v %v", st.Mode(), err)
	}

	for name, z := range map[string]string{
		"another version": good,
		"another app":     zipBundle(t, makeBundle(t, t.TempDir(), "1.0.14", "com.example.other")),
	} {
		root := t.TempDir()
		if _, err := prepareBundle(Info{Version: "1.0.14"}, z, root); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if ents, _ := os.ReadDir(root); len(ents) != 0 {
			t.Errorf("%s: staging left behind", name)
		}
	}

	// Changed after it was signed: the signature says so.
	app := makeBundle(t, t.TempDir(), "1.0.15", BundleID)
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "Klip"), []byte("#!/bin/sh\necho evil\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareBundle(Info{Version: "1.0.15"}, zipBundle(t, app), t.TempDir()); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("a damaged bundle: %v", err)
	}
}

type bundleRig struct {
	target, staged, backup, result string
	opened                         []string
	alerts                         []string
	plan                           Plan
}

func newBundleRig(t *testing.T) *bundleRig {
	t.Helper()
	apps := t.TempDir()
	r := &bundleRig{}
	r.target = makeBundle(t, apps, "1.0.12", BundleID)
	r.staged = makeBundle(t, t.TempDir(), "1.0.13", BundleID)
	root := t.TempDir()
	r.backup = filepath.Join(root, "backups", "1.0.13-x")
	r.result = filepath.Join(root, "result.json")
	r.plan = Plan{InstallDir: r.target, NewBundle: r.staged, BackupDir: r.backup, LogPath: filepath.Join(root, "log.txt"),
		Version: "1.0.13", ResultPath: r.result}
	return r
}

func (r *bundleRig) hooks(t *testing.T, open func(app string) error) Hooks {
	return Hooks{
		WaitExit: func(int, time.Duration) bool { return true },
		Sleep:    func(time.Duration) {},
		OpenApp: func(app string) error {
			r.opened = append(r.opened, bundleVersion(t, app))
			return open(app)
		},
		Alert: func(title, msg string) { r.alerts = append(r.alerts, title+": "+msg) },
	}
}

func (r *bundleRig) leftovers(t *testing.T) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(filepath.Dir(r.target), ".Klip-update-*"))
	return m
}

func TestRunBundlePlanSwapsAndKeepsTheOld(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	if err := RunPlan(r.plan, r.hooks(t, func(string) error { return nil })); err != nil {
		t.Fatal(err)
	}
	if bundleVersion(t, r.target) != "1.0.13" || bundleVersion(t, filepath.Join(r.backup, "Klip.app")) != "1.0.12" {
		t.Fatal("not swapped, or the old one not kept")
	}
	if err := verifySignature(r.target); err != nil {
		t.Fatalf("the new bundle is not whole: %v", err)
	}
	res, _ := ReadResult(r.result)
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.result), "bundle-swap.json")); !os.IsNotExist(err) {
		t.Fatal("the record of the swap is left")
	}
	if res == nil || !res.OK || len(r.opened) != 1 || r.opened[0] != "1.0.13" || len(r.alerts) != 0 || len(r.leftovers(t)) != 0 {
		t.Fatalf("result %+v, opened %q, alerts %q, left %q", res, r.opened, r.alerts, r.leftovers(t))
	}
}

func TestRunBundlePlanSwapsBackWhenTheNewOneDoesNotStart(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	err := RunPlan(r.plan, r.hooks(t, func(app string) error {
		if v, _ := plistValue(app, "CFBundleShortVersionString"); v == "1.0.13" {
			return errors.New("cannot be opened")
		}
		return nil
	}))
	if err == nil {
		t.Fatal("no error")
	}
	if bundleVersion(t, r.target) != "1.0.12" || len(r.leftovers(t)) != 0 {
		t.Fatalf("old one not back: %s, left %q", bundleVersion(t, r.target), r.leftovers(t))
	}
	res, _ := ReadResult(r.result)
	if res == nil || res.OK || !res.RolledBack || strings.Join(r.opened, ",") != "1.0.13,1.0.12" || len(r.alerts) != 1 {
		t.Fatalf("result %+v, opened %q, alerts %q", res, r.opened, r.alerts)
	}
}

func TestRunBundlePlanSwapFailureChangesNothing(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	h := r.hooks(t, func(string) error { return nil })
	h.Swap = func(a, b string) error { return errors.New("operation not permitted") }
	r.plan.Quiet = true
	if err := RunPlan(r.plan, h); err == nil {
		t.Fatal("no error")
	}
	if bundleVersion(t, r.target) != "1.0.12" || len(r.leftovers(t)) != 0 {
		t.Fatal("changed")
	}
	res, _ := ReadResult(r.result)
	// Quiet: nothing is shown, the old version is started again (quietly).
	if res == nil || res.OK || !res.RolledBack || strings.Join(r.opened, ",") != "1.0.12" || len(r.alerts) != 0 {
		t.Fatalf("result %+v, opened %q, alerts %q", res, r.opened, r.alerts)
	}
}

// A quiet install whose program exited without committing to it (the user
// quit it) changes nothing and starts nothing.
func TestRunBundlePlanNeedsTheCommit(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	r.plan.Quiet, r.plan.CommitFile = true, filepath.Join(t.TempDir(), "commit.json")
	if err := RunPlan(r.plan, r.hooks(t, func(string) error { return nil })); !errors.Is(err, errNotCommitted) {
		t.Fatalf("err %v", err)
	}
	if bundleVersion(t, r.target) != "1.0.12" || len(r.opened) != 0 {
		t.Fatal("installed without the commit")
	}
}

// The coordinator of a Mac: the bundle's folder decides whether it updates
// by itself, nothing is written to find out, and the helper is given the
// plan of a bundle.
func TestCoordinatorOfABundle(t *testing.T) {
	needMac(t)
	apps := t.TempDir()
	app := makeBundle(t, apps, "1.0.12", BundleID)
	exe := filepath.Join(app, "Contents", "MacOS", "Klip")
	var planPath string
	c := NewCoordinator(&Client{Current: "1.0.12"}, t.TempDir(), exe, func() {})
	c.StartHelper = func(_, plan string) error { planPath = plan; return nil }
	if !c.Supported || !c.installDirWritable() {
		t.Fatal("a bundle in a folder of the user's is updated by itself")
	}
	before, _ := os.ReadDir(filepath.Join(app, "Contents", "MacOS"))
	staged := makeBundle(t, t.TempDir(), "1.0.13", BundleID)
	if err := c.startPackage(&Prepared{Version: "1.0.13", AppBundle: staged}, ""); err != nil {
		t.Fatal(err)
	}
	p, err := ReadPlan(planPath)
	if err != nil || p.InstallDir != app || p.NewBundle != staged || p.Quiet || p.StartedFile != c.StartedPath() {
		t.Fatalf("%+v %v", p, err)
	}
	after, _ := os.ReadDir(filepath.Join(app, "Contents", "MacOS"))
	if len(after) != len(before) {
		t.Fatal("something was written into the bundle")
	}

	// A folder this user may not change: no update by itself, and a
	// mandatory one does not shut the program.
	if err := os.Chmod(apps, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(apps, 0o755)
	if c.installDirWritable() {
		t.Fatal("a read-only folder taken for writable")
	}
	c.state.Info = &Info{Version: "1.0.13", Mandatory: true, PackageKind: "zip", PackageRuntime: CurrentRuntime(), PackageURL: "https://x/y.zip", PackageSHA256: "AA"}
	if c.MustUpdate() != nil || c.autoEligible(c.state.Info) {
		t.Fatal("a Mac that cannot be updated is held to it")
	}
}

// The new bundle on another volume (it cannot be moved, only read): it is
// copied beside the program, whole, and swapped in; a failure names the
// download.
func TestRunBundlePlanCopiesFromAnotherVolume(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	parent := filepath.Dir(r.staged)
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(parent, 0o755)
	if err := RunPlan(r.plan, r.hooks(t, func(string) error { return nil })); err != nil {
		t.Fatal(err)
	}
	if bundleVersion(t, r.target) != "1.0.13" || verifySignature(r.target) != nil || len(r.leftovers(t)) != 0 {
		t.Fatal("not copied whole and swapped in")
	}

	r = newBundleRig(t)
	r.plan.ManualURL = "https://example.com/Klip-1.0.13-mac-arm64.zip"
	h := r.hooks(t, func(string) error { return nil })
	h.Swap = func(a, b string) error { return errors.New("operation not permitted") }
	_ = RunPlan(r.plan, h)
	if len(r.alerts) != 1 || !strings.Contains(r.alerts[0], r.plan.ManualURL) {
		t.Fatalf("the failure does not name the download: %q", r.alerts)
	}
}

// A stray bundle of an earlier update cut short is removed by the next
// update's helper; a start of Klip (CleanOld) leaves it, as it may be the old
// bundle the helper that just started it is moving to the backups.
func TestStrayBundlesAreTheHelpersToRemove(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	stray := filepath.Join(filepath.Dir(r.target), ".Klip-update-0000.app")
	if err := os.MkdirAll(filepath.Join(stray, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := NewCoordinator(&Client{Current: "1.0.12"}, t.TempDir(), filepath.Join(r.target, "Contents", "MacOS", "Klip"), func() {})
	c.CleanOld()
	if _, err := os.Stat(stray); err != nil {
		t.Fatal("a start of Klip removed a bundle beside it")
	}
	if err := RunPlan(r.plan, r.hooks(t, func(string) error { return nil })); err != nil {
		t.Fatal(err)
	}
	if len(r.leftovers(t)) != 0 {
		t.Fatalf("left %q", r.leftovers(t))
	}
}

// The backups on another volume: the old bundle is copied there whole, and
// only then removed beside the program.
func TestOldBundleIsCopiedToBackupsOnAnotherVolume(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	h := r.hooks(t, func(string) error { return nil })
	h.Rename = func(src, dst string) error {
		if strings.HasPrefix(dst, r.backup) {
			return &os.LinkError{Op: "rename", Old: src, New: dst, Err: errors.New("cross-device link")}
		}
		return os.Rename(src, dst)
	}
	if err := RunPlan(r.plan, h); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(r.backup, "Klip.app")
	if bundleVersion(t, kept) != "1.0.12" || verifySignature(kept) != nil || len(r.leftovers(t)) != 0 {
		t.Fatalf("old bundle not copied whole to the backups, or left beside: %q", r.leftovers(t))
	}
}

// A volume without the atomic swap: refused, nothing renamed.
func TestSwapWithoutAtomicSwapIsRefused(t *testing.T) {
	needMac(t)
	old := renameSwap
	renameSwap = func(string, string) error { return errNotSupported }
	defer func() { renameSwap = old }()
	a, b := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(a, "a"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := swapPaths(a, b); err == nil {
		t.Fatal("swapped without the atomic swap")
	}
	if _, err := os.Stat(filepath.Join(a, "a")); err != nil {
		t.Fatal("renamed all the same")
	}
}

// The new version is kept only once it says it started; one the system
// launched but that never says so is ended, and the old one put back.
func TestRunBundlePlanWaitsForTheNewVersion(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	r.plan.StartedFile = filepath.Join(t.TempDir(), "started.json")
	if err := os.WriteFile(r.plan.StartedFile, []byte(`{"version":"1.0.13"}`), 0o644); err != nil {
		t.Fatal(err) // a word left by an earlier start: it must not count
	}
	var stopped []string
	h := r.hooks(t, func(string) error { return nil })
	h.WaitStarted = func(path, version string) bool {
		return waitStarted(path, version, time.Second, func(time.Duration) {})
	}
	h.StopApp = func(app string) error { stopped = append(stopped, bundleVersion(t, app)); return nil }
	if err := RunPlan(r.plan, h); err == nil {
		t.Fatal("kept a version that never started")
	}
	res, _ := ReadResult(r.result)
	if bundleVersion(t, r.target) != "1.0.12" || strings.Join(stopped, ",") != "1.0.13" || res == nil || !res.RolledBack ||
		strings.Join(r.opened, ",") != "1.0.13,1.0.12" || len(r.leftovers(t)) != 0 {
		t.Fatalf("target %s, stopped %q, result %+v, opened %q", bundleVersion(t, r.target), stopped, res, r.opened)
	}

	// The new version says it started: kept.
	r = newBundleRig(t)
	c := &Coordinator{Client: &Client{Current: "1.0.13"}, Root: t.TempDir()}
	r.plan.StartedFile = c.StartedPath()
	h = r.hooks(t, func(string) error { return c.AcknowledgeStart() })
	h.WaitStarted = func(path, version string) bool {
		return waitStarted(path, version, time.Second, func(time.Duration) {})
	}
	h.StopApp = func(string) error { t.Fatal("stopped a version that started"); return nil }
	if err := RunPlan(r.plan, h); err != nil || bundleVersion(t, r.target) != "1.0.13" {
		t.Fatalf("%v %s", err, bundleVersion(t, r.target))
	}
}

// Two helpers never work on the installation at once: the second finds the
// lock held and changes nothing.
func TestBundleHelpersAreOneAtATime(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	release, err := holdUpdateExclusion(filepath.Dir(r.target))
	if err != nil {
		t.Fatal(err)
	}
	err = RunPlan(r.plan, r.hooks(t, func(string) error { return nil }))
	release()
	if !errors.Is(err, errUpdateBusy) || bundleVersion(t, r.target) != "1.0.12" || len(r.opened) != 0 {
		t.Fatalf("err %v, target %s, opened %q", err, bundleVersion(t, r.target), r.opened)
	}
	if err := RunPlan(r.plan, r.hooks(t, func(string) error { return nil })); err != nil {
		t.Fatalf("the lock was not given back: %v", err)
	}
}

// The processes of a program are told by its path as it is: a folder with
// parentheses, or a dot that a pattern would take for any character.
func TestMatchPIDsIsLiteral(t *testing.T) {
	exe := "/Volumes/External (SSD)/Applications/Klip.app/Contents/MacOS/Klip"
	ps := "  12 " + exe + "\n  13 /Volumes/External (SSD)/Applications/KlipXapp/Contents/MacOS/Klip\n  14 " + exe + "\n" +
		"  15 /Applications/Klip.app/Contents/MacOS/Klip\n  16 " + exe + "-helper\n"
	if got := matchPIDs(ps, exe, 14); len(got) != 1 || got[0] != 12 {
		t.Fatalf("%v", got)
	}
}

// Replacing a bundle needs its folder, not the bundle itself, writable; and
// in a sticky folder, the bundle must be this user's.
func TestCanRenameIn(t *testing.T) {
	needMac(t)
	dir := t.TempDir()
	app := makeBundle(t, dir, "1.0.12", BundleID)
	if err := os.Chmod(app, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(app, 0o755)
	if !canRenameIn(dir, app) {
		t.Fatal("a read-only bundle in a writable folder can be replaced")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if canRenameIn(dir, app) {
		t.Fatal("a folder that cannot be written")
	}
}

// A new version that does not start and cannot be ended: the old files go
// back, but the old version is not started beside it.
func TestRunBundlePlanDoesNotStartBesideAVersionThatWillNotEnd(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	c := &Coordinator{Client: &Client{Current: "1.0.13"}, Root: t.TempDir()}
	r.plan.StartedFile = c.StartedPath()
	h := r.hooks(t, func(string) error { return nil })
	h.WaitStarted = func(string, string) bool { return false }
	h.StopApp = func(string) error { return errors.New("does not end") }
	if err := RunPlan(r.plan, h); err == nil {
		t.Fatal("no error")
	}
	res, _ := ReadResult(r.result)
	if bundleVersion(t, r.target) != "1.0.12" || strings.Join(r.opened, ",") != "1.0.13" || res == nil || !res.RolledBack || len(r.alerts) != 1 {
		t.Fatalf("target %s, opened %q, result %+v, alerts %q", bundleVersion(t, r.target), r.opened, res, r.alerts)
	}
}

// The lock of a shared folder is never opened through a link, and never
// changes what a link points to.
func TestUpdateLockRefusesALink(t *testing.T) {
	needMac(t)
	dir := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, ".Klip-update.lock")); err != nil {
		t.Fatal(err)
	}
	if release, err := holdUpdateExclusion(dir); err == nil {
		release()
		t.Fatal("locked through a link")
	}
	if st, _ := os.Stat(secret); st.Mode().Perm() != 0o600 {
		t.Fatalf("the link's target became %v", st.Mode().Perm())
	}
	// A plain lock another account made: used as it is.
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, ".Klip-update.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := holdUpdateExclusion(dir2)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if st, _ := os.Stat(filepath.Join(dir2, ".Klip-update.lock")); st.Mode().Perm() != 0o600 {
		t.Fatal("the mode of a lock not made here was changed")
	}
}

// The new bundle is checked again beside the program, before the swap: one
// damaged while it waited is not installed, and the old one stays.
func TestRunBundlePlanChecksTheBundleAgain(t *testing.T) {
	needMac(t)
	r := newBundleRig(t)
	if err := os.WriteFile(filepath.Join(r.staged, "Contents", "MacOS", "Klip"), []byte("#!/bin/sh\necho damaged\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RunPlan(r.plan, r.hooks(t, func(string) error { return nil })); err == nil || !strings.Contains(err.Error(), "not whole") {
		t.Fatalf("err %v", err)
	}
	if bundleVersion(t, r.target) != "1.0.12" || len(r.leftovers(t)) != 0 || strings.Join(r.opened, ",") != "1.0.12" {
		t.Fatalf("target %s, left %q, opened %q", bundleVersion(t, r.target), r.leftovers(t), r.opened)
	}
}

// A helper that exits before it is ready (it could not have the update
// lock) is known at once, and the program is not told to quit for it.
func TestHelperThatExitsEarlyIsNoHelper(t *testing.T) {
	needMac(t)
	app := makeBundle(t, t.TempDir(), "1.0.12", BundleID) // its program exits at once
	quit := false
	c := NewCoordinator(&Client{Current: "1.0.12"}, t.TempDir(), filepath.Join(app, "Contents", "MacOS", "Klip"), func() { quit = true })
	started := time.Now()
	err := c.startPackage(&Prepared{Version: "1.0.13", AppBundle: makeBundle(t, t.TempDir(), "1.0.13", BundleID)}, "")
	if err == nil || !strings.Contains(err.Error(), "exited before it was ready") || time.Since(started) > 5*time.Second || quit {
		t.Fatalf("err %v after %v, quit %v", err, time.Since(started), quit)
	}
}

// A swap a helper could not see through is settled at the next start: by
// the new version, which keeps it and puts the old bundle in the backups; by
// the old one, for which what is beside it is a leftover; and not while a
// helper holds the lock.
func TestRecoverBundleSwap(t *testing.T) {
	needMac(t)
	setup := func(t *testing.T, running string) (*Coordinator, string, string) {
		apps := t.TempDir()
		target := makeBundle(t, apps, "1.0.13", BundleID)
		oldDir := t.TempDir()
		old := filepath.Join(apps, ".Klip-update-abcd.app")
		if err := os.Rename(makeBundle(t, oldDir, "1.0.12", BundleID), old); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		if err := writeJSON(filepath.Join(root, "bundle-swap.json"), bundleJournal{Target: target, Old: old, Version: "1.0.13"}); err != nil {
			t.Fatal(err)
		}
		c := &Coordinator{Client: &Client{Current: running}, Root: root, Exe: filepath.Join(target, "Contents", "MacOS", "Klip"), Supported: true}
		return c, old, root
	}

	c, old, root := setup(t, "1.0.13")
	if err := c.RecoverBundleSwap(); err != nil {
		t.Fatal(err)
	}
	kept, _ := filepath.Glob(filepath.Join(root, "backups", "*", "Klip.app"))
	if _, err := os.Stat(old); !os.IsNotExist(err) || len(kept) != 1 || bundleVersion(t, kept[0]) != "1.0.12" {
		t.Fatalf("new version: old %v, kept %q", err, kept)
	}
	if _, err := os.Stat(filepath.Join(root, "bundle-swap.json")); !os.IsNotExist(err) {
		t.Fatal("record left")
	}

	c, old, root = setup(t, "1.0.12")
	_ = c.RecoverBundleSwap()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old version: the leftover is still there")
	}

	c, old, root = setup(t, "1.0.13")
	release, err := holdUpdateExclusion(filepath.Dir(old))
	if err != nil {
		t.Fatal(err)
	}
	_ = c.RecoverBundleSwap()
	release()
	if _, err := os.Stat(old); err != nil {
		t.Fatal("settled under a helper at work")
	}
	if _, err := os.Stat(filepath.Join(root, "bundle-swap.json")); err != nil {
		t.Fatal("the helper's record was taken")
	}
}

// A volume that cannot swap two folders in one step (not APFS): the bundle
// there is updated by hand, and a mandatory version does not hold it.
func TestBundleOnAVolumeWithoutTheSwapIsUpdatedByHand(t *testing.T) {
	needMac(t)
	app := makeBundle(t, t.TempDir(), "1.0.12", BundleID)
	c := NewCoordinator(&Client{Current: "1.0.12"}, t.TempDir(), filepath.Join(app, "Contents", "MacOS", "Klip"), func() {})
	c.state.Info = &Info{Version: "1.0.13", Mandatory: true, PackageKind: "zip", PackageRuntime: CurrentRuntime(), PackageURL: "https://x/y.zip", PackageSHA256: "AA"}
	if !c.installDirWritable() || c.MustUpdate() == nil {
		t.Fatal("an APFS folder of the user's")
	}
	no := false
	setAtomicSwapForTest(&no)
	defer setAtomicSwapForTest(nil)
	if c.installDirWritable() || c.MustUpdate() != nil || c.autoEligible(c.state.Info) {
		t.Fatal("held to an update it cannot install")
	}
}
