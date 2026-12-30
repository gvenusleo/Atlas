package mobile

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	maxIdleChats           = 5
	maxIdleChatsBackground = 1
)

type pendingAttachment struct {
	data     string
	mimeType string
	bmp      *ui.Bitmap
}

type failedDraft struct {
	id          string
	text        string
	attachments []pendingAttachment
	reason      string
}

type chatSession struct {
	key       string // 本地稳定标识，新会话入库前后不变
	id        string // 远端会话 ID；空白新建态启动前为空
	cwd       string
	title     string
	agentID   string
	agentName string

	agentStatus     protocol.AgentStatus
	agentError      string
	agentStderr     string
	agentStderrOpen bool
	auth            *protocol.AuthChallenge
	authErr         string
	reconnecting    bool
	authenticating  bool

	used         uint64
	epoch        uint64
	historyEnd   int64
	starts       int
	saved        bool
	starting     bool
	loading      bool
	paging       bool
	pagingErr    string
	ready        bool
	invalidated  bool
	sending      bool
	resuming     bool
	choosing     bool
	readActivity string
	err          string
	retryNote    string
	lastRunText  string

	caps         protocol.SessionCapabilities
	options      []protocol.ConfigOption
	thinkingIdx  *ui.Signal[int]
	usage        protocol.Usage
	run          protocol.RunStateUpdate
	runSig       *ui.Signal[protocol.RunStateUpdate]
	taskRunSince time.Time
	taskRunSig   *ui.Signal[protocol.RunStateUpdate]
	queue        protocol.PromptQueue
	plans        []protocol.PlanState

	lastPrompt    []protocol.ContentBlock
	failedDrafts  []failedDraft
	nextDraftID   int
	pickingImgs   bool
	preparingImgs int

	stream       *kit.Stream
	side         *kit.SideChat
	subagents    protocol.SubagentState
	subagentsSig *ui.Signal[protocol.SubagentState]
	mdImages     kit.MarkdownImages
	pending      []protocol.Notification // 历史加载期间到达的实时通知

	rev          *ui.Signal[int]
	inputSig     *ui.Signal[string]
	composerEl   ui.Element
	sideInputEl  ui.Element
	attachments  []pendingAttachment
	attachRev    *ui.Signal[int]
	planOpen     *ui.Signal[bool]
	listEl       *ui.ListElement[*kit.ChatBlock, int]
	listScroll   *ui.ScrollState
	sideListEl   *ui.ListElement[*kit.ChatBlock, int]
	sideScroll   *ui.ScrollState
	inspector    *mobileInspector
	hasRepos     bool
	repoProbed   bool
	repoProbeGen int
}

func (a *App) newChatSession(id string, info protocol.SessionInfo) *chatSession {
	st := kit.NewStream()
	st.External = info.AgentID != ""
	return &chatSession{
		key:          a.nextLocalChatKey(),
		id:           id,
		cwd:          info.Cwd,
		title:        info.Title,
		agentID:      info.AgentID,
		agentName:    a.agentDisplayName(info.AgentID, info.AgentName),
		caps:         info.Capabilities,
		thinkingIdx:  ui.NewSignal(0),
		runSig:       ui.NewSignal(protocol.RunStateUpdate{}),
		taskRunSig:   ui.NewSignal(protocol.RunStateUpdate{}),
		stream:       st,
		side:         kit.NewSideChat(),
		subagentsSig: ui.NewSignalFunc(protocol.SubagentState{}, kit.SubagentStateEqual),
		rev:          ui.NewSignal(0),
		inputSig:     ui.NewSignal(""),
		attachRev:    ui.NewSignal(0),
		planOpen:     ui.NewSignal(false),
		listScroll:   ui.NewScrollState(),
		sideScroll:   ui.NewScrollState(),
	}
}

func (ch *chatSession) resetInFlight() {
	ch.readActivity = ""
	ch.ready = false
	ch.starting = false
	ch.loading = false
	ch.paging = false
	ch.pagingErr = ""
	ch.sending = false
	ch.side.Sending = false
	ch.side.Clearing = false
	ch.side.Bump()
	ch.resuming = false
	ch.choosing = false
	ch.reconnecting = false
	ch.authenticating = false
	ch.pending = nil
	ch.repoProbeGen++
	if ch.inspector != nil {
		ch.inspector.resetInFlight()
	}
	bump(ch.rev)
}

func (ch *chatSession) canRetryRun() bool {
	return !ch.run.Running && ch.err != "" && ch.err == ch.run.Error && len(ch.lastPrompt) > 0
}

func (ch *chatSession) acceptsImages() bool {
	return kit.AcceptsImages(ch.agentID, ch.caps, ch.options)
}

func (ch *chatSession) noImagesHint() string {
	if ch.agentID != "" {
		return "当前外部 Agent 不接受图片"
	}
	return "当前模型不接受图片"
}

func (ch *chatSession) unsavedDraft() bool {
	return !ch.saved && !ch.loading && !ch.sending && !ch.run.Running &&
		len(ch.stream.Items) == 0 && ch.stream.Oldest == 0
}

func (ch *chatSession) fresh() bool {
	return ch.unsavedDraft() && !ch.side.HasContent()
}

func (ch *chatSession) setRun(u protocol.RunStateUpdate) {
	ch.run = u
	ch.runSig.Set(u)
	ch.syncTaskRun()
}

