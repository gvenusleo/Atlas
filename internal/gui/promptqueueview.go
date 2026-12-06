package gui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const queueInset = space4

func (a *App) promptQueuePanel(c *ui.Context, t *ui.Theme, ch *chat) {
	items := ch.queue.Items
	if ch.needsReopen {
		items = nil
	}
	if len(items) == 0 && len(ch.failedDrafts) == 0 {
		return
	}
	ui.Column(c.Key("prompt-queue")).MarginX(queueInset).Padding(composerPad).Gap(space1).
		Radius(radiusMD, radiusMD, 0, 0).Background(surfaceCanvas(t)).
		BorderWidth(1, 1, 0, 1).BorderColor(borderDefault(t)).Children(func() {
		if ch.queue.Paused && len(items) != 0 {
			ui.Row(c).AlignItems(ui.Center).Gap(space1 + 2).Children(func() {
				reason := ch.queue.Error
				if reason == "" {
					reason = "队列已暂停"
				}
				ui.Text(c, reason).Grow(1).MinWidth(0).FontSize(captionSize).
					TextColor(t.TextMuted).SingleLine().Tooltip(reason)
				resumeDisabled := ch.run.Running || ch.resuming
				uiTextButton(c.Key("resume"), t, "继续发送", "继续发送待发队列", resumeDisabled,
					func() { a.resumePromptQueue(ch) })
			})
		}
		ui.Scroll(c.Key("queue-scroll")).MaxHeight(224).Children(func() {
			ui.Column(c).Gap(space1 / 2).Children(func() {
				var group protocol.PromptDelivery
				for _, item := range items {
					if item.Delivery != group {
						group = item.Delivery
						queueGroup(c.Key(group), t, group)
					}
					a.queuedPromptRow(c.Key(item.ID), t, ch, item)
				}
				a.unsentPromptRows(c.Key("unsent"), t, ch)
			})
		})
	})
}

func queueGroup(c *ui.Context, t *ui.Theme, group protocol.PromptDelivery) {
	label := "下一轮起依次发送"
	if group == protocol.PromptInTurn {
		label = "插入本轮"
	}
	ui.Text(c, label).Padding(space1, space1+2).FontSize(captionSize).TextColor(t.TextMuted)
}

func (a *App) queuedPromptRow(c *ui.Context, t *ui.Theme, ch *chat, item protocol.QueuedPrompt) {
	editing := ch.queueEditing != nil && ch.queueEditing.item.ID == item.ID
	fill := fillSubtle(t)
	if editing {
		fill = fillSelected(t)
	}
	ui.Row(c).MinHeight(barButton+space1).AlignItems(ui.Center).Padding(space1/2, space1+2).
		Gap(space1 + 2).Radius(radiusSM).Background(fill).Children(func() {
		previewPrompt(c, t, item.Prompt)
		switch {
		case item.Sending:
			ui.Text(c, "发送中").TextColor(t.TextMuted).FontSize(captionSize)
			return
		case editing:
			ui.Text(c, "编辑中").TextColor(t.TextMuted).FontSize(captionSize)
			return
		}
		uiIconButton(c.Key("edit"), t, pencilIcon, "编辑", barButton, false, !ch.canEditQueue(),
			func() { a.editQueuedPrompt(ch, item.ID) })
		iconButton(c.Key("delete"), t, trashIcon, "删除", barButton, func() {
			a.deleteQueuedPrompt(ch, item)
		})
	})
}

func (a *App) queueEditActions(c *ui.Context, t *ui.Theme, ch *chat) {
	edit := ch.queueEditing
	if edit == nil {
		return
	}
	ui.Row(c.Key("queue-edit-actions")).AlignItems(ui.Center).Gap(space1+2).
		Padding(space1, composerInset, 0).Children(func() {
		problem := ch.queueEditProblem()
		status := "编辑待发消息"
		if problem != "" {
			status = problem
		}
		ui.Text(c, status).Grow(1).MinWidth(0).FontSize(captionSize).
			TextColor(t.TextMuted).SingleLine().Tooltip(status)
		uiTextButton(c.Key("cancel"), t, "取消编辑", "放弃编辑待发消息",
			edit.saving || ch.preparing != 0, ch.closeQueueEdit)
		canSave := ch.preparing == 0 && ch.hasDraft()
		if problem != "" {
			uiTextButton(c.Key("keep"), t, "保留为草稿", "将修改保存为本地草稿",
				!canSave, ch.keepQueueEdit)
		} else {
			label := "保存"
			if edit.saving {
				label = "保存中"
			}
			uiTextButton(c.Key("save"), t, label, "保存修改", edit.saving || !canSave,
				func() { a.saveQueueEdit(ch, ch.input) })
		}
	})
}

func (a *App) unsentPromptRows(c *ui.Context, t *ui.Theme, ch *chat) {
	if len(ch.failedDrafts) == 0 {
		return
	}
	ui.Text(c, "未发送的草稿").Padding(space1, space1+2).FontSize(captionSize).TextColor(t.TextMuted)
	for _, failed := range ch.failedDrafts {
		ui.Row(c.Key(failed.id)).AlignItems(ui.Center).Padding(space1/2, space1+2).
			Gap(space1).Radius(radiusSM).Background(fillSubtle(t)).Tooltip(failed.reason).
			Children(func() {
				previewPrompt(c, t, draftPrompt(failed.draft.input, failed.draft.attachments))
				if failed.draft.input != "" {
					iconButton(c.Key("copy"), t, copyIcon, "复制文字", barButton, func() {
						mygo.Clipboard.WriteText(failed.draft.input)
						a.toast = "已复制草稿文字"
					})
				}
				if ch.hasDraft() {
					uiTextButton(c.Key("append"), t, "追加到输入框", "将草稿追加到当前输入末尾",
						ch.queueEditing != nil || ch.preparing != 0, func() {
							a.appendFailedDraft(ch, failed)
						})
				} else {
					uiTextButton(c.Key("restore"), t, "替换到输入框", "恢复草稿到输入框",
						ch.queueEditing != nil || ch.preparing != 0, func() {
							a.restoreFailedDraft(ch, failed)
						})
				}
				iconButton(c.Key("discard"), t, trashIcon, "移除草稿", barButton, func() {
					a.removeFailedDraftWithUndo(ch, failed)
				})
			})
	}
}

func previewPrompt(c *ui.Context, t *ui.Theme, prompt []protocol.ContentBlock) {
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
	ui.Text(c, text).Grow(1).MinWidth(0).FontSize(uiSize).SingleLine().Tooltip(text)
}
