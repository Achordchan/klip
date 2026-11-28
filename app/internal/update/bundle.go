package update

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// The update of macOS. The program there is an application bundle,
// Klip.app, sealed by its signature: files are not laid over it one by one
// as on Windows. The release's zip of the bundle (tools/package_mac.sh) is
// unpacked and checked in the background, and once the program has quit
// the helper puts the new bundle in the old one's place in one step (an
// atomic swap of the two folders), starts it, and keeps the old one as the
// backup. A failure before the swap changes nothing; a new bundle that does
// not start is swapped back.

// BundleID is the bundle identifier of Klip.app. The end-to-end test of
// updates builds its Klip under an identifier of its own (-X), so that macOS
// does not take it for the Klip the user runs.
var BundleID = "com.achordchan.klip"

// bundleExe is the program inside the bundle.
const bundleExe = "Klip"

// AppBundle is the application bundle the program at exe runs from: the
// folder ending in .app of .../X.app/Contents/MacOS/exe. ok is false for a
// program outside a bundle (a build of go run), and for a bundle macOS runs
// from a translocated copy (an app started from the folder it was downloaded
// to, which the system mounts read-only somewhere else): neither is the
// installation to update.
func AppBundle(exe string) (bundle string, ok bool) {
	if strings.TrimSpace(exe) == "" {
		return "", false
	}
	// A path of macOS, whatever system reads it (the tests run everywhere).
	macos := path.Dir(exe)
	contents := path.Dir(macos)
	app := path.Dir(contents)
	if path.Base(macos) != "MacOS" || path.Base(contents) != "Contents" || !strings.HasSuffix(app, ".app") {
		return "", false
	}
	if strings.Contains(app, "/AppTranslocation/") {
		return "", false
	}
	return app, true
}

// isMacRuntime says whether a package runtime is a macOS one (the zip of
// a bundle, not a package with a file list).
func isMacRuntime(rt string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(rt)), "osx-")
}

// prepareBundle unpacks the zip of a bundle into a new folder under
// stagingRoot and checks what came out: one Klip.app, ours (its bundle
// identifier), of the version the manifest names, with its program, whole
// as its signature says. The zip itself was checked against the checksum
// of the signed manifest: that is what says it is ours; the signature of a
// bundle signed ad hoc only says it is not damaged.
func prepareBundle(info Info, zipPath, stagingRoot string) (prep *Prepared, err error) {
	var id [16]byte
	_, _ = rand.Read(id[:])
	staging := filepath.Join(stagingRoot, info.Version+"-"+hex.EncodeToString(id[:]))
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := unpackBundle(zipPath, staging); err != nil {
		return nil, fmt.Errorf("unpack: %w", err)
	}
	app := filepath.Join(staging, "Klip.app")
	if st, err := os.Lstat(app); err != nil || !st.IsDir() {
		return nil, errors.New("package has no Klip.app")
	}
	if err := checkBundle(app, info.Version); err != nil {
		return nil, err
	}
	return &Prepared{Version: info.Version, PackagePath: zipPath, StagingPath: staging, AppBundle: app}, nil
}

// checkBundle checks that app is Klip of version.
func checkBundle(app, version string) error {
	id, err := plistValue(app, "CFBundleIdentifier")
	if err != nil {
		return fmt.Errorf("bundle identifier: %w", err)
	}
	if id != BundleID {
		return errors.New("package is not Klip: " + id)
	}
	ver, err := plistValue(app, "CFBundleShortVersionString")
	if err != nil {
		return fmt.Errorf("bundle version: %w", err)
	}
	if !strings.EqualFold(NormalizeVersion(ver), NormalizeVersion(version)) {
		return errors.New("package version mismatch: " + ver)
	}
	st, err := os.Stat(filepath.Join(app, "Contents", "MacOS", bundleExe))
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o100 == 0 {
		return errors.New("package program missing or not executable")
	}
	return verifySignature(app)
}

