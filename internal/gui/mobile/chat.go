package mobile

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
)

type chatItemKind int

const (
	kindUser chatItemKind = iota
	kindAssistant
	kindThinking
	kindTool
	kindNotice
	kindCompaction
	kindSkill
)

type chatItem struct {
	id      int
	kind    chatItemKind
	msgID   string
	text    string
	textSig *ui.Signal[string]
	done    bool
	doneSig *ui.Signal[bool]
	openSig *ui.Signal[bool]
	rev     *ui.Signal[int]
	mermaid kit.MermaidLayouts

	at    time.Time
	seq   int64
	skill string

	callID     string
	tool       string
	title      string
	toolKind   protocol.ToolKind
	status     protocol.ToolStatus
	args       string
	argsStream *strings.Builder
	result     string
	diffs      []protocol.ToolCallDiff
	locations  []protocol.ToolLocation
	pictures   []*ui.Bitmap
	failed     bool
}

type pendingAttachment struct {
	data     string
	mimeType string
	bmp      *ui.Bitmap
}

type chatSession struct {
	id        string
	cwd       string
	title     string
	agentID   string
	agentName string

	epoch       uint64
	historyEnd  int64
	oldest      int64
	starts      int
	loading     bool
	paging      bool
	ready       bool
	invalidated bool
	sending     bool
	choosing    bool
	err         string
	retryNote   string

	caps     protocol.SessionCapabilities
	options  []protocol.ConfigOption
	boolOpts map[string]*ui.Signal[bool]
	usage    protocol.Usage
	run      protocol.RunStateUpdate
	queue    protocol.PromptQueue
	plans    []protocol.PlanState

	items     []*chatItem
	pending   []protocol.Notification // 历史加载期间到达的实时通知，待历史落位后按序号去重回放
	streaming *chatItem
	loadTools map[string]*chatItem

	itemsSig    *ui.Signal[[]*chatItem]
	rev         *ui.Signal[int]
	inputSig    *ui.Signal[string]
	attachments []pendingAttachment
	attachRev   *ui.Signal[int]
	planOpen    *ui.Signal[bool]
	scroll      *ui.ScrollState
}

func (a *App) ensureChat(id string, info protocol.SessionInfo) *chatSession {
	if ch := a.chats[id]; ch != nil {
		if info.Title != "" {
			ch.title = info.Title
		}
		if info.Cwd != "" {
			ch.cwd = info.Cwd
		}
		return ch
	}
	ch := &chatSession{
		id:        id,
		cwd:       info.Cwd,
		title:     info.Title,
		agentID:   info.AgentID,
		agentName: a.agentDisplayName(info.AgentID, info.AgentName),
		caps:      info.Capabilities,
		boolOpts:  make(map[string]*ui.Signal[bool]),
		itemsSig:  ui.NewSignalFunc([]*chatItem(nil), slices.Equal),
		rev:       ui.NewSignal(0),
		inputSig:  ui.NewSignal(""),
		attachRev: ui.NewSignal(0),
		planOpen:  ui.NewSignal(false),
		scroll:    ui.NewScrollState(),
	}
	a.chats[id] = ch
	return ch
}

func (a *App) openSessionInfo(info protocol.SessionInfo) {
	ch := a.ensureChat(info.SessionID, info)
	a.enterChat(ch)
	a.openSavedChat(ch)
}

func (a *App) openChatByID(id string) {
	info := protocol.SessionInfo{SessionID: id}
	for _, s := range a.sessions {
		if s.SessionID == id {
			info = s
			break
		}
	}
	a.openSessionInfo(info)
}

func (a *App) enterChat(ch *chatSession) {
	a.activeChatID = ch.id
	a.restored.SessionID = ch.id
	a.activeChatSig.Set(ch)
	target := "/chat/" + url.PathEscape(ch.id)
	if a.router.Path() != target {
		a.router.Push(target)
	}
}

func (a *App) leaveChat() {
	a.activeChatID = ""
	a.restored.SessionID = ""
	a.activeChatSig.Set(nil)
	a.optionsOpen.Set(false)
	a.router.Back()
}

