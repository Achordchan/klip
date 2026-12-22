package previewwin

import (
	"testing"

	"klip/internal/model"
)

func TestDeviceLabel(t *testing.T) {
	mac := Here{Device: "我的 MacBook", OS: "darwin", Synced: true}
	alone := mac
	alone.Synced = false
	app := func(path string) model.Item { return model.Item{SourceAppPath: &path} }
	for _, c := range []struct {
		name string
		it   model.Item
		here Here
		want string
	}{
		{"this computer", model.Item{SourceDevice: "我的 MacBook", SourceOS: "darwin"}, mac, "本机"},
		{"this computer, signed out", model.Item{SourceDevice: "我的 MacBook", SourceOS: "darwin"}, alone, ""},
		{"another one", model.Item{SourceDevice: "DESKTOP-7Q2", SourceOS: "windows"}, mac, "Windows · DESKTOP-7Q2"},
		{"another one, signed out since", model.Item{SourceDevice: "DESKTOP-7Q2", SourceOS: "windows"}, alone, "Windows · DESKTOP-7Q2"},
		{"the same name on another system", model.Item{SourceDevice: "我的 MacBook", SourceOS: "windows"}, mac, "Windows · 我的 MacBook"},
		{"an old item of Windows", app(`C:\Windows\explorer.exe`), mac, "Windows"},
		{"an old item of a Mac", app("/Applications/Safari.app"), mac, "Mac"},
		{"an old item, signed out", app("/Applications/Safari.app"), alone, ""},
		{"nothing known", model.Item{}, mac, ""},
	} {
		if got := DeviceLabel(c.it, c.here); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
