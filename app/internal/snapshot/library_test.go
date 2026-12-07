package snapshot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"
)

// A setup that still names the library only through the variable MyGo read
// before v0.11 is told what to set, rather than having it ignored.
func TestTheOldLibraryVariableAloneIsReported(t *testing.T) {
	t.Setenv(legacyLibraryEnv, "/opt/sqlite/libmygo-sqlite3.dylib")
	t.Setenv(libraryEnv, "")
	_, err := openSnapshot(context.Background(), filepath.Join(t.TempDir(), "s.db"), sqlite.OpenOptions{})
	if err == nil || !strings.Contains(err.Error(), libraryEnv) || !strings.Contains(err.Error(), legacyLibraryEnv) {
		t.Fatalf("openSnapshot = %v, want an error naming %s and %s", err, legacyLibraryEnv, libraryEnv)
	}
}

func TestTheNewLibraryVariableWins(t *testing.T) {
	t.Setenv(legacyLibraryEnv, "/opt/sqlite/libmygo-sqlite3.dylib")
	t.Setenv(libraryEnv, "/opt/sqlite/libSqlitecore.dylib")
	if err := checkLibraryEnv(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(legacyLibraryEnv, "")
	t.Setenv(libraryEnv, "")
	if err := checkLibraryEnv(); err != nil {
		t.Fatal(err)
	}
}