// openSavedChat 订阅远端会话并拉取最近一页历史，用于初次打开及断连重连后的状态追平。
func (a *App) openSavedChat(ch *chatSession) {
	cli := a.client
	if cli == nil {
		return
	}
	ch.starts++
	gen, cgen, id := ch.starts, a.connGen, ch.id
	ch.loading = true
	ch.ready = false
	ch.invalidated = false
	ch.pending = nil
	ch.err = ""
	bump(ch.rev)

	go func() {
		ctx, cancel := withTimeout()
		defer cancel()
		openResp, openErr := cli.OpenSession(ctx, protocol.OpenSessionRequest{SessionID: id})
		histReq := protocol.ListHistoryRequest{SessionID: id, Limit: historyPage}
		if openErr == nil && openResp.LastSeq > 0 {
			histReq.Before = openResp.LastSeq + 1
		}
		histResp, histErr := cli.ListHistory(ctx, histReq)

		a.post(func() {
			if a.connGen != cgen || ch.starts != gen || a.chats[id] != ch {
				return
			}
			ch.loading = false
			if openErr != nil {
				ch.err = "打开会话失败：" + openErr.Error()
			} else {
				ch.attach(openResp.ConfigOptions, openResp.State)
				ch.historyEnd = openResp.LastSeq
				ch.invalidated = openResp.State.Run.Invalidated
				ch.ready = !ch.invalidated
			}
			if histErr == nil {
				a.replaceHistory(ch, histResp)
			} else if ch.err == "" {
				ch.err = "读取历史失败：" + histErr.Error()
			}
			pending := ch.pending
			ch.pending = nil
			for _, n := range pending {
				a.handleNotification(n)
			}
			bump(ch.rev)
			a.scrollToBottom(ch)
		})
	}()
}

func (a *App) loadOlderHistory(ch *chatSession) {
	cli := a.client
	if cli == nil || ch.paging || ch.oldest <= 1 {
		return
	}
	cgen, id, before := a.connGen, ch.id, ch.oldest
	ch.paging = true
	bump(ch.rev)

	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.ListHistory(ctx, protocol.ListHistoryRequest{
			SessionID: id,
			Before:    before,
			Limit:     historyPage,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen || a.chats[id] != ch {
				return
			}
			ch.paging = false
			if err != nil {
				a.showToast("加载更早历史失败：" + err.Error())
				bump(ch.rev)
				return
			}
			if len(resp.Updates) > 0 {
				a.prependHistory(ch, resp)
			} else {
				ch.oldest = 0
			}
			bump(ch.rev)
		})
	}()
}

func (ch *chatSession) attach(options []protocol.ConfigOption, st protocol.SessionState) {
	if st.Epoch != 0 && ch.epoch != 0 && st.Epoch != ch.epoch {
		ch.run = protocol.RunStateUpdate{}
		ch.queue = protocol.PromptQueue{}
	}
	ch.options = options
	ch.syncOptionSignals()
	ch.epoch = st.Epoch
	ch.agentID = st.AgentID
	if st.AgentName != "" {
		ch.agentName = st.AgentName
	}
	ch.caps = st.Capabilities
	if st.Cwd != "" {
		ch.cwd = st.Cwd
	}
	if st.Title != "" {
		ch.title = st.Title
	}
	ch.usage = st.Usage
	ch.plans = slices.Clone(st.Plans)
	if st.Run.Version >= ch.run.Version {
		ch.run = st.Run
		if st.Run.Error != "" {
			ch.err = st.Run.Error
		}
	}
	if st.Queue.Version >= ch.queue.Version {
		ch.queue = st.Queue
	}
}

func (a *App) replaceHistory(ch *chatSession, resp protocol.ListHistoryResponse) {
	ch.items = nil
	ch.streaming = nil
	ch.oldest = resp.Oldest
	ch.loadTools = make(map[string]*chatItem)
	for _, u := range resp.Updates {
		a.applyUpdate(ch, u, true)
	}
	ch.loadTools = nil
	ch.finishStreaming()
	ch.syncItems()
}

