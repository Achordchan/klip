package prefswin

import (
	"klip/internal/model"
	"klip/internal/prefs"
	"testing"
)

func TestThemePreviewDoesNotPersistUntilSave(t *testing.T) {
	r := newRig(t, "")
	saved := r.set.Get().Theme
	var calls []string
	r.m.PreviewTheme = func(v *string) {
		if v == nil {
			calls = append(calls, "restore")
		} else {
			calls = append(calls, *v)
		}
	}
	r.m.selectTheme(prefs.Option{Value: "Dark", Display: "深色"})
	if r.set.Get().Theme != saved || len(calls) != 1 || calls[0] != "Dark" {
		t.Fatal("preview did not remain transient")
	}
	_ = r.set.Update(func(s *model.Settings) { s.CaptureImages = !s.CaptureImages })
	r.m.followSettings()
	if r.m.v.Theme.Value != "Dark" || len(calls) != 1 {
		t.Fatal("background update interrupted preview")
	}
	if !r.m.Save() || r.set.Get().Theme != "Dark" || calls[len(calls)-1] != "restore" {
		t.Fatal("save did not commit/release preview")
	}
}

func TestDiscardRestoresSavedThemeAndContinueKeepsPreview(t *testing.T) {
	r := newRig(t, "")
	var active string
	r.m.PreviewTheme = func(v *string) {
		if v == nil {
			active = "saved"
		} else {
			active = *v
		}
	}
	r.m.selectTheme(prefs.Option{Value: "Light", Display: "浅色"})
	r.m.RequestClose()
	r.tt.Frame()
	r.click("继续编辑")
	if active != "Light" || r.host.closed != 0 {
		t.Fatal("continue discarded preview")
	}
	r.m.RequestClose()
	r.tt.Frame()
	r.click("放弃修改")
	if active != "saved" || r.m.Dirty() || r.host.closed != 1 {
		t.Fatal("discard did not restore saved theme")
	}
}

func TestInvalidSaveKeepsThemePreview(t *testing.T) {
	r := newRig(t, "")
	r.m.selectTheme(prefs.Option{Value: "Dark", Display: "深色"})
	r.m.v.MaxItems = "invalid"
	if r.m.Save() || !r.m.previewActive || r.set.Get().Theme == "Dark" {
		t.Fatal("failed save committed or cleared preview")
	}
}

// The two lists, chosen in with the pointer: the choice is the draft (and
// the theme previews); discarding puts the saved one back in the list.
func TestListsChooseDrafts(t *testing.T) {
	r := newRig(t, "")
	var previewed []string
	r.m.PreviewTheme = func(v *string) {
		if v != nil {
			previewed = append(previewed, *v)
		}
	}
	r.click("主题选择")
	r.tt.Frame()
	r.click("深色")
	r.tt.Frame()
	if r.m.v.Theme.Value != "Dark" || !r.m.Dirty() || len(previewed) != 1 || previewed[0] != "Dark" {
		t.Fatalf("theme %+v, dirty %v, previewed %q", r.m.v.Theme, r.m.Dirty(), previewed)
	}
	if !r.has("深色") || r.has("跟随系统") {
		t.Fatalf("the list does not show the choice: %q", r.tt.Texts())
	}

	r.click("货架")
	r.click("触发键选择")
	r.tt.Frame()
	r.click("Alt")
	r.tt.Frame()
	if r.m.v.ShelfModifier.Value != "Alt" {
		t.Fatalf("shelf key %+v", r.m.v.ShelfModifier)
	}

	r.m.RequestClose()
	r.tt.Frame()
	r.click("放弃修改")
	if r.m.v.Theme.Value != "System" || r.m.v.ShelfModifier.Value != "Ctrl" || !r.has("Ctrl（推荐）") {
		t.Fatalf("after discard: %+v %+v, texts %q", r.m.v.Theme, r.m.v.ShelfModifier, r.tt.Texts())
	}
	r.click("通用")
	if !r.has("跟随系统") {
		t.Fatalf("the theme list did not go back: %q", r.tt.Texts())
	}
}