// runBundlePlan is the helper of a macOS update, once the program is gone:
// the new bundle is put beside the old one (moved, or copied when the update
// folder is on another volume), the two are swapped, and the new one is
// started; the old one is kept in the backup folder. Anything that fails
// before the swap leaves the old bundle as it was; a new one that cannot be
// started is swapped back. Either way the old one is started again.
func runBundlePlan(p Plan, h Hooks, lg logger, report func(error, bool)) error {
	target := filepath.Clean(p.InstallDir)
	relaunchOld := func() {
		if err := h.OpenApp(target); err != nil {
			lg.say("failed to start the old program: " + err.Error())
		}
	}
	// Where the new version can be had by hand, said with every failure: an
	// update that cannot be put in place here must not leave the user stuck.
	byHand := ""
	if strings.TrimSpace(p.ManualURL) != "" {
		byHand = "\n\n可以下载新版本手动安装：" + strings.TrimSpace(p.ManualURL)
	}
	failUnchanged := func(err error) error {
		lg.say("failed, nothing changed: " + err.Error())
		report(err, true)
		h.Alert("Klip 更新失败", "更新没能完成，旧版本没有改动："+err.Error()+byHand+"\n日志："+p.LogPath)
		relaunchOld()
		return err
	}
	if err := checkBundleDir(p.NewBundle); err != nil {
		return failUnchanged(err)
	}
	if err := checkBundleDir(target); err != nil {
		return failUnchanged(err)
	}
	var nonce [8]byte
	_, _ = rand.Read(nonce[:])
	beside := filepath.Join(filepath.Dir(target), ".Klip-update-"+hex.EncodeToString(nonce[:])+".app")
	// What an earlier update cut short left beside the program (a new bundle
	// never swapped in, an old one swapped out and not moved to the backups)
	// goes now. Only the helper does this, before it makes its own: a start of
	// Klip could take the old bundle of the update that just started it.
	removeStrayBundles(target)
	if err := h.Rename(p.NewBundle, beside); err != nil {
		// Another volume (the data was moved elsewhere): a copy, which keeps
		// the modes, links and attributes of every file.
		lg.say("move beside the program failed (" + err.Error() + "), copying")
		if cerr := h.CopyTree(p.NewBundle, beside); cerr != nil {
			_ = os.RemoveAll(beside)
			return failUnchanged(fmt.Errorf("copy beside the program: %w", cerr))
		}
	}
	lg.say("new bundle beside the program: " + beside)
	// Checked again where it is now: it may have waited in the staging for
	// hours, or been copied from another volume. A bundle that is no longer
	// whole is not swapped in.
	if err := checkBundle(beside, p.Version); err != nil {
		_ = os.RemoveAll(beside)
		return failUnchanged(fmt.Errorf("the new bundle is not whole: %w", err))
	}
	// The swap is written down before it is made: a stop between it and the
	// word of the new version (a crash, a power cut) leaves the record, and
	// the next start of Klip settles it (Coordinator.RecoverBundleSwap).
	journal := bundleJournalPath(p)
	if journal != "" {
		if err := writeJSON(journal, bundleJournal{Target: target, Old: beside, Version: p.Version}); err != nil {
			_ = os.RemoveAll(beside)
			return failUnchanged(fmt.Errorf("record the swap: %w", err))
		}
	}
	settled := func() {
		if journal != "" {
			_ = os.Remove(journal)
		}
	}
	if err := h.Swap(beside, target); err != nil {
		settled()
		_ = os.RemoveAll(beside)
		return failUnchanged(fmt.Errorf("swap: %w", err))
	}
	// beside is the old bundle now.
	lg.say("swapped")
	report(nil, false) // before the new version starts and reads it
	if p.StartedFile != "" {
		_ = os.Remove(p.StartedFile) // a word from an earlier start does not count
	}
	lerr := h.OpenApp(target)
	stillRuns := error(nil)
	if lerr == nil && p.StartedFile != "" && !h.WaitStarted(p.StartedFile, p.Version) {
		// Accepted by the system, but the program never said it runs: it
		// crashed, or hangs. What runs of it is ended, and the old one put back.
		lerr = errors.New("the new version did not start")
		stillRuns = h.StopApp(target)
	}
	if lerr != nil && stillRuns != nil {
		// It cannot be ended: the old files go back (a running program keeps
		// the files it started from), but the old version is not started
		// beside it, where it would find the instance taken.
		lg.say("the new version does not end: " + stillRuns.Error())
		if serr := h.Swap(beside, target); serr != nil {
			lg.say("swap back failed: " + serr.Error())
			report(lerr, false)
			h.Alert("Klip 更新失败", "新版本没有响应，也无法结束（"+stillRuns.Error()+"），没能换回旧版本（"+serr.Error()+"）。"+byHand+"\n日志："+p.LogPath)
			return lerr
		}
		settled()
		_ = os.RemoveAll(beside)
		report(lerr, true)
		h.Alert("Klip 更新失败", "新版本没有响应，也无法结束（"+stillRuns.Error()+"）。已换回旧版本，请在活动监视器里结束 Klip 后重新打开。"+byHand+"\n日志："+p.LogPath)
		return lerr
	}
	if lerr != nil {
		lg.say("failed to start the new program: " + lerr.Error())
		if serr := h.Swap(beside, target); serr != nil {
			lg.say("swap back failed: " + serr.Error())
			report(lerr, false)
			h.Alert("Klip 更新失败", "新版本无法启动："+lerr.Error()+"\n\n也没能换回旧版本（"+serr.Error()+"），旧版本在 "+beside+"。"+byHand+"\n日志："+p.LogPath)
			return lerr
		}
		settled()
		_ = os.RemoveAll(beside) // the new one, which does not start
		report(lerr, true)
		h.Alert("Klip 更新失败", "新版本无法启动："+lerr.Error()+"\n\n已恢复旧版本。"+byHand+"\n日志："+p.LogPath)
		relaunchOld()
		return lerr
	}
	lg.say("new program started")
	keepOldBundle(beside, p.BackupDir, h, lg)
	settled()
	return nil
}

