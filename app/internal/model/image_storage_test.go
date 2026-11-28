package model

import "testing"

func TestWebPPreferenceDefaultAndRoundtrip(t *testing.T) {
	s := DefaultSettings()
	if !s.StoreImagesAsWebP() {
		t.Fatal("not enabled by default")
	}
	s.SetStoreImagesAsWebP(false)
	b, err := s.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseSettings(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.StoreImagesAsWebP() {
		t.Fatal("disabled setting lost")
	}
	legacy, err := ParseSettings([]byte(`{}`))
	if err != nil || !legacy.StoreImagesAsWebP() {
		t.Fatal("legacy default not enabled")
	}
}

// The shortcut is kept with the settings, and a snapshot does not carry it.
func TestGlobalShortcutSetting(t *testing.T) {
	s := DefaultSettings()
	if s.GlobalShortcut() != "" {
		t.Fatal("default")
	}
	s.SetGlobalShortcut("Cmd+Shift+V")
	if s.GlobalShortcut() != "Cmd+Shift+V" {
		t.Fatal(s.GlobalShortcut())
	}
	if s.Portable().GlobalShortcut() != "" {
		t.Fatal("a snapshot carries the shortcut")
	}
	s.SetGlobalShortcut("")
	if _, ok := s.Extra["GlobalShortcut"]; ok || s.GlobalShortcut() != "" {
		t.Fatal("back to the default")
	}
}
