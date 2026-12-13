package gui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

type promptSubmission struct {
	request protocol.SendPromptRequest
	draft   promptDraft
}

type failedPrompt struct {
	id     int
	reason string
	draft  promptDraft
}

type promptQueueEdit struct {
	item     protocol.QueuedPrompt
	original promptDraft
	saving   bool
	err      string
}

func (ch *chat) queuedPrompt(id uint64) (protocol.QueuedPrompt, bool) {
	for _, item := range ch.queue.Items {
		if item.ID == id {
			return item, true
		}
	}
	return protocol.QueuedPrompt{}, false
}

func (a *App) editQueuedPrompt(ch *chat, id uint64) {
	if !ch.canEditQueue() {
		return
	}
	item, exists := ch.queuedPrompt(id)
	if !exists || item.Sending || ch.needsReopen {
		return
	}
	orig := ch.promptDraft
	orig.input = ch.inputText()
	ch.queueEditing = &promptQueueEdit{item: item, original: orig}
	draft := ch.promptDraftFrom(item.Prompt)
	ch.setInputDraft(draft)
	a.loadDraftThumbnails(ch, draft.attachments)
}

func (ch *chat) canEditQueue() bool {
	return ch.queueEditing == nil && ch.preparing == 0 && !ch.loading
}

func (ch *chat) setInputDraft(draft promptDraft) {
	ch.promptDraft = draft
	ch.setInput(draft.input)
	ch.menu.cur = completion{}
	ch.bump()
	if ch.composerEl != nil {
		ui.Flush()
		pos := utf8.RuneCountInString(draft.input)
		ch.composerEl.SetTextSelection(pos, pos)
		ch.composerEl.Focus()
	}
}

func (ch *chat) closeQueueEdit() {
	orig := ch.queueEditing.original
	ch.queueEditing = nil
	ch.setInputDraft(orig)
}

func (ch *chat) queueEditProblem() string {
	edit := ch.queueEditing
	if edit.saving {
		return ""
	}
	if edit.err != "" {
		return edit.err
	}
	item, exists := ch.queuedPrompt(edit.item.ID)
	switch {
	case ch.needsReopen:
		return "会话已失效，修改稿可保留为草稿"
	case !exists:
		return "原消息已离开队列"
	case item.Sending:
		return "原消息正在发送"
	case item.Version != edit.item.Version:
		return "原消息已修改"
	default:
		return ""
	}
}

func (a *App) saveQueueEdit(ch *chat, text string) {
	edit := ch.queueEditing
	if edit.saving || ch.preparing != 0 || ch.queueEditProblem() != "" {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" && len(ch.attachments) == 0 {
		return
	}
	ch.err = ""
	edit.saving = true
	ch.bump()
	req := protocol.UpdateQueuedPromptRequest{
		SessionID: ch.id, ID: edit.item.ID, Version: edit.item.Version,
		Prompt: draftPrompt(text, ch.attachments),
	}
	go func() {
		err := a.service.UpdateQueuedPrompt(context.Background(), req)
		a.win.Update(func() {
			if a.chats[req.SessionID] == ch {
				ch.finishQueueEdit(edit, err)
			}
		})
	}()
}

func (ch *chat) finishQueueEdit(edit *promptQueueEdit, err error) {
	if ch.queueEditing != edit {
		return
	}
	if err != nil {
		edit.saving = false
		if errors.Is(err, protocol.ErrQueuedPromptChanged) || errors.Is(err, protocol.ErrNotFound) {
			edit.err = "原消息已不可修改"
		} else {
			ch.err = err.Error()
			ch.focusComposerNow()
		}
		ch.bump()
		return
	}
	ch.closeQueueEdit()
}

func (ch *chat) keepQueueEdit() {
	draft := ch.promptDraft
	draft.input = ch.inputText()
	ch.keepFailedDraft(draft, ch.queueEditProblem())
	ch.closeQueueEdit()
}

func (a *App) deleteQueuedPrompt(ch *chat, item protocol.QueuedPrompt) {
	req := protocol.DeleteQueuedPromptRequest{
		SessionID: ch.id, ID: item.ID, Version: item.Version,
	}
	go func() {
		err := a.service.DeleteQueuedPrompt(context.Background(), req)
		a.win.Update(func() {
			if err != nil && a.chats[req.SessionID] == ch {
				if a.current == ch {
					a.showToast(err.Error())
				} else {
					ch.err = err.Error()
					ch.bump()
				}
			}
		})
	}()
}