func (a *App) prependHistory(ch *chatSession, resp protocol.ListHistoryResponse) {
	tmp := &chatSession{
		agentID:   ch.agentID,
		loadTools: make(map[string]*chatItem),
	}
	for _, u := range resp.Updates {
		a.applyUpdate(tmp, u, true)
	}
	tmp.finishStreaming()
	ch.items = append(tmp.items, ch.items...)
	ch.oldest = resp.Oldest
	ch.syncItems()
}

func (a *App) handleNotification(n protocol.Notification) {
	if u, ok := n.Update.(protocol.AgentStateUpdate); ok {
		for i := range a.agents {
			if a.agents[i].ID == u.AgentID {
				a.agents[i].Status = u.Status
				a.agents[i].Error = u.Error
				a.agents[i].Subscription = u.Subscription
			}
		}
		bump(a.sessionsRev)
		return
	}
	if u, ok := n.Update.(protocol.SessionListUpdate); ok {
		if u.Deleted && u.SessionID != "" {
			delete(a.chats, u.SessionID)
			if a.activeChatID == u.SessionID {
				a.leaveChat()
			}
		}
		a.refreshSessions()
		return
	}
	ch := a.chats[n.SessionID]
	if ch == nil {
		return
	}
	if ch.loading {
		ch.pending = append(ch.pending, n)
		return
	}
	if n.Epoch != 0 && ch.epoch != 0 && n.Epoch != ch.epoch {
		return
	}
	if n.Seq != 0 && n.Seq <= ch.historyEnd {
		return
	}
	a.applyUpdate(ch, n.Update, false)
	if n.Seq > ch.historyEnd {
		ch.historyEnd = n.Seq
	}
	switch u := n.Update.(type) {
	case protocol.SessionInfoUpdate:
		a.refreshSessions()
	case protocol.RunStateUpdate:
		if !u.Running {
			a.refreshSessions()
		}
	}
}

func (a *App) applyUpdate(ch *chatSession, u protocol.Update, loading bool) {
	switch u := u.(type) {
	case protocol.UserMessageChunk:
		a.applyUserChunk(ch, u)
	case protocol.AgentMessageChunk:
		a.applyTextStream(ch, kindAssistant, u.MessageID, u.Content.Text, u.At, loading)
	case protocol.AgentThoughtChunk:
		a.applyTextStream(ch, kindThinking, u.MessageID, u.Content.Text, time.Time{}, loading)
	case protocol.AssistantMessageSaved:
		ch.dropMessageItems(u.MessageID)
		for _, sub := range u.Updates {
			a.applyUpdate(ch, sub, true)
		}
		ch.finishStreaming()
		ch.syncItems()
	case protocol.ToolCall:
		a.applyToolCall(ch, u)
	case protocol.ToolCallUpdate:
		a.applyToolCallUpdate(ch, u)
	case protocol.CompactionUpdate:
		a.applyCompaction(ch, u)
	case protocol.Notice:
		ch.finishStreaming()
		a.addItem(ch, kindNotice, u.Title)
		ch.syncItems()
	case protocol.SessionInfoUpdate:
		ch.title = u.Title
		bump(ch.rev)
	case protocol.ConfigOptionUpdate:
		ch.options = u.ConfigOptions
		ch.syncOptionSignals()
		bump(ch.rev)
	case protocol.UsageUpdate:
		ch.usage = u.Usage
		bump(ch.rev)
	case protocol.RunStateUpdate:
		ch.applyRunState(u)
	case protocol.PromptQueueUpdate:
		if u.Version >= ch.queue.Version {
			ch.queue = u.PromptQueue
			bump(ch.rev)
		}
	case protocol.RequestRetryUpdate:
		ch.dropMessageItems(u.MessageID)
		ch.retryNote = fmt.Sprintf("请求重试中（%d/%d）：%s", u.Attempt, u.Max, u.Error)
		ch.syncItems()
		bump(ch.rev)
	case protocol.PlanUpdate:
		ch.applyPlan(u)
		bump(ch.rev)
	}
}

func (ch *chatSession) applyRunState(u protocol.RunStateUpdate) {
	if u.Version < ch.run.Version {
		return
	}
	ch.run = u
	ch.retryNote = ""
	if u.Invalidated {
		ch.invalidated = true
		ch.ready = false
	}
	if u.Error != "" {
		ch.err = u.Error
	} else if u.Running {
		ch.err = ""
	}
	if !u.Running {
		ch.finishStreaming()
	}
	bump(ch.rev)
}

