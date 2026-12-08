package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMigrationCopiesAndRemapsWithoutDeletingSource(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	selection := filepath.Join(t.TempDir(), "location.json")
	if err := os.Mkdir(filepath.Join(src, "images"), 0700); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(src, "images", "a.png")
	if err := os.WriteFile(image, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "original.txt")
	items := []map[string]any{{"ImageFilePath": image, "FilePaths": []string{image, external}, "FutureField": "preserved"}}
	b, _ := json.Marshal(items)
	b = append(b, []byte("\n\t \t")...)
	os.WriteFile(filepath.Join(src, "history.json"), b, 0600)
	if err := Migrate(src, dst, selection, false, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "history.json"))
	var decoded []map[string]any
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatal(err)
	}
	canonical, _ := filepath.EvalSymlinks(dst)
	if decoded[0]["ImageFilePath"] != filepath.Join(canonical, "images", "a.png") || decoded[0]["FutureField"] != "preserved" {
		t.Fatal(decoded)
	}
	if decoded[0]["FilePaths"].([]any)[1] != external {
		t.Fatal("external path rewritten")
	}
	if _, err := os.Stat(image); err != nil {
		t.Fatal("source removed")
	}
	if _, err := os.Stat(selection); err != nil {
		t.Fatal(err)
	}
}
func TestRejectsOccupiedNestedAndLinkedTargets(t *testing.T) {
	src := t.TempDir()
	nested := filepath.Join(src, "nested")
	os.Mkdir(nested, 0700)
	if _, err := Validate(src, nested, ""); err == nil {
		t.Fatal("nested target accepted")
	}
	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, "keep"), []byte("user"), 0600)
	if _, err := Validate(src, dst, ""); err == nil {
		t.Fatal("occupied target accepted")
	}
}
func TestSelectionFailureKeepsOldLocationAndCleansCopies(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(src, "payload"), []byte("keep"), 0600)
	// A folder where the selection file goes: replacing it must fail.
	selection := filepath.Join(t.TempDir(), "location.json")
	if err := os.Mkdir(selection, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(src, dst, selection, false, nil); err == nil {
		t.Fatal("expected selection failure")
	}
	entries, _ := os.ReadDir(dst)
	if len(entries) != 0 {
		t.Fatal("partial files remain")
	}
	if _, err := os.Stat(filepath.Join(src, "payload")); err != nil {
		t.Fatal("source lost")
	}
}

func TestInvalidHistoryNeverChangesSelection(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	selection := filepath.Join(t.TempDir(), "location.json")
	os.WriteFile(filepath.Join(src, "history.json"), []byte("broken"), 0600)
	if err := Migrate(src, dst, selection, false, nil); err == nil {
		t.Fatal("invalid history accepted")
	}
	if _, err := os.Stat(selection); !os.IsNotExist(err) {
		t.Fatal("selection changed")
	}
	entries, _ := os.ReadDir(dst)
	if len(entries) != 0 {
		t.Fatal("failed copies retained")
	}
}

func TestRecoveryRecordsAreMatchedByTheirPlace(t *testing.T) {
	for rel, want := range map[string]bool{
		"sync/payload-journal.json":            true,
		"files/12.capture-backup/a.txt":        true,
		"files/12.capture-backup":              true,
		"files/12.capture-backup.capture-time": true,
		"files/12/payload-journal.pdf":         false,
		"files/12/payload-replacement.txt":     false,
		"files/12/report.capture-backup":       false,
		"images/payload-journal.png":           false,
		"sync/state.json":                      false,
	} {
		if got := recoveryRecord(filepath.FromSlash(rel)); got != want {
			t.Errorf("%s: %v, want %v", rel, got, want)
		}
	}
}

