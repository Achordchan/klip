package snapshot

import (
	"context"
	"fmt"
	"os"

	"github.com/egoist/mygo/plugins/sqlite"
)

// legacyLibraryEnv named the SQLite library before MyGo v0.11. That release
// replaced the library itself, mygo-sqlite3, with the native module
// Sqlitecore, which exports different symbols, so a file the old variable
// names cannot stand in for the new one and is not mapped across. A setup
// that still sets only the old variable would otherwise have it ignored
// without a word and the new library looked for elsewhere (downloaded, when
// not packaged); it fails here instead, naming the variable to set.
const (
	legacyLibraryEnv = "MYGO_SQLITE_LIBRARY"
	libraryEnv       = "MYGO_NATIVE_SQLITECORE"
)

func checkLibraryEnv() error {
	if os.Getenv(legacyLibraryEnv) != "" && os.Getenv(libraryEnv) == "" {
		return fmt.Errorf("snapshot: %s is no longer read: MyGo v0.11 replaced the mygo-sqlite3 library it names with Sqlitecore, which is not compatible; set %s to the Sqlitecore library (libSqlitecore.dylib, libSqlitecore.so or Sqlitecore.dll) instead", legacyLibraryEnv, libraryEnv)
	}
	return nil
}

func openSnapshot(ctx context.Context, path string, opts sqlite.OpenOptions) (*sqlite.DB, error) {
	if err := checkLibraryEnv(); err != nil {
		return nil, err
	}
	return sqlite.Open(ctx, path, opts)
}
