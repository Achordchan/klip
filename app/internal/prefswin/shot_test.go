package prefswin

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"klip/internal/account"
	"klip/internal/model"
)

// KLIP_SHOT=dir go test -run TestShots ./internal/prefswin writes one PNG per
// page (KLIP_DARK=1 for the dark theme), for looking at.
func TestShots(t *testing.T) {
	dir := os.Getenv("KLIP_SHOT")
	if dir == "" {
		t.Skip("set KLIP_SHOT=dir")
	}
	r := newRig(t, "")
	if os.Getenv("KLIP_DARK") == "1" {
		r.tt.SetDark(true)
	}
	r.host.updates = func() {}
	r.m.sub = account.Subscription{Subscribed: true, Status: "订阅至 2026-11-19", Tier: "Mini", Storage: "12.5 MB / 1 GB", Retention: "30 天", Limit: "正常"}
	save := func(name string) {
		r.m.changed() // the fields were set from outside the view
		r.tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		png.Encode(f, r.tt.Image())
	}
	r.host.shortcut = "Cmd+Ctrl+2"
	save("general")
	r.click("⌃⌘2")
	save("general-recording")
	r.tt.Key(0, ui.KeyEscape)
	r.m.v.GlobalShortcut = "Cmd+Shift+V"
	save("general-custom")
	r.m.v = r.m.observed
	r.click("内容")
	save("content")
	r.click("货架")
	save("shelf")
	r.click("云同步")
	save("cloud-out")
	_ = r.set.Update(func(s *model.Settings) {
		s.AuthRefreshToken = model.Ptr("r")
		s.AuthUserEmail = model.Ptr("me@example.com")
	})
	r.m.Open()
	r.m.sub = account.Subscription{Subscribed: true, Status: "订阅至 2026-11-19", Tier: "Mini", Storage: "12.5 MB / 1 GB", Retention: "30 天", Limit: "正常"}
	r.tt.Frame()
	r.click("云同步")
	save("cloud-in")
	r.m.sub = account.None("未订阅")
	save("cloud-unsubscribed")
	r.m.v.CaptureText = !r.m.v.CaptureText
	save("cloud-dirty")
	r.m.RequestClose()
	save("unsaved")
	r.m.confirmClose = false
	r.m.v = r.m.observed
	_ = r.set.Update(func(s *model.Settings) { s.AuthRefreshToken = nil; s.AuthUserEmail = nil; s.AuthAccessToken = nil })
	r.m.Open()
	r.tt.Frame()
	r.click("云同步")
	r.click("忘记密码")
	save("dialog")
}

// TestToastShots writes the toast over a page and over a dialog, where it
// must be drawn above the dimming.
func TestToastShots(t *testing.T) {
	dir := os.Getenv("KLIP_SHOT")
	if dir == "" {
		t.Skip("set KLIP_SHOT=dir")
	}
	r := newRig(t, "")
	if os.Getenv("KLIP_DARK") == "1" {
		r.tt.SetDark(true)
	}
	save := func(name string) {
		r.m.changed()
		r.tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		png.Encode(f, r.tt.Image())
	}
	r.click("内容")
	r.click("捕获文本")
	r.click("保存")
	r.settle()
	if !r.has("设置已保存") {
		t.Fatalf("no toast: %q", r.tt.Texts())
	}
	save("toast")
	r.click("云同步")
	r.click("忘记密码")
	r.tt.Frame()
	r.click("重置密码")
	r.settle()
	if !r.has("请输入有效邮箱") {
		t.Fatalf("no toast: %q", r.tt.Texts())
	}
	save("toast-dialog")
}
