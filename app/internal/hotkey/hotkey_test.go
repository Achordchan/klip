package hotkey

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDefaults(t *testing.T) {
	if d := Defaults("darwin"); d[0] != "Cmd+Ctrl+2" || d[1] != "Cmd+Alt+Shift+2" {
		t.Fatalf("darwin %q", d)
	}
	for _, goos := range []string{"windows", "linux"} {
		if d := Defaults(goos); d[0] != "Ctrl+Alt+2" || d[1] != "Ctrl+Alt+Shift+2" {
			t.Fatalf("%s %q", goos, d)
		}
	}
}

func TestFromKey(t *testing.T) {
	for _, tc := range []struct {
		mods ui.Modifiers
		key  ui.Key
		goos string
		want string
		err  bool
	}{
		{ui.Super | ui.Ctrl, ui.Key2, "darwin", "Cmd+Ctrl+2", false},
		{ui.Ctrl | ui.Alt, ui.Key2, "windows", "Ctrl+Alt+2", false},
		{ui.Super | ui.Shift, ui.KeyV, "darwin", "Cmd+Shift+V", false},
		{ui.Ctrl | ui.Alt | ui.Shift, ui.KeySpace, "windows", "Ctrl+Alt+Shift+Space", false},
		{ui.Alt, ui.KeyF5, "windows", "Alt+F5", false},
		{ui.Super, ui.KeyC, "darwin", "", true},  // Copy
		{ui.Ctrl, ui.KeyV, "windows", "", true},  // Paste
		{ui.Shift, ui.KeyA, "windows", "", true}, // a capital letter
		{0, ui.KeyA, "darwin", "", true},         // a letter
		{ui.Ctrl | ui.Alt, ui.KeyEnter, "windows", "", true},
		{ui.Ctrl | ui.Alt, ui.KeyUnknown, "windows", "", true},
	} {
		got, err := FromKey(tc.mods, tc.key, tc.goos)
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("FromKey(%v, %v, %s) = %q, %v; want %q (err %v)", tc.mods, tc.key, tc.goos, got, err, tc.want, tc.err)
		}
	}
}

func TestDisplay(t *testing.T) {
	for _, tc := range []struct{ acc, goos, want string }{
		{"Cmd+Ctrl+2", "darwin", "⌃⌘2"},
		{"Cmd+Alt+Shift+2", "darwin", "⌥⇧⌘2"},
		{"Cmd+Ctrl+Left", "darwin", "⌃⌘←"},
		{"Ctrl+Alt+2", "windows", "Ctrl+Alt+2"},
		{"Cmd+Shift+V", "windows", "Shift+Win+V"},
		{"CmdOrCtrl+Alt+Shift+2", "windows", "Ctrl+Alt+Shift+2"},
	} {
		if got := Display(tc.acc, tc.goos); got != tc.want {
			t.Errorf("Display(%q, %s) = %q, want %q", tc.acc, tc.goos, got, tc.want)
		}
	}
}

func TestSame(t *testing.T) {
	if !Same("Ctrl+Cmd+2", "Cmd+Ctrl+2", "darwin") || !Same("ctrl+alt+a", "Ctrl+Alt+A", "windows") {
		t.Fatal("same keys in another order or case")
	}
	if !Same("CmdOrCtrl+Alt+Shift+2", "Cmd+Alt+Shift+2", "darwin") || Same("CmdOrCtrl+Alt+Shift+2", "Cmd+Alt+Shift+2", "windows") {
		t.Fatal("CmdOrCtrl")
	}
	if Same("Cmd+Ctrl+2", "Cmd+Ctrl+3", "darwin") {
		t.Fatal("different keys")
	}
}
