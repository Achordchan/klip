package panel

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"klip/internal/app"
	"klip/internal/model"
)

// TestShot writes a picture of the window to $KLIP_SHOT (KLIP_DARK=1 for the
// dark colours): the way to look at it without a screen.
func TestShot(t *testing.T) {
	out := os.Getenv("KLIP_SHOT")
	if out == "" {
		t.Skip("set KLIP_SHOT=file.png")
	}
	r := newRig(t, "最近复制的一段文字，用来看排版是否正常", "func main() { fmt.Println(\"hello\") }",
		"https://example.com/some/long/url/that/goes/on/and/on/and/on/forever/and/ever", "第二行\n第三行 被合成一行显示", "plain text number five")
	items := r.h.Items()
	r.h.TogglePinned(items[1].ID)
	r.h.Add(model.Item{ID: "00000000-0000-0000-0000-0000000000aa", Kind: model.KindFileList, CapturedAt: items[0].CapturedAt,
		FilePaths: []string{"/Users/x/报告.pdf", "/Users/x/data.csv"}, CopyCount: 3, ApproxBytes: 2 << 20, ContentHash: model.Ptr("files:AA")})
	if os.Getenv("KLIP_IMG") == "1" {
		// An image row: a picture made here, so that it is the same each time.
		pic := image.NewRGBA(image.Rect(0, 0, 120, 80))
		for y := 0; y < 80; y++ {
			for x := 0; x < 120; x++ {
				pic.Set(x, y, color.RGBA{uint8(x * 2), uint8(y * 3), 180, 255})
			}
		}
		path := filepath.Join(t.TempDir(), "pic.png")
		f, _ := os.Create(path)
		png.Encode(f, pic)
		f.Close()
		r.h.Add(model.Item{ID: "00000000-0000-0000-0000-0000000000bb", Kind: model.KindImage, CapturedAt: items[0].CapturedAt,
			ImageFilePath: model.Ptr(path), CopyCount: 1, ContentHash: model.Ptr("image:BB")})
	}
	r.ho.update = os.Getenv("KLIP_UPDATE")
	switch os.Getenv("KLIP_SYNC") {
	case "working":
		r.ho.sync = app.SyncView{Cloud: true, Syncing: true, Progress: true, Text: "上传快照", Percent: 84}
	case "ok":
		r.ho.sync = app.SyncView{Cloud: true, Result: app.SyncOK}
	case "error":
		r.ho.sync = app.SyncView{Cloud: true, Result: app.SyncFailed}
	}
	r.m.Reset()
	if os.Getenv("KLIP_FAV") == "1" {
		r.m.enter(sectionFavorites)
	}
	if os.Getenv("KLIP_DIALOG") == "note" {
		r.m.openNote(r.h.Items()[0])
	}
	if os.Getenv("KLIP_DIALOG") == "clear" {
		r.m.askClear()
	}
	if os.Getenv("KLIP_TOAST") != "" {
		r.m.ShowToast("已写回剪贴板")
	}
	r.m.Refresh()
	if os.Getenv("KLIP_DARK") == "1" {
		r.tt.SetDark(true)
	}
	r.tt.Frame()
	r.tt.Frame()
	for i := 0; os.Getenv("KLIP_IMG") == "1" && i < 100; i++ {
		// the thumbnails and what is known of the pictures come in the background
		r.tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	f, _ := os.Create(out)
	defer f.Close()
	png.Encode(f, r.tt.Image())
}
