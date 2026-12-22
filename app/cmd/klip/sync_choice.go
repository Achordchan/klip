package main

import (
	"fmt"

	"github.com/egoist/mygo"

	"klip/internal/app"
	"klip/internal/syncer"
)

// syncChoices are the answers of the dialog, in the order of its buttons.
var syncChoices = []syncer.FirstSync{syncer.FirstSyncMerge, syncer.FirstSyncUseCloud, syncer.FirstSyncUseLocal, syncer.FirstSyncAsk}

func syncChoiceOptions(q app.SyncQuestion) mygo.MessageOptions {
	cloud := fmt.Sprintf("云端：%d 条", q.Cloud)
	if q.CloudAt != nil {
		cloud += "，最近更新于 " + q.CloudAt.Local().Format("2006-01-02 15:04")
	}
	return mygo.MessageOptions{
		Type:    mygo.MessageQuestion,
		Title:   "选择同步方式",
		Message: "这台电脑和云端都有剪贴板记录，要怎么同步？",
		Detail: fmt.Sprintf("本机：%d 条\n%s\n\n", q.Local, cloud) +
			"合并：两边的记录都保留，重复的合为一条。\n" +
			"用云端替换本机：本机现有的记录换成云端的。\n" +
			"用本机替换云端：云端现有的记录换成本机的，其他已登录的设备也会跟着变。\n\n" +
			"替换前会先把被替换的记录备份到这台电脑。选好之前不会同步。",
		Buttons:            []string{"合并（推荐）", "用云端替换本机", "用本机替换云端", "以后再说"},
		DefaultButton:      0,
		CancelButton:       3,
		DestructiveButtons: []int{1, 2},
	}
}

// otherAccountOptions asks before the history of an account that has left goes
// to one that has none.
func otherAccountOptions(q app.SyncQuestion) mygo.MessageOptions {
	return mygo.MessageOptions{
		Type:    mygo.MessageQuestion,
		Title:   "换了账号",
		Message: "要把这台电脑上的记录上传到新登录的账号吗？",
		Detail: fmt.Sprintf("本机有 %d 条记录是在之前的账号下保存的，新账号的云端还没有记录。\n\n", q.Local) +
			"上传后，登录这个账号的设备都能看到它们。不想上传的话，先清空本机记录，再点“立即同步”。确认之前不会同步。",
		Buttons:       []string{"上传到这个账号", "以后再说"},
		DefaultButton: 1,
		CancelButton:  1,
	}
}

// chooseSync asks how to treat the two histories of a first sync. It returns
// at once: the sync that asks must not wait for the user.
func (p *program) chooseSync(q app.SyncQuestion) {
	go func() {
		opts, choices := syncChoiceOptions(q), syncChoices
		if q.OtherAccount {
			opts, choices = otherAccountOptions(q), []syncer.FirstSync{syncer.FirstSyncMerge, syncer.FirstSyncAsk}
		}
		mygo.RunOnMain(func() {
			// The sign-in was made in the preferences: the question belongs
			// there while they are open.
			if p.prefsWin != nil && p.prefsWin.IsVisible() {
				opts.Parent = p.prefsWin
			}
		})
		choice := syncer.FirstSyncAsk
		if r, err := mygo.Dialog.Message(opts); err == nil && r.Button >= 0 && r.Button < len(choices) {
			choice = choices[r.Button]
		}
		p.app.AnswerSync(q, choice)
	}()
}
