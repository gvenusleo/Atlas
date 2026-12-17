package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const queueInset = space4

func (a *App) promptQueuePanel(ch *chat) {
	hasQueue := func() bool {
		ch.stateRev.Get()
		items := ch.queue.Items
		if ch.needsReopen {
			items = nil
		}
		return len(items) > 0 || len(ch.failedDrafts) > 0
	}
	ui.Show(hasQueue, func() {
		ui.Column().Key("prompt-queue").Style(
			s.Margin(0, queueInset, 0, queueInset), s.Padding(composerPad), s.Gap(space1),
			s.Background(s.Palette.Background), s.BorderColor(s.Palette.Border),
			s.BorderWidth(1, 1, 0, 1), s.Radius(radiusMD, radiusMD, 0, 0),
		).Children(func() {
			ui.Show(func() bool {
				ch.stateRev.Get()
				return ch.queue.Paused && !ch.needsReopen && len(ch.queue.Items) != 0
			}, func() {
				reason := func() string {
					ch.stateRev.Get()
					if ch.queue.Error != "" {
						return ch.queue.Error
					}
					return "队列已暂停"
				}
				resumeDisabled := func() bool {
					ch.stateRev.Get()
					return ch.run.Running || ch.resuming
				}
				ui.Row().Style(s.Align(s.Center), s.Gap(space1+2)).Children(func() {
					ui.Text(reason).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(captionSize),
						s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					).Tooltip(reason)
					uiTextButton("继续发送", "继续发送待发队列", resumeDisabled,
						func() { a.resumePromptQueue(ch) })
				})
			})
			ui.ScrollView().Key("queue-scroll").Style(s.MaxHeight(224)).Children(func() {
				ui.Column().Style(s.Gap(space1 / 2)).Children(func() {
					ui.Dynamic(func() {
						ch.stateRev.Get()
						items := ch.queue.Items
						if ch.needsReopen {
							items = nil
						}
						var group protocol.PromptDelivery
						for _, item := range items {
							if item.Delivery != group {
								group = item.Delivery
								queueGroup(group)
							}
							a.queuedPromptRow(ch, item)
						}
						a.unsentPromptRows(ch)
					})
				})
			})
		})
	})
}

func queueGroup(group protocol.PromptDelivery) {
	label := "下一轮起依次发送"
	if group == protocol.PromptInTurn {
		label = "插入本轮"
	}
	ui.Text(label).Style(
		s.Padding(space1, space1+2), s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
	)
}

func (a *App) queuedPromptRow(ch *chat, item protocol.QueuedPrompt) {
	editing := ch.queueEditing != nil && ch.queueEditing.item.ID == item.ID
	fill := tokenFillSubtle
	if editing {
		fill = tokenFillSelected
	}
	ui.Row().Key(item.ID).Style(
		s.MinHeight(barButton+space1), s.Align(s.Center),
		s.Padding(space1/2, space1+2), s.Gap(space1+2),
		s.Radius(radiusSM), s.Background(fill),
	).Children(func() {
		previewPrompt(item.Prompt)
		switch {
		case item.Sending:
			ui.Text("发送中").Style(s.TextColor(s.Palette.TextMuted), s.FontSize(captionSize))
			return
		case editing:
			ui.Text("编辑中").Style(s.TextColor(s.Palette.TextMuted), s.FontSize(captionSize))
			return
		}
		uiIconButton(pencilIcon, "编辑", barButton, false, !ch.canEditQueue(),
			func() { a.editQueuedPrompt(ch, item.ID) })
		iconButton(trashIcon, "删除", barButton, func() {
			a.deleteQueuedPrompt(ch, item)
		})
	})
}