func TestUserFileNamedLikeAJournalDoesNotBlockMigration(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	selection := filepath.Join(t.TempDir(), "location.json")
	dir := filepath.Join(src, "files", "12")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "payload-journal.pdf"), []byte("user"), 0600)
	os.WriteFile(filepath.Join(src, "history.json"), []byte("[]"), 0600)
	if err := Migrate(src, dst, selection, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "files", "12", "payload-journal.pdf")); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationMakesTheTargetPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the DACL is set by makePrivate; the mode bits mean nothing there")
	}
	src, dst := t.TempDir(), t.TempDir()
	if err := os.Chmod(dst, 0o777); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(src, "history.json"), []byte("[]"), 0600)
	os.WriteFile(filepath.Join(src, "settings.json"), []byte(`{"AuthRefreshToken":"secret"}`), 0600)
	if err := Migrate(src, dst, filepath.Join(t.TempDir(), "location.json"), false, nil); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("target mode %v", st.Mode().Perm())
	}
}

func TestRejectsTargetInsideSourceSpelledInAnotherCase(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "Klip")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	lower := filepath.Join(base, "klip")
	a, errA := os.Stat(src)
	b, errB := os.Stat(lower)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("this volume tells case apart")
	}
	dst := filepath.Join(lower, "new")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(src, dst, ""); err == nil {
		t.Fatal("a target inside the source, spelled in another case, was accepted")
	}
	if _, err := Validate(dst, src, ""); err == nil {
		t.Fatal("a source inside the target, spelled in another case, was accepted")
	}
}

func TestHistoryPathsSpelledInAnotherCaseAreMoved(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "Klip")
	if err := os.MkdirAll(filepath.Join(src, "images"), 0700); err != nil {
		t.Fatal(err)
	}
	a, errA := os.Stat(src)
	b, errB := os.Stat(filepath.Join(base, "klip"))
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("this volume tells case apart")
	}
	os.WriteFile(filepath.Join(src, "images", "a.png"), []byte("image"), 0600)
	saved := filepath.Join(base, "KLIP", "images", "a.png") // as an older run saved it
	items, _ := json.Marshal([]map[string]any{{"ImageFilePath": saved, "FilePaths": []string{saved}}})
	os.WriteFile(filepath.Join(src, "history.json"), items, 0600)
	dst := t.TempDir()
	if err := Migrate(src, dst, filepath.Join(t.TempDir(), "location.json"), false, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "history.json"))
	var decoded []map[string]any
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatal(err)
	}
	canonical, _ := filepath.EvalSymlinks(dst)
	want := filepath.Join(canonical, "images", "a.png")
	if decoded[0]["ImageFilePath"] != want || decoded[0]["FilePaths"].([]any)[0] != want {
		t.Fatalf("paths not moved: %v", decoded[0])
	}
}

func TestRejectsTargetHoldingTheSelection(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	for name, selection := range map[string]string{
		"the selection's folder":       filepath.Join(dst, "storage-location.json"),
		"a folder above the selection": filepath.Join(dst, "Klip", "storage-location.json"),
	} {
		if _, err := Validate(src, dst, selection); err == nil {
			t.Errorf("%s accepted as a target", name)
		}
		if err := Migrate(src, dst, selection, false, nil); err == nil {
			t.Errorf("%s: migration went ahead", name)
		}
	}
	inner := filepath.Join(t.TempDir(), "conf")
	os.MkdirAll(filepath.Join(inner, "data"), 0700)
	if _, err := Validate(src, filepath.Join(inner, "data"), filepath.Join(inner, "storage-location.json")); err == nil {
		t.Error("a folder inside the selection's folder accepted as a target")
	}
}

func TestHistoryPathsTakeTheCopiedSpelling(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(src, "images"), 0700)
	os.WriteFile(filepath.Join(src, "images", "a.png"), []byte("image"), 0600)
	saved := filepath.Join(src, "images", "A.PNG") // found on a volume that ignores case
	items, _ := json.Marshal([]map[string]any{{"ImageFilePath": saved}})
	os.WriteFile(filepath.Join(src, "history.json"), items, 0600)
	if err := Migrate(src, dst, filepath.Join(t.TempDir(), "location.json"), false, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "history.json"))
	var decoded []map[string]any
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatal(err)
	}
	canonical, _ := filepath.EvalSymlinks(dst)
	if want := filepath.Join(canonical, "images", "a.png"); decoded[0]["ImageFilePath"] != want {
		t.Fatalf("path %v, want the copied spelling %s", decoded[0]["ImageFilePath"], want)
	}
}