func (ch *chatSession) syncTaskRun() {
	next, since := kit.ComputeTaskRun(ch.taskRunSince, ch.run, ch.subagents)
	ch.taskRunSince = since
	if ch.taskRunSig != nil {
		ch.taskRunSig.Set(next)
	}
}

func (ch *chatSession) option(id string) (protocol.ConfigOption, bool) {
	for _, opt := range ch.options {
		if opt.ID == id {
			return opt, true
		}
	}
	return protocol.ConfigOption{}, false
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
	ch := a.newChatSession(id, info)
	ch.saved = true
	a.chats[id] = ch
	return ch
}

func (a *App) touchChat(ch *chatSession) {
	if ch == nil {
		return
	}
	a.chatUse++
	ch.used = a.chatUse
}

func (a *App) canEvictChat(ch *chatSession) bool {
	if ch == nil || ch == a.current || ch.id == "" || !ch.saved {
		return false
	}
	if ch.agentID != "" && !ch.caps.CanReload {
		return false
	}
	if (ch.ready && ch.run.Running) || ch.side.Run.Running || ch.side.Sending ||
		ch.side.Clearing || ch.sending || ch.loading || ch.paging ||
		ch.hasRunningSubagent() || ch.hasPendingAutoWake() ||
		ch.choosing || ch.resuming || ch.reconnecting || ch.authenticating ||
		ch.pickingImgs || ch.preparingImgs > 0 {
		return false
	}
	if len(ch.queue.Items) > 0 || len(ch.failedDrafts) > 0 ||
		len(ch.attachments) > 0 || strings.TrimSpace(ch.inputSig.Peek()) != "" ||
		strings.TrimSpace(ch.side.InputSig.Peek()) != "" {
		return false
	}
	return true
}

// queueSessionOp 保证同一会话的打开与退订按主线程发起顺序串行执行，
// 避免回收发起的 CloseSession 晚于重开的 OpenSession 到达桌面端而静默取消新订阅。
func (a *App) queueSessionOp(id string) (wait, finish func()) {
	if id == "" {
		return func() {}, func() {}
	}
	if a.sessionOps == nil {
		a.sessionOps = map[string]chan struct{}{}
	}
	prev := a.sessionOps[id]
	done := make(chan struct{})
	a.sessionOps[id] = done
	finish = sync.OnceFunc(func() {
		close(done)
		a.post(func() {
			if a.sessionOps[id] == done {
				delete(a.sessionOps, id)
			}
		})
	})
	wait = func() {
		if prev != nil {
			<-prev
		}
	}
	return wait, finish
}

func (a *App) closeSession(cli *ws.Client, id string) {
	if cli == nil || id == "" {
		return
	}
	waitOp, finishOp := a.queueSessionOp(id)
	go func() {
		defer finishOp()
		waitOp()
		ctx, cancel := withTimeout()
		_ = cli.CloseSession(ctx, protocol.CloseSessionRequest{SessionID: id})
		cancel()
	}()
}

// evictIdleChats 按最近查看时间淘汰超出前台上限的后台空闲会话并通知服务端退订，
// 避免长期浏览历史在移动端累积内存并在桌面端钉死过多会话订阅。
func (a *App) evictIdleChats() {
	a.evictIdleChatsLimit(maxIdleChats)
}

func (a *App) evictIdleChatsLimit(limit int) {
	var idle []*chatSession
	for _, ch := range a.chats {
		if !a.canEvictChat(ch) {
			continue
		}
		idle = append(idle, ch)
	}
	if len(idle) <= limit {
		return
	}
	slices.SortFunc(idle, func(x, y *chatSession) int {
		return cmp.Or(cmp.Compare(x.used, y.used), cmp.Compare(x.id, y.id))
	})
	cli := a.client
	for _, ch := range idle[:len(idle)-limit] {
		id := ch.id
		if ch.inspector != nil {
			ch.inspector.cancelInFlight()
		}
		ch.mdImages.Clear()
		if a.subagentView != nil && a.subagentView.parent == ch {
			a.closeSubagentSubscription()
			a.subagentView.parent = nil
			a.subagentView.obs.Clear()
		}
		delete(a.chats, id)
		a.closeSession(cli, id)
	}
}

// startBlankSession 切换到空白新建会话主页（类似桌面端新建工作区），不落库直到发送首条消息。
func (a *App) startBlankSession(cwd, agentID string) {
	a.drawerOpen.Set(false)
	a.closeAllPickers()
	if a.current != nil && a.current.unsavedDraft() && a.current.id != "" {
		a.closeUnusedDraft(a.current)
	}
	ch := a.newChatSession("", protocol.SessionInfo{
		Cwd:     cwd,
		AgentID: agentID,
	})
	a.current = ch
	a.touchChat(ch)
	a.restored.SessionID = ""
	a.currentSig.Set(ch)
	a.evictIdleChats()
	if cwd != "" && a.client != nil {
		a.startDraftSession(ch)
		a.probeSessionRepos(ch)
	}
}

