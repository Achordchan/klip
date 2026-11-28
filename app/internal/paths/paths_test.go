package paths

import (
	"path/filepath"
	"testing"
)

// The test's Klip reads neither the user's data folder nor the user's choice
// of one.
func TestTestRootIsAllItReads(t *testing.T) {
	old := TestRoot
	TestRoot = t.TempDir()
	defer func() { TestRoot = old }()
	l, err := Current()
	if err != nil || l.Root != TestRoot {
		t.Fatalf("%v %v", l, err)
	}
	if p, _ := SelectionPath(); filepath.Dir(p) != TestRoot {
		t.Fatalf("selection %s", p)
	}
}