func (ch *chatSession) syncOptionSignals() {
	if ch.boolOpts == nil {
		ch.boolOpts = make(map[string]*ui.Signal[bool])
	}
	for _, opt := range ch.options {
		if opt.Type != protocol.ConfigTypeBoolean {
			continue
		}
		if sig := ch.boolOpts[opt.ID]; sig != nil {
			if sig.Peek() != opt.BoolValue {
				sig.Set(opt.BoolValue)
			}
		} else {
			ch.boolOpts[opt.ID] = ui.NewSignal(opt.BoolValue)
		}
	}
}

func (ch *chatSession) boolOptSignal(id string, initial bool) *ui.Signal[bool] {
	if ch.boolOpts == nil {
		ch.boolOpts = make(map[string]*ui.Signal[bool])
	}
	sig := ch.boolOpts[id]
	if sig == nil {
		sig = ui.NewSignal(initial)
		ch.boolOpts[id] = sig
	}
	return sig
}

func (ch *chatSession) boolOptValue(id string) bool {
	for _, opt := range ch.options {
		if opt.ID == id {
			return opt.BoolValue
		}
	}
	return false
}

func (a *App) scrollToBottom(ch *chatSession) {
	if ch == nil || ch.scroll == nil {
		return
	}
	a.post(func() {
		if ch.scroll != nil {
			ch.scroll.ScrollTo(0, ch.scroll.MaxY())
		}
	})
}

func (a *App) applyUserChunk(ch *chatSession, u protocol.UserMessageChunk) {
	ch.finishStreaming()
	if u.Skill != "" {
		it := a.addItem(ch, kindSkill, u.Content.Text)
		it.msgID, it.skill, it.seq, it.at = u.MessageID, u.Skill, u.Seq, u.At
		ch.syncItems()
		return
	}
	var it *chatItem
	if n := len(ch.items); n > 0 && ch.items[n-1].kind == kindUser &&
		ch.items[n-1].msgID == u.MessageID && u.MessageID != "" {
		it = ch.items[n-1]
	} else {
		it = a.addItem(ch, kindUser, "")
		it.msgID, it.seq, it.at = u.MessageID, u.Seq, u.At
	}
	switch u.Content.Type {
	case protocol.ContentImage:
		if bmp, err := kit.DecodePicture(u.Content, 512); err == nil && bmp != nil {
			it.pictures = append(it.pictures, bmp)
			bump(it.rev)
		}
	default:
		if it.text != "" && u.Content.Text != "" {
			it.setText(it.text + "\n" + u.Content.Text)
		} else if u.Content.Text != "" {
			it.setText(u.Content.Text)
		}
	}
	ch.syncItems()
}

func (a *App) applyTextStream(
	ch *chatSession, kind chatItemKind, msgID, delta string, at time.Time, loading bool,
) {
	if delta == "" {
		return
	}
	it := ch.streaming
	if it == nil || it.kind != kind || it.msgID != msgID {
		ch.finishStreaming()
		it = a.addItem(ch, kind, "")
		it.msgID = msgID
		it.at = at
		it.setDone(loading)
		ch.streaming = it
		ch.syncItems()
	}
	it.setText(it.text + delta)
}

func (a *App) applyToolCall(ch *chatSession, u protocol.ToolCall) {
	it, added := a.findOrAddTool(ch, u.ToolCallID)
	it.msgID = cmp.Or(u.MessageID, it.msgID)
	it.tool = cmp.Or(u.Name, it.tool)
	it.title = cmp.Or(u.Title, u.Name, it.title)
	if u.Kind != "" {
		it.toolKind = u.Kind
	}
	if u.Status != "" {
		it.status = u.Status
		it.failed = u.Status == protocol.ToolFailed
		it.setDone(u.Status == protocol.ToolCompleted || u.Status == protocol.ToolFailed)
	}
	if len(u.RawInput) > 0 {
		it.args = formatRawJSON(u.RawInput)
	}
	if len(u.Locations) > 0 {
		it.locations = u.Locations
	}
	appendToolContents(it, u.Content)
	bump(it.rev)
	if added {
		ch.syncItems()
	}
}

