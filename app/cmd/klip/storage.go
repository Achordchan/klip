package main

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"klip/internal/paths"
	"klip/internal/storage"
	"klip/internal/update"
)

func (p *program) changeStorage() {
	if !p.storageMoving.CompareAndSwap(false, true) {
		return
	}
	started := false
	defer func() {
		if !started {
			p.storageMoving.Store(false)
		}
	}()
	phase := p.app.Updates.State().Phase
	if phase == update.Downloading || phase == update.Applying {
		mygo.Dialog.Message(mygo.MessageOptions{Parent: p.prefsWin, Title: "暂时无法迁移", Message: "请等待更新任务结束后再迁移。"})
		return
	}
	selected, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: p.prefsWin, Title: "选择新的空存储文件夹", DefaultPath: p.layout.Root, Directory: true})
	if err != nil || len(selected) == 0 {
		return
	}
	selection, err := paths.SelectionPath()
	if err != nil {
		return
	}
	target, err := storage.Validate(p.layout.Root, selected[0], selection)
	if err != nil {
		mygo.Dialog.Message(mygo.MessageOptions{Parent: p.prefsWin, Type: mygo.MessageError, Title: "无法迁移", Message: err.Error()})
		return
	}
	// Whether the new folder can be made the user's alone is known now, before
	// anything is stopped: a folder that cannot be is refused here, and one on
	// a volume that keeps no access control is taken only once the user knows.
	protection, err := storage.Check(target)
	if err != nil {
		mygo.Dialog.Message(mygo.MessageOptions{Parent: p.prefsWin, Type: mygo.MessageError, Title: "无法迁移", Message: err.Error()})
		return
	}
	confirm := mygo.MessageOptions{Parent: p.prefsWin, Type: mygo.MessageQuestion, Title: "迁移存储位置", Message: "将迁移全部历史记录、图片、文件及设置，然后重启 Klip。", Detail: "新位置：" + target + "\n旧目录保留为备份，不会自动删除。", Buttons: []string{"取消", "迁移并重启"}, DefaultButton: 0, CancelButton: 0}
	unprotected := protection == storage.Unprotectable
	if unprotected {
		confirm.Type = mygo.MessageWarning
		confirm.Message = "新位置无法限制谁能读取其中的文件。"
		confirm.Detail = "新位置：" + target + "\n这个位置（U 盘、移动硬盘、网络位置或云盘等）不支持设置访问权限。Klip 的设置里存有云同步的登录信息，能打开这个位置的人或程序都可能读到它。建议改选本机磁盘上的文件夹。\n迁移会带走全部历史记录、图片、文件及设置，然后重启 Klip；旧目录保留为备份，不会自动删除。"
		confirm.Buttons = []string{"取消", "仍要迁移并重启"}
	}
	answer, err := mygo.Dialog.Message(confirm)
	if err != nil || answer.Button != 1 {
		return
	}
	started = true
	// A dedicated non-closable window keeps the process responsive while all
	// mutable application windows and background workers are stopped.
	p.hide()
	p.prefsWin.Hide()
	p.stopShelf()
	status := ui.NewSignal("正在停止采集和同步…")
	progress := mygo.NewWindow(mygo.WindowOptions{Title: "迁移存储", Width: 420, Height: 140, UseContentSize: true, DisableResize: true, AlwaysOnTop: true, Content: ui.View(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
			ui.Text("正在迁移存储位置").Style(s.FontSize(16))
			ui.Text(status).Style(s.FontSize(13))
		})
	})})
	progress.OnClose(func(e *mygo.CloseEvent) {
		if !p.quitting.Load() {
			e.PreventDefault()
		}
	})
	// No quit while the copy runs (beforeQuit): a process that ended half way
	// would leave a half-filled target behind, which the next attempt refuses
	// as not empty. The relaunch at the end is let through.
	p.migrationWin = progress
	p.migrating.Store(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		p.prefs.Wait()
		err := p.app.StopForMigration(ctx)
		if err == nil {
			err = storage.Migrate(p.layout.Root, target, selection, unprotected, func(done, total int) {
				progress.Update(func() { status.Set(fmt.Sprintf("正在复制并校验文件：%d / %d", done, total)) })
			})
		}
		mygo.RunOnMain(func() {
			p.migrating.Store(false)
			progress.Hide()
			if err != nil {
				mygo.Dialog.Message(mygo.MessageOptions{Type: mygo.MessageError, Title: "迁移未完成", Message: err.Error(), Detail: "旧目录和数据已保留，Klip 将重新启动。"})
			}
			mygo.App.Relaunch()
		})
	}()
}