func (a *App) closeUnusedDraft(ch *chatSession) {
	id := ch.id
	if id == "" || ch.saved || len(ch.stream.Items) > 0 {
		return
	}
	cancelSide := ch.side.Run.Running || ch.side.Sending
	delete(a.chats, id)
	ch.id = ""
	if cli := a.client; cli != nil {
		waitOp, finishOp := a.queueSessionOp(id)
		go func() {
			defer finishOp()
			waitOp()
			ctx, cancel := withTimeout()
			if cancelSide {
				_ = cli.CancelSideTurn(ctx, protocol.CancelSideTurnRequest{SessionID: id})
			}
			_ = cli.CloseSession(ctx, protocol.CloseSessionRequest{SessionID: id})
			cancel()
		}()
	}
}

// fillBlankWorkspace 在拉取到桌面工作目录后自动补全空白主页目录并预建内置草稿会话以加载模型选项。
func (a *App) fillBlankWorkspace() {
	ch := a.current
	if ch == nil || !ch.fresh() || ch.cwd != "" {
		return
	}
	def := a.preferredWorkspace()
	if def == "" {
		return
	}
	ch.cwd = def
	bump(ch.rev)
	if a.client != nil {
		a.startDraftSession(ch)
		a.probeSessionRepos(ch)
	}
}

// restartDraftSession 清理失效的未落库草稿标识，并按当前目录与 Agent 重建草稿会话。
func (a *App) restartDraftSession(ch *chatSession) {
	if ch.id != "" {
		delete(a.chats, ch.id)
		ch.id = ""
	}
	if ch.cwd != "" {
		a.startDraftSession(ch)
	}
}

// startDraftSession 为空白主页调用 NewSession（不写 SQLite）以获取实时模型与配置项。
func (a *App) startDraftSession(ch *chatSession) {
	cli := a.client
	if cli == nil || ch.cwd == "" {
		return
	}
	ch.starts++
	gen, cgen, cwd, agentID := ch.starts, a.connGen, ch.cwd, ch.agentID
	ch.starting = true
	ch.ready = false
	ch.err = ""
	bump(ch.rev)

	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.NewSession(ctx, protocol.NewSessionRequest{
			Cwd:     cwd,
			AgentID: agentID,
		})
		cancel()
		a.post(func() {
			stale := a.connGen != cgen || ch.starts != gen ||
				a.current != ch || ch.id != "" || ch.sending
			if stale {
				if err == nil && resp.SessionID != "" {
					go func() {
						cctx, cc := withTimeout()
						req := protocol.CloseSessionRequest{SessionID: resp.SessionID}
						_ = cli.CloseSession(cctx, req)
						cc()
					}()
				}
				return
			}
			ch.starting = false
			if err != nil {
				ch.err = "准备会话失败：" + err.Error()
				bump(ch.rev)
				return
			}
			ch.id = resp.SessionID
			a.chats[ch.id] = ch
			ch.attach(resp.ConfigOptions, resp.State)
			if ag, ok := a.agentInfo(ch.agentID); ok && ag.Stderr != "" {
				ch.agentStderr = ag.Stderr
			}
			ch.ready = true
			bump(ch.rev)
		})
	}()
}

// selectWorkspace 在空白主页切换工作目录，重置草稿会话以按新目录加载配置。
func (a *App) selectWorkspace(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	a.workspaceOpen.Set(false)
	if a.current == nil || !a.current.fresh() {
		a.startBlankSession(cwd, "")
		return
	}
	ch := a.current
	if ch.cwd == cwd && ch.id != "" {
		return
	}
	a.closeUnusedDraft(ch)
	ch.cwd = cwd
	ch.hasRepos = false
	ch.repoProbed = false
	ch.repoProbeGen++
	if ch.inspector != nil {
		ch.inspector.resetForCwd(cwd)
	}
	ch.options = nil
	ch.choosing = false
	ch.starting = false
	ch.ready = false
	ch.err = ""
	ch.side.Reset()
	a.closeSideChat()
	bump(ch.rev)
	if a.client != nil {
		a.startDraftSession(ch)
		a.probeSessionRepos(ch)
	}
}

// selectAgent 在空白主页切换内置 Atlas 或外部 Agent。
func (a *App) selectAgent(agentID string) {
	a.agentPickerOpen.Set(false)
	ch := a.current
	if ch == nil || !ch.fresh() {
		a.startBlankSession(a.preferredWorkspace(), agentID)
		return
	}
	if ch.agentID == agentID {
		return
	}
	a.closeUnusedDraft(ch)
	ch.agentID = agentID
	ch.agentName = a.agentDisplayName(agentID, "")
	ch.stream.External = agentID != ""
	ch.options = nil
	ch.choosing = false
	ch.starting = false
	ch.ready = false
	ch.err = ""
	ch.side.Reset()
	a.closeSideChat()
	bump(ch.rev)
	if ch.cwd != "" && a.client != nil {
		a.startDraftSession(ch)
		a.probeSessionRepos(ch)
	}
}