func (a *App) applyToolCallUpdate(ch *chatSession, u protocol.ToolCallUpdate) {
	it, added := a.findOrAddTool(ch, u.ToolCallID)
	if u.Title != "" {
		it.title = u.Title
	}
	if u.Kind != "" {
		it.toolKind = u.Kind
	}
	if u.InputDelta != "" {
		if it.argsStream == nil {
			it.argsStream = &strings.Builder{}
		}
		it.argsStream.WriteString(u.InputDelta)
		it.args = it.argsStream.String()
	}
	if len(u.RawInput) > 0 {
		it.args = formatRawJSON(u.RawInput)
	}
	if len(u.Locations) > 0 {
		it.locations = u.Locations
	}
	appendToolContents(it, u.Content)
	if u.Status != "" {
		it.status = u.Status
		it.failed = u.Status == protocol.ToolFailed
		it.setDone(u.Status == protocol.ToolCompleted || u.Status == protocol.ToolFailed)
	}
	bump(it.rev)
	if added {
		ch.syncItems()
	}
}

func appendToolContents(it *chatItem, contents []protocol.ToolCallContent) {
	for _, c := range contents {
		switch c.Type {
		case protocol.ToolContentDiff:
			if c.Diff != nil {
				it.diffs = append(it.diffs, *c.Diff)
			}
		case protocol.ToolContentBlock:
			if c.Content.Type == protocol.ContentImage {
				if bmp, err := kit.DecodePicture(c.Content, 512); err == nil && bmp != nil {
					it.pictures = append(it.pictures, bmp)
				}
			} else if c.Content.Text != "" {
				if it.result != "" {
					it.result += "\n"
				}
				it.result += c.Content.Text
			}
		}
	}
}

func (a *App) applyCompaction(ch *chatSession, u protocol.CompactionUpdate) {
	var it *chatItem
	for _, existing := range slices.Backward(ch.items) {
		if existing.kind == kindCompaction && existing.callID == u.CompactionID {
			it = existing
			break
		}
	}
	if it == nil {
		ch.finishStreaming()
		it = a.addItem(ch, kindCompaction, "")
		it.callID = u.CompactionID
		ch.syncItems()
	}
	switch u.Status {
	case protocol.CompactionInProgress:
		it.setDone(false)
	case protocol.CompactionCompleted:
		it.setText(u.Summary)
		it.setDone(true)
	case protocol.CompactionFailed, protocol.CompactionCancelled:
		it.failed = u.Status == protocol.CompactionFailed
		it.setText(cmp.Or(u.Error, "压缩已取消"))
		it.setDone(true)
	}
}

func (a *App) findOrAddTool(ch *chatSession, callID string) (*chatItem, bool) {
	if ch.loadTools != nil {
		if it := ch.loadTools[callID]; it != nil {
			return it, false
		}
	}
	for _, it := range slices.Backward(ch.items) {
		if it.kind == kindTool && it.callID == callID {
			return it, false
		}
	}
	ch.finishStreaming()
	it := a.addItem(ch, kindTool, "")
	it.callID = callID
	it.status = protocol.ToolPending
	it.setDone(false)
	if ch.loadTools != nil {
		ch.loadTools[callID] = it
	}
	return it, true
}

func (a *App) addItem(ch *chatSession, kind chatItemKind, text string) *chatItem {
	a.nextItemID++
	it := &chatItem{
		id:      a.nextItemID,
		kind:    kind,
		text:    text,
		textSig: ui.NewSignal(text),
		done:    true,
		doneSig: ui.NewSignal(true),
		openSig: ui.NewSignal(false),
		rev:     ui.NewSignal(0),
	}
	ch.items = append(ch.items, it)
	return it
}

func (ch *chatSession) finishStreaming() {
	if ch.streaming != nil {
		ch.streaming.setDone(true)
		ch.streaming = nil
	}
}