// bundleJournal is a swap made and not yet settled: the new version at
// Target, the old one at Old.
type bundleJournal struct {
	Target  string `json:"target"`
	Old     string `json:"old"`
	Version string `json:"version"`
}

// bundleJournalPath is where a plan records its swap: beside its result, in
// the updates folder. Empty without one (tests that do not care).
func bundleJournalPath(p Plan) string {
	if p.ResultPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p.ResultPath), "bundle-swap.json")
}

// RecoverBundleSwap settles a swap that a helper made and could not see
// through (it crashed, the machine stopped before the new version said it
// started). It runs at the start of Klip, so the version that runs is the
// answer: the new one runs, and the swap stands, its old bundle going to the
// backups; the old one runs (the swap was undone, or never made), and what
// the record names beside the program is a leftover. A helper at work holds
// the lock and settles its own: nothing is done then.
//
// What it cannot do: a new version that never starts runs nothing to put the
// old one back. The old bundle then stays where the record says (in the
// helper's log too), hidden beside the program, until Klip is installed again.
func (c *Coordinator) RecoverBundleSwap() error {
	path := filepath.Join(c.Root, "bundle-swap.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var j bundleJournal
	if json.Unmarshal(b, &j) != nil {
		_ = os.Remove(path)
		return nil
	}
	app, ok := AppBundle(c.Exe)
	if !ok || filepath.Clean(app) != filepath.Clean(j.Target) {
		return nil // another installation's
	}
	release, err := holdUpdateExclusion(filepath.Dir(j.Target))
	if err != nil {
		return nil // a helper is at work
	}
	defer release()
	old := filepath.Clean(j.Old)
	if filepath.Dir(old) != filepath.Dir(filepath.Clean(j.Target)) || !strings.HasPrefix(filepath.Base(old), ".Klip-update-") {
		_ = os.Remove(path) // names nothing of ours
		return nil
	}
	lg := logger{filepath.Join(c.Root, "last_light_update.log"), c.now}
	if NormalizeVersion(c.Client.Current) == NormalizeVersion(j.Version) {
		lg.say("recovery: " + j.Version + " runs; the swap stands")
		if checkBundleDir(old) == nil {
			keepOldBundle(old, filepath.Join(c.Root, "backups", j.Version+"-"+c.now().Format("20060102-150405")), Hooks{}.fill(), lg)
		}
	} else {
		lg.say("recovery: " + c.Client.Current + " runs, not " + j.Version + "; " + old + " is a leftover")
		_ = os.RemoveAll(old)
	}
	return os.Remove(path)
}

// keepOldBundle moves the old bundle into the backup of this update
// (CleanOld keeps the newest). On another volume (the data was moved) it is
// copied, checked against its signature, and only then removed beside the
// program. One that cannot be kept stays where it is, hidden: the next
// update removes it before it begins.
func keepOldBundle(old, backupDir string, h Hooks, lg logger) {
	keep := filepath.Join(backupDir, "Klip.app")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		lg.say("cannot keep the old bundle: " + err.Error())
		return
	}
	err := h.Rename(old, keep)
	if err == nil {
		lg.say("old bundle kept at " + keep)
		return
	}
	lg.say("move of the old bundle failed (" + err.Error() + "), copying")
	if err = h.CopyTree(old, keep); err == nil {
		err = verifySignature(keep)
	}
	if err != nil {
		_ = os.RemoveAll(keep)
		lg.say("cannot keep the old bundle: " + err.Error())
		return
	}
	if err := os.RemoveAll(old); err != nil {
		lg.say("old bundle copied, but not removed beside the program: " + err.Error())
	}
	lg.say("old bundle kept at " + keep)
}

// matchPIDs reads the lines "pid program" of ps and keeps the processes
// whose program is exe exactly, never self.
func matchPIDs(ps, exe string, self int) []int {
	var pids []int
	for _, line := range strings.Split(ps, "\n") {
		line = strings.TrimSpace(line)
		cut := strings.IndexByte(line, ' ')
		if cut < 0 {
			continue
		}
		var pid int
		if _, err := fmt.Sscanf(line[:cut], "%d", &pid); err != nil || pid == self || pid <= 0 {
			continue
		}
		if strings.TrimSpace(line[cut+1:]) == exe {
			pids = append(pids, pid)
		}
	}
	return pids
}

// checkBundleDir says that path is a folder that is no link.
func checkBundleDir(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("not a bundle: " + path)
	}
	return nil
}

// removeStrayBundles removes what an update cut short left beside the
// bundle app: a new bundle that was never swapped in, or an old one swapped
// out and not moved to the backups. Neither is the program. Called by the
// helper only, which runs one at a time and before it makes its own.
func removeStrayBundles(app string) {
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(app), ".Klip-update-*.app"))
	for _, d := range old {
		if st, err := os.Lstat(d); err == nil && st.IsDir() {
			_ = os.RemoveAll(d)
		}
	}
}