func (a *App) resumePromptQueue(ch *chat) {
	if a.branchSwitchPending(ch.cwd, ch.branch.dir) {
		a.showToast(branchSwitchWait)
		return
	}
	if a.worktreeBlocked(ch.cwd) {
		a.showToast("工作树正在维护，请稍后再试")
		return
	}
	if ch.cwdGone && a.askCwdGone(ch) {
		return
	}
	ch.err = ""
	ch.resuming = true
	ch.bump()
	req := protocol.ResumePromptQueueRequest{SessionID: ch.id}
	cwd := ch.cwd
	record := a.wt.recoveries[ch.id]
	go func() {
		err := requireWorktreeRecovery(record, cwd)
		if err == nil {
			err = a.service.ResumePromptQueue(context.Background(), req)
		}
		a.win.Update(func() {
			if a.chats[req.SessionID] == ch {
				ch.resuming = false
				ch.bump()
				a.finish(ch, err)
			}
		})
	}()
}

// keepFailedDraft 保留原始输入。用户可以继续打字，再单独恢复每条退回的草稿。
func (ch *chat) keepFailedDraft(draft promptDraft, reason string) {
	ch.next++
	ch.failedDrafts = append(ch.failedDrafts, failedPrompt{
		id: ch.next, draft: draft, reason: reason,
	})
	ch.bump()
}

func (a *App) restoreFailedDraft(ch *chat, failed failedPrompt) {
	if ch.queueEditing != nil || ch.hasDraft() || ch.preparing != 0 {
		return
	}
	ch.setInputDraft(failed.draft)
	a.loadDraftThumbnails(ch, failed.draft.attachments)
	ch.removeFailedDraft(failed.id)
}

func (a *App) appendFailedDraft(ch *chat, failed failedPrompt) {
	if ch.queueEditing != nil || ch.preparing != 0 {
		return
	}
	if failed.draft.input != "" {
		cur := ch.inputText()
		if cur != "" && !strings.HasSuffix(cur, "\n") {
			cur += "\n"
		}
		ch.setInput(cur + failed.draft.input)
	}
	ch.attachments = append(ch.attachments, failed.draft.attachments...)
	a.loadDraftThumbnails(ch, failed.draft.attachments)
	ch.removeFailedDraft(failed.id)
	ch.focusComposerNow()
}

func (a *App) removeFailedDraftWithUndo(ch *chat, failed failedPrompt) {
	idx := slices.IndexFunc(ch.failedDrafts, func(f failedPrompt) bool { return f.id == failed.id })
	ch.removeFailedDraft(failed.id)
	a.toastUndo("已移除未发送草稿", func() {
		i := min(max(idx, 0), len(ch.failedDrafts))
		ch.failedDrafts = slices.Insert(ch.failedDrafts, i, failed)
		ch.bump()
	})
}

func (ch *chat) removeFailedDraft(id int) {
	ch.failedDrafts = slices.DeleteFunc(ch.failedDrafts, func(f failedPrompt) bool {
		return f.id == id
	})
	ch.bump()
}

func (ch *chat) promptDraftFrom(prompt []protocol.ContentBlock) promptDraft {
	var draft promptDraft
	var texts []string
	for _, block := range prompt {
		switch block.Type {
		case protocol.ContentText:
			texts = append(texts, block.Text)
		case protocol.ContentImage:
			ch.next++
			draft.attachments = append(draft.attachments, &attachment{
				id:   ch.next,
				name: fmt.Sprintf("图片 %d", len(draft.attachments)+1), image: block,
			})
		}
	}
	draft.input = strings.Join(texts, "\n")
	return draft
}

func (a *App) loadDraftThumbnails(ch *chat, attachments []*attachment) {
	for _, f := range attachments {
		if f.bitmap != nil {
			continue
		}
		img := f.image
		go func() {
			bitmap, _ := decodePicture(img, userPictureEdge)
			a.win.Update(func() {
				f.bitmap = bitmap
				ch.bump()
			})
		}()
	}
}

// recoverQueue 在会话失效时把未发送内容留在本地草稿里，供重新打开后恢复。
func (ch *chat) recoverQueue() {
	for _, item := range ch.queue.Items {
		ch.keepFailedDraft(ch.promptDraftFrom(item.Prompt), "会话已失效，待发消息已保留")
	}
}