func (a *App) queueEditActions(ch *chat) {
	ui.Show(func() bool {
		ch.stateRev.Get()
		return ch.queueEditing != nil
	}, func() {
		ui.Row().Key("queue-edit-actions").Style(
			s.Align(s.Center), s.Gap(space1+2),
			s.Padding(space1, composerInset, 0, composerInset),
		).Children(func() {
			problem := func() string {
				ch.stateRev.Get()
				if ch.queueEditing == nil {
					return ""
				}
				return ch.queueEditProblem()
			}
			status := func() string {
				if p := problem(); p != "" {
					return p
				}
				return "编辑待发消息"
			}
			canSave := func() bool {
				ch.stateRev.Get()
				ch.inputSig.Get()
				return ch.preparing == 0 && ch.hasDraft()
			}
			cancelDisabled := func() bool {
				ch.stateRev.Get()
				return ch.queueEditing == nil || ch.queueEditing.saving || ch.preparing != 0
			}
			ui.Text(status).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(captionSize),
				s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			).Tooltip(status)
			uiTextButton("取消编辑", "放弃编辑待发消息", cancelDisabled, ch.closeQueueEdit)
			ui.Show(func() bool { return problem() != "" }, func() {
				uiTextButton("保留为草稿", "将修改保存为本地草稿",
					func() bool { return !canSave() }, ch.keepQueueEdit)
			}, func() {
				label := func() string {
					ch.stateRev.Get()
					if ch.queueEditing != nil && ch.queueEditing.saving {
						return "保存中"
					}
					return "保存"
				}
				saveDisabled := func() bool {
					ch.stateRev.Get()
					return (ch.queueEditing != nil && ch.queueEditing.saving) || !canSave()
				}
				uiTextButton(label, "保存修改", saveDisabled,
					func() { a.saveQueueEdit(ch, ch.inputText()) })
			})
		})
	})
}

func (a *App) unsentPromptRows(ch *chat) {
	if len(ch.failedDrafts) == 0 {
		return
	}
	ui.Text("未发送的草稿").Style(
		s.Padding(space1, space1+2), s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
	)
	for _, failed := range ch.failedDrafts {
		f := failed
		ui.Row().Key(f.id).Style(
			s.Align(s.Center), s.Padding(space1/2, space1+2), s.Gap(space1),
			s.Radius(radiusSM), s.Background(tokenFillSubtle),
		).Tooltip(f.reason).Children(func() {
			previewPrompt(draftPrompt(f.draft.input, f.draft.attachments))
			if f.draft.input != "" {
				iconButton(copyIcon, "复制文字", barButton, func() {
					mygo.Clipboard.WriteText(f.draft.input)
					a.showToast("已复制草稿文字")
				})
			}
			hasDraft := func() bool {
				ch.stateRev.Get()
				ch.inputSig.Get()
				return ch.hasDraft()
			}
			disabled := func() bool {
				ch.stateRev.Get()
				return ch.queueEditing != nil || ch.preparing != 0
			}
			ui.Show(hasDraft, func() {
				uiTextButton("追加到输入框", "将草稿追加到当前输入末尾", disabled, func() {
					a.appendFailedDraft(ch, f)
				})
			}, func() {
				uiTextButton("替换到输入框", "恢复草稿到输入框", disabled, func() {
					a.restoreFailedDraft(ch, f)
				})
			})
			iconButton(trashIcon, "移除草稿", barButton, func() {
				a.removeFailedDraftWithUndo(ch, f)
			})
		})
	}
}

func previewPrompt(prompt []protocol.ContentBlock) {
	var text string
	var images int
	for _, block := range prompt {
		switch block.Type {
		case protocol.ContentText:
			if text == "" {
				text, _, _ = strings.Cut(strings.TrimSpace(block.Text), "\n")
			}
		case protocol.ContentImage:
			images++
		}
	}
	if images > 0 {
		if text != "" {
			text += " · "
		}
		text += fmt.Sprintf("%d 张图片", images)
	}
	ui.Text(text).Style(
		s.Grow(1), s.MinWidth(0), s.FontSize(uiSize), s.SingleLine(true),
	).Tooltip(text)
}
