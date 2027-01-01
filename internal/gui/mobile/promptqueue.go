package mobile

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

type promptDraft struct {
	text        string
	attachments []pendingAttachment
}

type promptQueueEdit struct {
	item     protocol.QueuedPrompt
	original promptDraft
	saving   bool
	err      string
}

func (ch *chatSession) hasDraft() bool {
	return strings.TrimSpace(ch.inputSig.Peek()) != "" || len(ch.attachments) > 0
}

func (ch *chatSession) imageBusy() bool {
	return ch.pickingImgs || ch.preparingImgs > 0
}

func (ch *chatSession) queuedPrompt(id uint64) (protocol.QueuedPrompt, bool) {
	for _, item := range ch.queue.Items {
		if item.ID == id {
			return item, true
		}
	}
	return protocol.QueuedPrompt{}, false
}

func (ch *chatSession) canEditQueue() bool {
	return ch.queueEditing == nil && !ch.imageBusy() &&
		!ch.loading && !ch.sending && ch.ready && !ch.invalidated
}

func (ch *chatSession) queueEditSaving() bool {
	return ch.queueEditing != nil && ch.queueEditing.saving
}

func (ch *chatSession) queueEditProblem() string {
	edit := ch.queueEditing
	if edit == nil || edit.saving {
		return ""
	}
	if edit.err != "" {
		return edit.err
	}
	item, exists := ch.queuedPrompt(edit.item.ID)
	switch {
	case ch.invalidated || ch.id == "":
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

func buildPromptBlocks(text string, atts []pendingAttachment) []protocol.ContentBlock {
	blocks := make([]protocol.ContentBlock, 0, len(atts)+1)
	if text != "" {
		blocks = append(blocks, protocol.Text(text))
	}
	for _, att := range atts {
		blocks = append(blocks, protocol.Image(att.data, att.mimeType))
	}
	return blocks
}

func promptDraftFrom(prompt []protocol.ContentBlock) promptDraft {
	var draft promptDraft
	var texts []string
	for _, block := range prompt {
		switch block.Type {
		case protocol.ContentText:
			texts = append(texts, block.Text)
		case protocol.ContentImage:
			draft.attachments = append(draft.attachments, pendingAttachment{
				data:     block.Data,
				mimeType: block.MimeType,
			})
		}
	}
	draft.text = strings.Join(texts, "\n")
	return draft
}

func (ch *chatSession) appendFailedDraft(text string, atts []pendingAttachment, reason string) {
	if text == "" && len(atts) == 0 {
		return
	}
	ch.nextDraftID++
	ch.failedDrafts = append(ch.failedDrafts, failedDraft{
		id:          "fd-" + strconv.Itoa(ch.nextDraftID),
		text:        text,
		attachments: atts,
		reason:      reason,
	})
}

func (a *App) setComposerDraft(ch *chatSession, draft promptDraft) {
	ch.inputSig.Set(draft.text)
	ch.attachments = slices.Clone(draft.attachments)
	bump(ch.attachRev)
	bump(ch.rev)
	if a.current != ch || ch.composerEl == nil {
		return
	}
	ui.Flush()
	if a.current == ch && ch.composerEl != nil {
		pos := utf8.RuneCountInString(draft.text)
		ch.composerEl.SetTextSelection(pos, pos)
		ch.composerEl.Focus()
	}
}

func (a *App) decodeDraftThumbnails(ch *chatSession, atts []pendingAttachment) {
	for _, att := range atts {
		if att.bmp != nil {
			continue
		}
		data, mimeType := att.data, att.mimeType
		go func() {
			bmp, _ := kit.DecodePicture(protocol.Image(data, mimeType), 256)
			if bmp == nil {
				return
			}
			a.post(func() {
				changed := false
				for i := range ch.attachments {
					if ch.attachments[i].bmp == nil &&
						ch.attachments[i].data == data &&
						ch.attachments[i].mimeType == mimeType {
						ch.attachments[i].bmp = bmp
						changed = true
					}
				}
				if changed {
					bump(ch.attachRev)
				}
			})
		}()
	}
}

func (a *App) editQueuedPrompt(ch *chatSession, id uint64) {
	if !ch.canEditQueue() {
		return
	}
	item, exists := ch.queuedPrompt(id)
	if !exists || item.Sending {
		return
	}
	orig := promptDraft{
		text:        ch.inputSig.Peek(),
		attachments: slices.Clone(ch.attachments),
	}
	ch.queueEditing = &promptQueueEdit{item: item, original: orig}
	draft := promptDraftFrom(item.Prompt)
	a.setComposerDraft(ch, draft)
	a.decodeDraftThumbnails(ch, draft.attachments)
}

func (a *App) cancelQueueEdit(ch *chatSession) {
	if ch.queueEditing == nil || ch.queueEditing.saving || ch.imageBusy() || ch.loading {
		return
	}
	a.closeQueueEdit(ch)
}

func (a *App) closeQueueEdit(ch *chatSession) {
	if ch.queueEditing == nil {
		return
	}
	orig := ch.queueEditing.original
	ch.queueEditing = nil
	a.setComposerDraft(ch, orig)
}

func (a *App) saveQueueEdit(ch *chatSession) {
	cli := a.client
	edit := ch.queueEditing
	if cli == nil || edit == nil || edit.saving || ch.loading || !ch.ready ||
		ch.id == "" || ch.imageBusy() || ch.queueEditProblem() != "" {
		return
	}
	text := strings.TrimSpace(ch.inputSig.Peek())
	atts := slices.Clone(ch.attachments)
	if text == "" && len(atts) == 0 {
		return
	}
	edit.saving = true
	edit.err = ""
	bump(ch.rev)

	cgen, id := a.connGen, ch.id
	req := protocol.UpdateQueuedPromptRequest{
		SessionID: id,
		ID:        edit.item.ID,
		Version:   edit.item.Version,
		Prompt:    buildPromptBlocks(text, atts),
	}
	go func() {
		ctx, cancel := withTimeout()
		err := cli.UpdateQueuedPrompt(ctx, req)
		cancel()
		a.post(func() {
			if a.connGen != cgen || a.chats[id] != ch {
				return
			}
			a.finishQueueEdit(ch, edit, err)
		})
	}()
}

func (a *App) finishQueueEdit(ch *chatSession, edit *promptQueueEdit, err error) {
	if ch.queueEditing != edit {
		return
	}
	if err != nil {
		edit.saving = false
		if errors.Is(err, protocol.ErrQueuedPromptChanged) || errors.Is(err, protocol.ErrNotFound) {
			edit.err = "原消息已不可修改"
		} else {
			a.showToast("保存待发消息失败：" + err.Error())
		}
		bump(ch.rev)
		return
	}
	mygo.Haptics.Light()
	a.closeQueueEdit(ch)
}

func (a *App) keepQueueEdit(ch *chatSession) {
	if ch.queueEditing == nil || ch.queueEditing.saving || ch.imageBusy() {
		return
	}
	text := strings.TrimSpace(ch.inputSig.Peek())
	atts := slices.Clone(ch.attachments)
	ch.appendFailedDraft(text, atts, ch.queueEditProblem())
	a.closeQueueEdit(ch)
}

func (a *App) deleteQueuedPrompt(ch *chatSession, q protocol.QueuedPrompt) {
	cli := a.client
	if cli == nil || ch.id == "" {
		return
	}
	cgen, id := a.connGen, ch.id
	go func() {
		ctx, cancel := withTimeout()
		err := cli.DeleteQueuedPrompt(ctx, protocol.DeleteQueuedPromptRequest{
			SessionID: id,
			ID:        q.ID,
			Version:   q.Version,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			if err != nil {
				a.showToast("移除待发消息失败：" + err.Error())
			}
		})
	}()
}

func (a *App) resumePromptQueue(ch *chatSession) {
	cli := a.client
	if cli == nil || ch.id == "" || ch.resuming {
		return
	}
	cgen, id := a.connGen, ch.id
	ch.resuming = true
	bump(ch.rev)
	go func() {
		ctx, cancel := withTimeout()
		err := cli.ResumePromptQueue(ctx, protocol.ResumePromptQueueRequest{SessionID: id})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			ch.resuming = false
			bump(ch.rev)
			if err != nil {
				a.showToast("恢复待发队列失败：" + err.Error())
			}
		})
	}()
}