func (a *App) openSessionInfo(info protocol.SessionInfo) {
	a.drawerOpen.Set(false)
	a.closeAllPickers()
	if a.current != nil && a.current.unsavedDraft() && a.current.id != "" &&
		a.current.id != info.SessionID {
		a.closeUnusedDraft(a.current)
	}
	ch := a.ensureChat(info.SessionID, info)
	alreadyOpen := a.current == ch && ch.ready && !ch.loading && !ch.invalidated
	a.current = ch
	a.reconcileInspectorTab(ch)
	a.touchChat(ch)
	a.restored.SessionID = ch.id
	a.currentSig.Set(ch)
	a.evictIdleChats()
	if !alreadyOpen {
		a.openSavedChat(ch)
	} else {
		a.confirmCurrentRead()
	}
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

// openSavedChat 订阅远端会话并拉取最近一页历史，用于初次打开及断连重连后的状态追平。
func (a *App) openSavedChat(ch *chatSession) {
	cli := a.client
	if cli == nil || ch.id == "" {
		return
	}
	ch.starts++
	gen, cgen, id := ch.starts, a.connGen, ch.id
	ch.loading = true
	ch.paging = false
	ch.pagingErr = ""
	ch.ready = false
	ch.invalidated = false
	ch.pending = nil
	ch.err = ""
	bump(ch.rev)

	waitOp, finishOp := a.queueSessionOp(id)
	go func() {
		defer finishOp()
		waitOp()
		ctx, cancel := withTimeout()
		defer cancel()
		openResp, openErr := cli.OpenSession(ctx, protocol.OpenSessionRequest{SessionID: id})
		finishOp()
		histReq := protocol.ListHistoryRequest{SessionID: id, Limit: historyPage}
		if openErr == nil && openResp.LastSeq > 0 {
			histReq.Before = openResp.LastSeq + 1
		}
		histResp, histErr := cli.ListHistory(ctx, histReq)

		a.post(func() {
			if a.connGen != cgen || ch.starts != gen || a.chats[id] != ch {
				if openErr == nil && a.connGen == cgen && a.chats[id] == nil {
					a.closeSession(cli, id)
				}
				return
			}
			ch.loading = false
			if openErr != nil {
				if errors.Is(openErr, protocol.ErrNotFound) && !ch.saved {
					// 未落库的内存会话（如仅发过旁白的空白会话）在断连卸载后恢复为可发送空白态，避免锁死工作区。
					delete(a.chats, id)
					ch.id = ""
					ch.err = ""
					ch.ready = false
					ch.side.SettleInvalidated()
					ch.pending = nil
					bump(ch.rev)
					if !ch.side.HasContent() && a.current == ch && ch.cwd != "" {
						a.startDraftSession(ch)
					}
					return
				}
				ch.err = "打开会话失败：" + openErr.Error()
			} else {
				ch.attach(openResp.ConfigOptions, openResp.State)
				a.probeSessionRepos(ch)
				running := openResp.State.Run.Running || ch.hasRunningSubagent()
				a.setSessionInfoRunning(ch.id, running)
				if ag, ok := a.agentInfo(ch.agentID); ok && ag.Stderr != "" {
					ch.agentStderr = ag.Stderr
				}
				ch.historyEnd = openResp.LastSeq
				ch.invalidated = openResp.State.Run.Invalidated
				ch.ready = !ch.invalidated
			}
			if histErr == nil {
				ch.stream.External = ch.agentID != ""
				ch.stream.Load(histResp.Updates, histResp.Oldest)
			} else if ch.err == "" {
				ch.err = "读取历史失败：" + histErr.Error()
			}
			pending := ch.pending
			ch.pending = nil
			for _, n := range pending {
				a.handleNotification(n)
			}
			if histErr == nil && a.current == ch {
				a.confirmCurrentRead()
			}
			bump(ch.rev)
		})
	}()
}

// maybeLoadOlder 在消息列表滚近顶部时自动拉取上一页更早记录；出错后暂停自动重试，改由首行提示手动重试。
func (a *App) maybeLoadOlder(ch *chatSession) {
	if ch == nil || ch.listEl == nil {
		return
	}
	first, last := ch.listEl.Visible()
	if last < first || first >= olderNear {
		return
	}
	if ch.loading || ch.paging || ch.pagingErr != "" || ch.stream.Oldest <= 1 {
		return
	}
	a.loadOlderHistory(ch)
}

func (a *App) loadOlderHistory(ch *chatSession) {
	cli := a.client
	if cli == nil || ch.paging || ch.stream.Oldest <= 1 || ch.id == "" {
		return
	}
	cgen, gen, id, before := a.connGen, ch.starts, ch.id, ch.stream.Oldest
	ch.paging = true
	ch.pagingErr = ""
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
			if a.connGen != cgen || ch.starts != gen || a.chats[id] != ch {
				return
			}
			ch.paging = false
			if err != nil {
				ch.pagingErr = err.Error()
				bump(ch.rev)
				return
			}
			ch.pagingErr = ""
			if len(resp.Updates) > 0 {
				ch.stream.Prepend(resp.Updates, resp.Oldest)
			} else {
				ch.stream.Oldest = resp.Oldest
			}
			bump(ch.rev)
		})
	}()
}

