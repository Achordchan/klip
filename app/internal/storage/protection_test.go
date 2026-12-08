package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestKeepsACLsTakesOnlyLocalVolumesThatKeepThem(t *testing.T) {
	const persistentACLs = 0x00000008
	const (
		driveRemovable = 2
		driveFixed     = 3
		driveRemote    = 4
	)
	for _, c := range []struct {
		name        string
		flags, kind uint32
		want        bool
	}{
		{"NTFS disk", persistentACLs | 0x1, driveFixed, true},
		{"NTFS USB drive", persistentACLs, driveRemovable, true},
		{"exFAT/FAT32 drive", 0x1, driveRemovable, false},
		{"FAT32 partition", 0, driveFixed, false},
		{"share reporting ACLs", persistentACLs, driveRemote, false},
		{"share without", 0, driveRemote, false},
	} {
		if got := keepsACLs(c.flags, c.kind); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// What Migrate does with a target, by what the volume allows and what the
// user agreed to: an unprotectable one is taken only when agreed to, and then
// nothing is set on it; a protectable one is made private, agreed or not, and
// refused when that fails.
func TestMigratePolicyByProtection(t *testing.T) {
	failed := errors.New("set failed")
	for _, c := range []struct {
		name       string
		protection Protection
		allow      bool
		setErr     error
		wantOK     bool
		wantSet    bool
	}{
		{"unprotectable, not agreed", Unprotectable, false, nil, false, false},
		{"unprotectable, agreed", Unprotectable, true, failed, true, false},
		{"protectable", Protectable, false, nil, true, true},
		{"protectable, agreed all the same", Protectable, true, nil, true, true},
		{"protectable, setting fails", Protectable, true, failed, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			set := false
			defer func(p func(string) (Protection, error), m func(string) error) { protectionOf, privatize = p, m }(protectionOf, privatize)
			protectionOf = func(string) (Protection, error) { return c.protection, nil }
			privatize = func(string) error { set = true; return c.setErr }
			src, dst := t.TempDir(), t.TempDir()
			selection := filepath.Join(t.TempDir(), "location.json")
			if err := os.WriteFile(filepath.Join(src, "settings.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			err := Migrate(src, dst, selection, c.allow, nil)
			if (err == nil) != c.wantOK {
				t.Fatalf("err %v, want ok %v", err, c.wantOK)
			}
			if set != c.wantSet {
				t.Fatalf("set %v, want %v", set, c.wantSet)
			}
			_, copied := os.Stat(filepath.Join(dst, "settings.json"))
			_, chosen := os.Stat(selection)
			if c.wantOK != (copied == nil) || c.wantOK != (chosen == nil) {
				t.Fatalf("copied %v, chosen %v", copied, chosen)
			}
		})
	}
}

// A refusal of the check is Migrate's too: it does not go on unasked.
func TestMigrateStopsWhenTheCheckFails(t *testing.T) {
	defer func(p func(string) (Protection, error)) { protectionOf = p }(protectionOf)
	protectionOf = func(string) (Protection, error) { return 0, errors.New("not yours") }
	src, dst := t.TempDir(), t.TempDir()
	selection := filepath.Join(t.TempDir(), "location.json")
	if err := Migrate(src, dst, selection, true, nil); err == nil {
		t.Fatal("migrated")
	}
	if _, err := os.Stat(selection); !os.IsNotExist(err) {
		t.Fatal("selection changed")
	}
}
