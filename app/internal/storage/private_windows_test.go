//go:build windows

package storage

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A folder of the user's own on the system's disk: protectable, and the move
// makes it the user's alone, as before.
func TestOwnFolderOnTheSystemDiskIsProtectable(t *testing.T) {
	dst := t.TempDir()
	got, err := Check(dst)
	if err != nil || got != Protectable {
		t.Fatalf("%v %v", got, err)
	}
	src := t.TempDir()
	if err := Migrate(src, dst, filepath.Join(t.TempDir(), "location.json"), false, nil); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(dst, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("not made private: %v", err)
	}
}