func (ch *chatSession) attachMeta(options []protocol.ConfigOption, state protocol.SessionState) {
	newEpoch := state.Epoch != 0 && ch.epoch != 0 && state.Epoch != ch.epoch
	ch.options = slices.Clone(options)
	ch.syncOptionSignals()
	ch.epoch = state.Epoch
	ch.agentID = state.AgentID
	ch.stream.External = ch.agentID != ""
	if state.AgentName != "" {
		ch.agentName = state.AgentName
	}
	ch.agentStatus = state.AgentStatus
	ch.agentError = state.AgentError
	ch.auth = state.Auth
	ch.caps = state.Capabilities
	if state.Cwd != "" {
		ch.cwd = state.Cwd
	}
	if state.Title != "" {
		ch.title = state.Title
	}
	ch.usage = state.Usage
	ch.queue = state.Queue
	ch.plans = slices.Clone(state.Plans)
	if newEpoch {
		// 跨 Epoch 重载时先归零旧运行态与子代理状态，避免新轮次沿用旧 Epoch 的 taskRunSince。
		ch.setRun(protocol.RunStateUpdate{})
		ch.setSubagents(protocol.SubagentState{})
		ch.setRun(state.Run)
		ch.setSubagents(state.Subagents)
	} else {
		ch.setRun(state.Run)
		ch.applySubagentsSnapshot(state.Subagents)
	}
}

func (ch *chatSession) attach(options []protocol.ConfigOption, state protocol.SessionState) {
	ch.attachMeta(options, state)
	ch.side.Attach(state.SideChat)
}

func (ch *chatSession) syncOptionSignals() {
	if ch.thinkingIdx == nil {
		ch.thinkingIdx = ui.NewSignal(0)
	}
	if thinkOpt, ok := ch.option(protocol.ConfigThinking); ok && len(thinkOpt.Options) > 0 {
		idx := slices.IndexFunc(thinkOpt.Options, func(v protocol.ConfigValue) bool {
			return v.Value == thinkOpt.CurrentValue
		})
		if idx < 0 {
			idx = 0
		}
		if ch.thinkingIdx.Peek() != idx {
			ch.thinkingIdx.Set(idx)
		}
	}
}