func (ch *chatSession) dropMessageItems(msgID string) {
	if msgID == "" {
		return
	}
	ch.finishStreaming()
	ch.items = slices.DeleteFunc(ch.items, func(it *chatItem) bool {
		return it.msgID == msgID && it.kind != kindUser
	})
}

func (ch *chatSession) applyPlan(u protocol.PlanUpdate) {
	idx := slices.IndexFunc(ch.plans, func(p protocol.PlanState) bool {
		return p.ID == u.Plan.ID
	})
	if u.Removed {
		if idx >= 0 {
			ch.plans = slices.Delete(ch.plans, idx, idx+1)
		}
		return
	}
	if idx >= 0 {
		ch.plans[idx] = u.Plan
	} else {
		ch.plans = append(ch.plans, u.Plan)
	}
}

func (ch *chatSession) syncItems() {
	if ch.itemsSig != nil {
		ch.itemsSig.Set(slices.Clone(ch.items))
	}
}

func (it *chatItem) setText(v string) {
	it.text = v
	if it.textSig != nil {
		it.textSig.Set(v)
	}
}

func (it *chatItem) setDone(v bool) {
	it.done = v
	if it.doneSig != nil {
		it.doneSig.Set(v)
	}
	bump(it.rev)
}

func (a *App) buildPromptRequest(
	ch *chatSession, text string, atts []pendingAttachment,
) (protocol.SendPromptRequest, bool) {
	blocks := make([]protocol.ContentBlock, 0, len(atts)+1)
	if text != "" {
		blocks = append(blocks, protocol.Text(text))
	}
	for _, att := range atts {
		blocks = append(blocks, protocol.Image(att.data, att.mimeType))
	}
	req := protocol.SendPromptRequest{SessionID: ch.id, Prompt: blocks}
	if ch.run.Running {
		req.RunID = ch.run.RunID
		switch {
		case ch.caps.NextTurnQueue:
			req.Delivery = protocol.PromptNextTurn
		case ch.caps.InTurnQueue:
			req.Delivery = protocol.PromptInTurn
		default:
			a.showToast("当前会话运行中且不支持排队发送")
			return protocol.SendPromptRequest{}, false
		}
	}
	return req, true
}

func (a *App) sendPrompt(ch *chatSession) {
	cli := a.client
	if cli == nil {
		a.showToast("尚未连接到桌面端")
		return
	}
	if !ch.ready || ch.sending {
		return
	}
	text := strings.TrimSpace(ch.inputSig.Peek())
	atts := slices.Clone(ch.attachments)
	if text == "" && len(atts) == 0 {
		return
	}
	req, ok := a.buildPromptRequest(ch, text, atts)
	if !ok {
		return
	}
	ch.inputSig.Set("")
	ch.attachments = nil
	bump(ch.attachRev)
	ch.sending = true
	ch.err = ""
	bump(ch.rev)

	cgen, id := a.connGen, ch.id
	go func() {
		ctx, cancel := withTimeout()
		_, err := cli.SendPrompt(ctx, req)
		cancel()
		a.post(func() {
			if a.connGen != cgen || a.chats[id] != ch {
				return
			}
			ch.sending = false
			if err != nil {
				if strings.TrimSpace(ch.inputSig.Peek()) == "" && len(ch.attachments) == 0 {
					ch.inputSig.Set(text)
					ch.attachments = atts
					bump(ch.attachRev)
				}
				ch.err = "发送失败：" + err.Error()
			} else {
				mygo.Haptics.Light()
				a.scrollToBottom(ch)
			}
			bump(ch.rev)
		})
	}()
}

func (a *App) cancelTurn(ch *chatSession) {
	cli := a.client
	if cli == nil || !ch.run.Running {
		return
	}
	cgen, id, runID := a.connGen, ch.id, ch.run.RunID
	go func() {
		ctx, cancel := withTimeout()
		err := cli.CancelTurn(ctx, protocol.CancelTurnRequest{SessionID: id, RunID: runID})
		cancel()
		a.post(func() {
			if a.connGen != cgen || a.chats[id] != ch {
				return
			}
			if err != nil {
				a.showToast("停止失败：" + err.Error())
				return
			}
			mygo.Haptics.Medium()
		})
	}()
}

