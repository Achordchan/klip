package previewwin

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"klip/internal/model"
)

// TestShot draws the window to KLIP_SHOT, to look at it.
func TestShot(t *testing.T) {
	out := os.Getenv("KLIP_SHOT")
	if out == "" {
		t.Skip("set KLIP_SHOT=file.png")
	}
	m := &Model{Item: item(model.KindText)}
	m.Item.Text = model.Ptr("会议纪要：周三下午三点确认发布时间，先更新服务端，再发客户端。")
	m.Item.SourceAppName = model.Ptr("chrome")
	m.Item.SourceDevice, m.Item.SourceOS = os.Getenv("KLIP_DEVICE"), "windows"
	m.Device = DeviceLabel(m.Item, Here{Device: "Mac", OS: "darwin", Synced: true})
	m.MetaLine = m.Meta()
	tt := newTester(t, m, TextWidth, TextHeight)
	pic := image.NewRGBA(image.Rect(0, 0, 36, 36))
	for i := range 36 * 36 {
		pic.Set(i%36, i/36, color.RGBA{60, 130, 246, 255})
	}
	m.SetIcon(ui.NewBitmap(pic))
	if os.Getenv("KLIP_DARK") == "1" {
		tt.SetDark(true)
	}
	tt.Frame()
	tt.Frame()
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