func (a *App) handleNotification(n protocol.Notification) {
	if u, ok := n.Update.(protocol.AgentStateUpdate); ok {
		a.applyAgentStateUpdate(u)
		return
	}
	if u, ok := n.Update.(protocol.SessionListUpdate); ok {
		a.applySessionListUpdate(u)
		return
	}
	ch := a.chats[n.SessionID]
	if ch == nil {
		if a.subagentView != nil && a.subagentView.obs.SubscribedID == n.SessionID {
			a.applySubagentNotification(n)
			return
		}
		if u, ok := n.Update.(protocol.RunStateUpdate); ok {
			a.setSessionInfoRunning(n.SessionID, u.Running)
		}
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
	a.applyUpdate(ch, n.Update)
	switch u := n.Update.(type) {
	case protocol.SessionInfoUpdate:
		a.refreshSessions()
	case protocol.RunStateUpdate:
		if !u.Running {
			a.refreshSessions()
			a.evictIdleChats()
		}
	}
}

func (a *App) applyAgentStateUpdate(u protocol.AgentStateUpdate) {
	prevSub := ""
	for i := range a.agents {
		if a.agents[i].ID == u.AgentID {
			prevSub = a.agents[i].Subscription
			a.agents[i].Status = u.Status
			a.agents[i].Error = u.Error
			a.agents[i].Stderr = u.Stderr
			a.agents[i].Subscription = u.Subscription
			if u.Capabilities != nil {
				a.agents[i].Capabilities = *u.Capabilities
			}
			a.agents[i].Auth = u.Auth
		}
	}
	if u.Capabilities != nil {
		for i := range a.sessions {
			if a.sessions[i].AgentID == u.AgentID {
				a.sessions[i].Capabilities = *u.Capabilities
			}
		}
	}
	syncChat := func(ch *chatSession) {
		if ch != nil && ch.agentID == u.AgentID {
			ch.agentStatus = u.Status
			ch.agentError = u.Error
			ch.agentStderr = u.Stderr
			if u.Capabilities != nil {
				ch.caps = *u.Capabilities
			}
			ch.auth = u.Auth
			bump(ch.rev)
		}
	}
	for _, ch := range a.chats {
		syncChat(ch)
	}
	if a.current != nil && (a.current.id == "" || a.chats[a.current.id] != a.current) {
		syncChat(a.current)
	}
	bump(a.sessionsRev)
	switch u.Status {
	case protocol.AgentReady:
		if u.Subscription != prevSub {
			a.quotas.Invalidate(u.AgentID)
		}
		a.onAgentReadyForQuota(u.AgentID)
	case protocol.AgentAuthRequired, protocol.AgentDisconnected, protocol.AgentError:
		a.quotas.Invalidate(u.AgentID)
	}
}

func (a *App) applySessionListUpdate(u protocol.SessionListUpdate) {
	if u.Deleted && u.SessionID != "" {
		delete(a.chats, u.SessionID)
		if a.menuSessionID == u.SessionID {
			a.menuOpen.Set(false)
			a.menuSessionID = ""
		}
		if a.groupSessionID == u.SessionID {
			a.groupFormOpen.Set(false)
		}
		if a.renameID == u.SessionID {
			a.renameOpen.Set(false)
			a.renameID = ""
			a.renameGen++
		}
		if a.deleteConfirmID == u.SessionID {
			a.deleteConfirmOpen.Set(false)
			a.deleteConfirmID = ""
		}
		if a.subagentView != nil && a.subagentView.parent != nil &&
			a.subagentView.parent.id == u.SessionID {
			a.leaveSubagentView()
		}
		if a.current != nil && a.current.id == u.SessionID {
			a.closeAllPickers()
			a.startBlankSession(a.preferredWorkspace(), "")
		}
		a.refreshSessions()
		return
	}
	if u.Running != nil && u.SessionID != "" {
		found := a.setSessionInfoRunning(u.SessionID, *u.Running)
		if !found || !*u.Running || a.sessionsLoading {
			a.refreshSessions()
		}
		return
	}
	a.refreshSessions()
}

func (a *App) setSessionInfoRunning(id string, running bool) bool {
	i := slices.IndexFunc(a.sessions, func(s protocol.SessionInfo) bool {
		return s.SessionID == id
	})
	if i < 0 {
		return false
	}
	if a.sessions[i].Running != running {
		a.sessions[i].Running = running
		bump(a.sessionsRev)
	}
	return true
}

func (a *App) applyUpdate(ch *chatSession, u protocol.Update) {
	ch.stream.External = ch.agentID != ""
	if res := ch.stream.Apply(u); res.Handled {
		if res.RetryCleared {
			ch.retryNote = ""
		}
		if res.RetryMessage != "" {
			ch.retryNote = res.RetryMessage
		}
		if res.StructureChanged || res.RetryCleared || res.RetryMessage != "" {
			bump(ch.rev)
		}
		return
	}
	switch u := u.(type) {
	case protocol.SideChatUpdate:
		ch.side.Apply(u)
		return
	case protocol.SubagentUpdate:
		ch.applySubagentUpdate(u)
		a.setSessionInfoRunning(ch.id, ch.run.Running || ch.hasRunningSubagent())
		if !ch.run.Running && !ch.hasRunningSubagent() {
			a.evictIdleChats()
		}
		return
	case protocol.SessionInfoUpdate:
		ch.title = u.Title
		ch.saved = true
		if a.current == ch {
			a.restored.SessionID = ch.id
		}
	case protocol.ConfigOptionUpdate:
		ch.options = slices.Clone(u.ConfigOptions)
		ch.syncOptionSignals()
	case protocol.UsageUpdate:
		ch.usage = u.Usage
	case protocol.RunStateUpdate:
		a.applyRunStateUpdate(ch, u)
	case protocol.PromptQueueUpdate:
		if u.Version > ch.queue.Version || (u.Version == 0 && ch.queue.Version == 0) {
			ch.queue = u.PromptQueue
		}
	case protocol.PlanUpdate:
		ch.applyPlan(u)
	}
	bump(ch.rev)
}

func (a *App) applyRunStateUpdate(ch *chatSession, u protocol.RunStateUpdate) {
	if !kit.AcceptsRunState(ch.run, u) {
		return
	}
	wasRunning := ch.run.Running
	ch.setRun(u)
	if u.Invalidated {
		ch.setSubagents(kit.SettleInvalidatedSubagents(ch.subagents))
		ch.side.SettleInvalidated()
		ch.invalidated = true
		ch.ready = false
	}
	a.setSessionInfoRunning(ch.id, u.Running || ch.hasRunningSubagent())
	if !u.Running || u.PreviousRunID != 0 {
		ch.retryNote = ""
		ch.stream.Settle("已中断")
		if u.Error != "" {
			ch.err = u.Error
		}
		if wasRunning && !u.Running {
			if ch.agentID != "" {
				a.markAgentQuotaDirty(ch.agentID)
			}
			a.refreshInspectorOnTurnEnd(ch)
		}
	}
	if wasRunning != u.Running || u.Error != "" || u.Invalidated {
		bump(a.sessionsRev)
	}
}

func (ch *chatSession) applyPlan(u protocol.PlanUpdate) {
	ch.plans = kit.ApplyPlan(ch.plans, u)
	if len(ch.plans) == 0 {
		ch.planOpen.Set(false)
	}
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

func (a *App) canSendChat(ch *chatSession) bool {
	if ch == nil || a.client == nil || ch.sending || ch.loading {
		return false
	}
	if ch.id != "" {
		return ch.ready
	}
	return !ch.side.Sending && strings.TrimSpace(ch.cwd) != ""
}

func (a *App) sendPrompt(ch *chatSession) {
	cli := a.client
	if cli == nil {
		a.showToast("尚未连接到桌面端")
		return
	}
	if !a.canSendChat(ch) {
		return
	}
	text := strings.TrimSpace(ch.inputSig.Peek())
	atts := slices.Clone(ch.attachments)
	if text == "" && len(atts) == 0 {
		return
	}
	if q, ok := kit.ParseBTW(text); ok {
		if len(atts) > 0 {
			a.showToast("旁白暂不支持附件")
			return
		}
		if q == "" {
			if a.canOpenSideChat(ch) {
				ch.inputSig.Set("")
			}
			a.openSideChat(ch)
			return
		}
		if a.sendSidePrompt(ch, q) {
			ch.inputSig.Set("")
		}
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
	ch.lastPrompt = slices.Clone(req.Prompt)
	bump(ch.rev)

	cgen := a.connGen
	needCreate := ch.id == ""
	if needCreate {
		// 递增 starts 使任何在途的 startDraftSession 回调作废并关闭草稿，避免双重 NewSession 竞态。
		ch.starts++
		ch.starting = false
	}
	starts, cwd, agentID := ch.starts, ch.cwd, ch.agentID
	go a.dispatchSendPrompt(cli, cgen, ch, starts, req, needCreate, cwd, agentID, text, atts)
}

func (a *App) dispatchSendPrompt(
	cli protocol.Service, cgen int, ch *chatSession, starts int, req protocol.SendPromptRequest,
	needCreate bool, cwd, agentID, text string, atts []pendingAttachment,
) {
	ctx, cancel := withTimeout()
	defer cancel()
	var created *protocol.NewSessionResponse
	if needCreate {
		resp, err := cli.NewSession(ctx, protocol.NewSessionRequest{
			Cwd:     cwd,
			AgentID: agentID,
		})
		if err != nil {
			a.post(func() {
				a.finishSendError(cgen, ch, text, atts, "创建会话失败："+err.Error())
			})
			return
		}
		created = &resp
		req.SessionID = resp.SessionID
		adopted := make(chan bool, 1)
		closeCreated := func() {
			closeCtx, closeCancel := withTimeout()
			_ = cli.CloseSession(closeCtx, protocol.CloseSessionRequest{SessionID: resp.SessionID})
			closeCancel()
		}
		if !a.postOK(func() {
			if a.connGen != cgen || ch.starts != starts || ch.id != "" {
				adopted <- false
				return
			}
			ch.id = resp.SessionID
			a.chats[ch.id] = ch
			ch.attach(resp.ConfigOptions, resp.State)
			ch.ready = true
			bump(ch.rev)
			adopted <- true
		}) {
			closeCreated()
			return
		}
		select {
		case ok := <-adopted:
			if !ok {
				closeCreated()
				return
			}
		case <-ctx.Done():
			closeCreated()
			return
		}
	}
	_, err := cli.SendPrompt(ctx, req)
	a.post(func() {
		if a.connGen != cgen ||
			(created == nil && a.chats[req.SessionID] != ch && a.current != ch) {
			return
		}
		ch.sending = false
		if err != nil {
			a.restoreDraftOnError(ch, text, atts, "发送失败："+err.Error())
		} else {
			mygo.Haptics.Light()
		}
		bump(ch.rev)
	})
}

func (a *App) finishSendError(
	cgen int, ch *chatSession, text string, atts []pendingAttachment, msg string,
) {
	if a.connGen != cgen {
		return
	}
	ch.sending = false
	a.restoreDraftOnError(ch, text, atts, msg)
	bump(ch.rev)
}

func (a *App) restoreDraftOnError(
	ch *chatSession, text string, atts []pendingAttachment, msg string,
) {
	if strings.TrimSpace(ch.inputSig.Peek()) == "" && len(ch.attachments) == 0 {
		ch.inputSig.Set(text)
		ch.attachments = atts
		bump(ch.attachRev)
	} else if text != "" || len(atts) > 0 {
		ch.nextDraftID++
		ch.failedDrafts = append(ch.failedDrafts, failedDraft{
			id:          "fd-" + strconv.Itoa(ch.nextDraftID),
			text:        text,
			attachments: atts,
			reason:      msg,
		})
	}
	ch.err = msg
}

func (a *App) retryFailedRun(ch *chatSession) {
	cli := a.client
	if cli == nil || !ch.canRetryRun() || !a.canSendChat(ch) || ch.id == "" {
		return
	}
	blocks := slices.Clone(ch.lastPrompt)
	cgen, id := a.connGen, ch.id
	ch.sending = true
	ch.err = ""
	bump(ch.rev)
	go func() {
		ctx, cancel := withTimeout()
		_, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
			SessionID: id,
			Prompt:    blocks,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen || a.chats[id] != ch {
				return
			}
			ch.sending = false
			if err != nil {
				ch.err = "重试失败：" + err.Error()
			} else {
				mygo.Haptics.Light()
			}
			bump(ch.rev)
		})
	}()
}

func (a *App) restoreFailedDraft(ch *chatSession, f failedDraft, appendMode bool) {
	ch.failedDrafts = slices.DeleteFunc(ch.failedDrafts, func(d failedDraft) bool {
		return d.id == f.id
	})
	if appendMode {
		cur := ch.inputSig.Peek()
		if cur != "" && f.text != "" {
			ch.inputSig.Set(cur + "\n" + f.text)
		} else if f.text != "" {
			ch.inputSig.Set(f.text)
		}
		if len(f.attachments) > 0 {
			ch.attachments = append(ch.attachments, f.attachments...)
		}
	} else {
		ch.inputSig.Set(f.text)
		ch.attachments = slices.Clone(f.attachments)
	}
	bump(ch.attachRev)
	bump(ch.rev)
	if ch.composerEl.Valid() {
		ch.composerEl.Focus()
	}
}

func (a *App) removeFailedDraft(ch *chatSession, f failedDraft) {
	idx := slices.IndexFunc(ch.failedDrafts, func(d failedDraft) bool { return d.id == f.id })
	if idx < 0 {
		return
	}
	ch.failedDrafts = slices.Delete(ch.failedDrafts, idx, idx+1)
	bump(ch.rev)
	a.showToastAction("已移除未发送的草稿", "撤销", func() {
		if slices.ContainsFunc(ch.failedDrafts, func(d failedDraft) bool { return d.id == f.id }) {
			return
		}
		pos := min(idx, len(ch.failedDrafts))
		ch.failedDrafts = slices.Insert(ch.failedDrafts, pos, f)
		bump(ch.rev)
	})
}

func (a *App) reconnectAgent(ch *chatSession) {
	cli := a.client
	if cli == nil || ch == nil || ch.agentID == "" || ch.reconnecting {
		return
	}
	cgen, agentID := a.connGen, ch.agentID
	ch.reconnecting = true
	ch.authErr = ""
	bump(ch.rev)

	go func() {
		ctx, cancel := withTimeout()
		err := cli.ReconnectAgent(ctx, protocol.ReconnectAgentRequest{AgentID: agentID})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			ch.reconnecting = false
			if err != nil {
				ch.authErr = "重连外部 Agent 失败：" + err.Error()
				bump(ch.rev)
				return
			}
			a.markAgentQuotaDirty(agentID)
			a.reopenAgentChat(ch)
			bump(ch.rev)
		})
	}()
}