func (a *App) setConfigOption(ch *chatSession, configID, value string, boolVal *bool) {
	cli := a.client
	if cli == nil || ch.choosing {
		return
	}
	cgen, id := a.connGen, ch.id
	ch.choosing = true
	bump(ch.rev)

	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.SetConfigOption(ctx, protocol.SetConfigOptionRequest{
			SessionID: id,
			ConfigID:  configID,
			Value:     value,
			BoolValue: boolVal,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen || a.chats[id] != ch {
				return
			}
			ch.choosing = false
			if err != nil {
				ch.syncOptionSignals()
				a.showToast("切换配置失败：" + err.Error())
			} else {
				ch.options = resp.ConfigOptions
				ch.syncOptionSignals()
				mygo.Haptics.Selection()
			}
			bump(ch.rev)
		})
	}()
}

func (a *App) deleteQueuedPrompt(ch *chatSession, q protocol.QueuedPrompt) {
	cli := a.client
	if cli == nil {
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
	if cli == nil {
		return
	}
	cgen, id := a.connGen, ch.id
	go func() {
		ctx, cancel := withTimeout()
		err := cli.ResumePromptQueue(ctx, protocol.ResumePromptQueueRequest{SessionID: id})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			if err != nil {
				a.showToast("恢复待发队列失败：" + err.Error())
			}
		})
	}()
}

func (a *App) pickImages(ch *chatSession) {
	cgen, id := a.connGen, ch.id
	go func() {
		paths, err := imagepicker.Pick(context.Background(), imagepicker.Options{
			Kind:  imagepicker.Images,
			Limit: 4,
		})
		if err != nil {
			a.post(func() {
				if errors.Is(err, errors.ErrUnsupported) {
					a.showToast("当前平台不支持系统相册选择")
					return
				}
				a.showToast("选择图片失败：" + err.Error())
			})
			return
		}
		if len(paths) == 0 {
			return
		}
		var added []pendingAttachment
		var firstErr error
		for _, p := range paths {
			raw, rerr := os.ReadFile(p)
			if rerr != nil {
				firstErr = cmp.Or(firstErr, rerr)
				continue
			}
			img, perr := imaging.PrepareBytes(raw)
			if perr != nil {
				firstErr = cmp.Or(firstErr, perr)
				continue
			}
			bmp, _ := kit.DecodePicture(protocol.Image(img.Data, img.MIMEType), 256)
			added = append(added, pendingAttachment{
				data:     img.Data,
				mimeType: img.MIMEType,
				bmp:      bmp,
			})
		}
		a.post(func() {
			if a.connGen != cgen || a.chats[id] != ch {
				return
			}
			if len(added) > 0 {
				ch.attachments = append(ch.attachments, added...)
				bump(ch.attachRev)
			}
			if firstErr != nil {
				a.showToast("部分图片处理失败：" + firstErr.Error())
			}
		})
	}()
}

func (a *App) removeAttachment(ch *chatSession, idx int) {
	if idx < 0 || idx >= len(ch.attachments) {
		return
	}
	ch.attachments = slices.Delete(ch.attachments, idx, idx+1)
	bump(ch.attachRev)
}

func (a *App) copyText(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	mygo.Clipboard.WriteText(text)
	mygo.Haptics.Light()
	a.showToast("已复制到剪贴板")
}

func (a *App) openSelectText(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	a.selectTextSig.Set(text)
	a.selectOpen.Set(true)
}

func formatRawJSON(raw jsontext.Value) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 4000 {
		return s[:4000] + "\n…"
	}
	return s
}

func queuedSummary(q protocol.QueuedPrompt) string {
	var parts []string
	imgCount := 0
	for _, b := range q.Prompt {
		if b.Type == protocol.ContentImage {
			imgCount++
		} else if t := strings.TrimSpace(b.Text); t != "" {
			parts = append(parts, t)
		}
	}
	out := strings.Join(parts, " ")
	if imgCount > 0 {
		tag := fmt.Sprintf("[%d 张图片]", imgCount)
		if out == "" {
			return tag
		}
		return out + " " + tag
	}
	return cmp.Or(out, "待发消息")
}