func (a *App) reopenAgentChat(ch *chatSession) {
	if ch.fresh() && len(ch.lastPrompt) == 0 {
		if a.current == ch {
			a.restartDraftSession(ch)
		}
		return
	}
	if ch.id != "" {
		if a.chats[ch.id] == ch {
			a.openSavedChat(ch)
		}
		return
	}
	if ch.cwd != "" && a.current == ch {
		a.startDraftSession(ch)
	}
}

func (a *App) authenticateAgent(ch *chatSession, methodID string) {
	cli := a.client
	if cli == nil || ch == nil || ch.agentID == "" || ch.authenticating {
		return
	}
	cgen, agentID := a.connGen, ch.agentID
	ch.authenticating = true
	ch.authErr = ""
	bump(ch.rev)

	go func() {
		ctx, cancel := withTimeout()
		err := cli.AuthenticateAgent(ctx, protocol.AuthenticateAgentRequest{
			AgentID:  agentID,
			MethodID: methodID,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			ch.authenticating = false
			if err != nil {
				ch.authErr = "鉴权失败：" + err.Error()
				bump(ch.rev)
				return
			}
			a.markAgentQuotaDirty(agentID)
			a.reopenAgentChat(ch)
			bump(ch.rev)
		})
	}()
}

func (a *App) cancelTurn(ch *chatSession) {
	cli := a.client
	if cli == nil || !ch.run.Running || ch.id == "" {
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
	a.sendConfigOption(ch, protocol.SetConfigOptionRequest{
		SessionID: ch.id,
		ConfigID:  configID,
		Value:     value,
		BoolValue: boolVal,
	})
}

func (a *App) setModelOption(ch *chatSession, model, thinking string) {
	a.sendConfigOption(ch, protocol.SetConfigOptionRequest{
		SessionID: ch.id,
		ConfigID:  protocol.ConfigModel,
		Value:     model,
		Thinking:  thinking,
	})
}

func (a *App) sendConfigOption(ch *chatSession, req protocol.SetConfigOptionRequest) {
	cli := a.client
	if cli == nil || ch.choosing || ch.id == "" {
		ch.syncOptionSignals()
		return
	}
	cgen, gen, id := a.connGen, ch.starts, ch.id
	ch.choosing = true
	bump(ch.rev)

	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.SetConfigOption(ctx, req)
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.starts != gen || a.chats[id] != ch {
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

// pickImages 调起系统相册选择图片并在本地压缩解码；整个流程不依赖远端连接，
// 不绑定 connGen，避免后台静默重连递增连接代次导致 pickingImgs 或 preparingImgs 永久卡死。
func (a *App) pickImages(ch *chatSession) {
	if ch.pickingImgs {
		return
	}
	ch.pickingImgs = true
	pick := a.pickChatImages
	if pick == nil {
		pick = func(ctx context.Context) ([]string, error) {
			return imagepicker.Pick(ctx, imagepicker.Options{
				Kind:  imagepicker.Images,
				Limit: 4,
			})
		}
	}
	go func() {
		paths, err := pick(context.Background())
		a.post(func() {
			ch.pickingImgs = false
			if err != nil {
				if a.current != ch {
					return
				}
				if errors.Is(err, errors.ErrUnsupported) {
					a.showToast("当前平台不支持系统相册选择")
					return
				}
				a.showToast("选择图片失败：" + err.Error())
				return
			}
			if len(paths) == 0 || a.current != ch || !ch.acceptsImages() {
				return
			}
			n := len(paths)
			ch.preparingImgs += n
			bump(ch.attachRev)
			go func() {
				added, firstErr := loadPendingAttachments(paths)
				a.post(func() {
					ch.preparingImgs = max(0, ch.preparingImgs-n)
					if a.current == ch && ch.acceptsImages() {
						if len(added) > 0 {
							ch.attachments = append(ch.attachments, added...)
						}
						if firstErr != nil {
							a.showToast("部分图片处理失败：" + firstErr.Error())
						}
					}
					bump(ch.attachRev)
				})
			}()
		})
	}()
}

func loadPendingAttachments(paths []string) ([]pendingAttachment, error) {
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
	return added, firstErr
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
	if a.writeClipboard != nil {
		a.writeClipboard(text)
	} else {
		mygo.Clipboard.WriteText(text)
	}
	mygo.Haptics.Light()
	a.showToast("已复制到剪贴板")
}
