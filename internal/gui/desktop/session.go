package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// 这个文件是界面对核心的会话操作：打开、加载历史、发送、换配置、关闭。
// 都在后台调用核心，结果经 Window.Update 回到主线程；后台 goroutine 启动前先取出所需的值。

// open 切换到已有会话，首次打开时加载最近一页历史并让核心打开它。历史直接读库，
// 所以会话打不开（比如工作目录没了）也能看。
func (a *App) open(id string) {
	info := protocol.SessionInfo{SessionID: id}
	if i := slices.IndexFunc(a.nav.infos, func(s protocol.SessionInfo) bool {
		return s.SessionID == id
	}); i >= 0 {
		info = a.nav.infos[i]
	}
	a.openSession(info)
}

// openRun 从定时任务视图打开一个任务会话；任务会话不在侧栏的列表里，info 来自视图的列表。
// 标题栏上有回到定时任务视图的返回。
func (a *App) openRun(info protocol.SessionInfo) {
	if a.openSession(info) {
		setSig(a.fromTasksSig, true)
	}
}

// leave 释放无历史的会话。已保存的会话仍可在后台继续运行。
func (a *App) leave() bool {
	ch := a.current
	if ch == nil {
		return true
	}
	setSig(ch.usageOpen, false)
	if !ch.unsavedDraft() {
		return true
	}
	if ch.choosing {
		a.showToast("请等待模型配置完成")
		return false
	}
	if ch.side.Run.Running || ch.side.Sending || ch.side.Clearing {
		a.showToast("旁白正在回复中，请稍候")
		return false
	}
	if n := ch.dirtyTabs(); n > 0 {
		a.showToast(fmt.Sprintf("文件面板里有 %d 个未保存的修改，先保存或关闭它们", n))
		return false
	}
	ch.closePanels()
	a.discard(ch)
	return true
}

// openSession 切换到 info 描述的已有会话，返回是否切换了：有未保存的修改而用户取消时没有。
func (a *App) openSession(info protocol.SessionInfo) bool {
	if !a.leave() {
		return false
	}
	a.wt.picker = nil
	a.bumpWorktree()
	a.setShowTasks(false)
	setSig(a.fromTasksSig, false)
	a.dialog.clearTransient()
	id := info.SessionID
	badge := a.takeBadge(id)
	if ch := a.chats[id]; ch != nil {
		ch.unread = false
		a.setCurrent(ch)
		a.readCurrentActivity()
		a.bumpNav()
		a.evictIdleChats()
		if ch.cwdGone && !ch.loading { // 目录可能已经恢复，重新打开一次
			a.openSaved(ch)
		} else if ch.needsReopen {
			a.askReopen(ch)
		}
		return true
	}
	a.keys++
	ch := newChat("chat-"+strconv.Itoa(a.keys), id, info.Cwd, info.AgentID,
		cmp.Or(info.AgentName, a.agentDisplayName(info.AgentID)))
	ch.caps, ch.saved, ch.err = info.Capabilities, true, badge.err
	ch.setTitle(info.Title)
	a.chats[id] = ch
	a.setCurrent(ch)
	a.bumpNav()
	a.evictIdleChats()
	a.openSaved(ch)
	return true
}

// askReopen 保留失效状态；后台会话等用户切回后再提示，避免打断当前会话。
func (a *App) askReopen(ch *chat) {
	ch.ready, ch.needsReopen = false, true
	ch.bump()
	if a.current == ch && !a.showTasks {
		a.dialog.reopenChat = ch
		if a.dialog.reopenOpen != nil {
			a.dialog.reopenOpen.Set(true)
		}
	}
}

// reopen 从数据库恢复会话与最近一页历史，保留界面的草稿、附件和本地面板。
func (a *App) reopen(ch *chat) {
	if ch.id == "" || ch.run.Running || ch.loading || ch.paging || a.worktreeBlocked(ch.cwd) {
		return
	}
	a.openSaved(ch)
}

// openSaved 先订阅再按订阅边界读历史。即使会话打不开，历史也可以单独读取。
func (a *App) openSaved(ch *chat) {
	if ch.loading || ch.paging {
		return
	}
	ch.ready, ch.loading, ch.choosing = false, true, false
	ch.refreshingOptions = 0
	// 递增 starts 会使在途分支读取结果作废，须同步复位 loading 避免后续 refreshBranch 永久阻塞。
	ch.branch.loading, ch.branch.again = false, false
	ch.starts++
	ch.bump()
	id, gen, cwd := ch.id, ch.starts, ch.cwd
	record, blocked := a.wt.recoveries[id], a.worktreeBlocked(cwd)
	endOpen := a.trackSessionOpen(cwd)
	waitOp, finishOp := a.queueSessionOp(id)
	go func() {
		defer finishOp()
		ctx := context.Background()
		openErr := requireWorktreeRecovery(record, cwd)
		if blocked {
			openErr = errors.New("工作树正在维护，请稍后再试")
		}
		var resp protocol.OpenSessionResponse
		if openErr == nil {
			waitOp()
			resp, openErr = a.service.OpenSession(ctx, protocol.OpenSessionRequest{SessionID: id})
		}
		finishOp()
		req := protocol.ListHistoryRequest{SessionID: id, Limit: historyPage}
		if openErr == nil {
			req.Before = resp.LastSeq + 1
		}
		history, historyErr := a.service.ListHistory(ctx, req)
		a.post(func() {
			endOpen()
			if ch.starts != gen || ch.id != id || a.chats[id] != ch {
				if openErr == nil && a.chats[id] == nil {
					a.closeSession(id)
				}
				return
			}
			a.finishOpen(ch, resp, history, openErr, historyErr)
		})
	}()
}

func (a *App) finishOpen(
	ch *chat, resp protocol.OpenSessionResponse, history protocol.ListHistoryResponse,
	openErr, historyErr error,
) {
	pending := ch.pendingUpdates
	ch.loading, ch.pendingUpdates = false, nil
	// 首次打开被回收的出错会话时，保留从状态点恢复的运行错误；重开恢复成功时清空旧错。
	if openErr != nil || historyErr != nil || ch.starts != 1 {
		ch.err = ""
	}
	if historyErr == nil {
		ch.seekSeq = 0
		ch.load(history.Updates, history.Oldest)
		ch.historyEnd = resp.LastSeq
	}
	if openErr == nil {
		if a.dialog.reopenChat == ch && a.dialog.reopenOpen != nil {
			a.dialog.reopenOpen.Set(false)
		}
		ch.attach(resp.ConfigOptions, resp.State)
		a.setSessionInfoRunning(ch.id, resp.State.Run.Running || ch.hasRunningSubagent())
		if ch.agentID != "" && ch.agentStatus == protocol.AgentReady {
			a.onAgentReadyForQuota(ch.agentID)
		}
		ch.stopWatch()
		a.restoreViewMemo(ch)
		if ch.panelOpen(subagentPanel) {
			if !ch.hasSubagents() {
				a.closeSubagentSubscription(ch)
				ch.closePanel(subagentPanel)
			} else if ch == a.current && !a.windowHidden && !a.showTasks {
				target := ""
				if ch.subagentView != nil {
					if _, ok := kit.FindSubagent(ch.subagents, ch.subagentView.ActiveID); ok {
						target = ch.subagentView.ActiveID
					}
				}
				a.selectSubagent(ch, target)
			}
		}
		a.syncWatch(ch)
		if a.current == ch {
			a.cwd = ch.cwd
		}
		a.refreshBranch(ch, true)
	} else if errors.Is(openErr, fs.ErrNotExist) {
		if a.askCwdGone(ch) && a.dialog.reopenChat == ch && a.dialog.reopenOpen != nil {
			a.dialog.reopenOpen.Set(false)
		}
	} else if ch.needsReopen {
		a.askReopen(ch)
	}
	if err := cmp.Or(openErr, historyErr); err != nil {
		ch.err = err.Error()
	}
	ch.bump()
	for _, n := range pending {
		a.applyNotification(ch, n)
	}
	if a.current != ch {
		a.markChatIdle(ch)
		a.evictIdleChats()
	} else if historyErr == nil {
		a.readCurrentActivity()
	}
}

// start 为新会话请求核心；外部 Agent 未连接时保持懒启动，用户主动选择、点连接或发首条消息时再连接。
func (a *App) start(ch *chat) { a.startSession(ch, true) }

func (a *App) startSession(ch *chat, lazy bool) {
	if !a.canPost() || a.worktreeBlocked(ch.cwd) {
		return
	}
	ch.starts++
	ch.choosing, ch.refreshingOptions = false, 0
	if err := requireWorktreeRecovery(a.wt.recoveries[ch.id], ch.cwd); err != nil {
		ch.err = err.Error()
		ch.bump()
		a.askCwdGone(ch)
		return
	}
	// 工作目录可能已变更，旧分支状态与 Git 目录监视需要重新建立。
	ch.branch = branchState{}
	ch.stopWatchHead()
	a.refreshBranch(ch, true)
	if lazy && ch.agentID != "" && ch.job == nil {
		ag, ok := a.agentInfo(ch.agentID)
		if !ok || ag.Status != protocol.AgentReady {
			ch.starting = false
			if ok {
				ch.agentStatus, ch.agentError, ch.agentStderr = ag.Status, ag.Error, ag.Stderr
				ch.auth, ch.caps = ag.Auth, ag.Capabilities
			}
			ch.bump()
			return
		}
	}
	gen, optionsGen := ch.starts, a.optionsRefresh
	req := a.newSessionRequest(ch)
	ch.starting = true
	ch.bump()
	launchTask := ch.job != nil
	endOpen := a.trackSessionOpen(req.Cwd)
	go func() {
		resp, err := a.service.NewSession(context.Background(), req)
		id := resp.SessionID
		a.post(func() {
			endOpen()
			switch {
			case gen != ch.starts:
				if err == nil && id != ch.id {
					a.releaseUnusedSession(id, req.AgentID,
						resp.State.AgentStatus, resp.State.Capabilities.Delete)
				}
				return
			case err != nil:
				ch.starting = false
				ch.err = err.Error()
				ch.bump()
				if launchTask {
					a.failTask(ch, err)
				} else if errors.Is(err, fs.ErrNotExist) {
					a.askCwdGone(ch)
				} else if ch.agentID != "" {
					a.refreshAgents()
				}
				return
			}
			ch.starting = false
			ch.id, ch.err = id, ""
			a.chats[id] = ch
			ch.attach(resp.ConfigOptions, resp.State)
			if a.current == ch {
				a.syncSelectedSession()
			}
			if ch.agentID != "" {
				if ch.agentStatus == protocol.AgentReady {
					a.onAgentReadyForQuota(ch.agentID)
				}
				a.refreshAgents()
			}
			if launchTask {
				a.sendTask(ch) // 后台触发的会话不改默认的工作目录
				return
			}
			if a.current == ch {
				a.cwd = resp.State.Cwd
			}
			if optionsGen != a.optionsRefresh && ch.agentID == "" {
				a.refreshDraftOptions(ch)
			}
		})
	}()
}

func (a *App) newSessionRequest(ch *chat) protocol.NewSessionRequest {
	req := protocol.NewSessionRequest{Cwd: ch.cwd, AgentID: ch.agentID}
	switch {
	case ch.job != nil:
		req.AgentID = ""
		req.Type, req.OwnerID = protocol.SessionScheduled, ch.job.task.ID
	case ch.agentID == "":
		req.Model, req.Thinking = a.newModel, a.newThinking
	}
	return req
}

// trackSessionOpen 按请求发起时的目录跟踪打开操作，切换目录或丢弃会话后也要等请求结束。
func (a *App) trackSessionOpen(cwd string) func() {
	if a.openingSessions == nil {
		a.openingSessions = make(map[string]int)
	}
	a.openingSessions[cwd]++
	return func() {
		a.openingSessions[cwd]--
		if a.openingSessions[cwd] == 0 {
			delete(a.openingSessions, cwd)
		}
	}
}

// askCwdGone 确认工作目录是否仍需恢复。只在用户正在查看该会话时显示恢复对话框。
func (a *App) askCwdGone(ch *chat) bool {
	ch.cwdGone = a.wt.recoveries[ch.id].Root != "" || cwdMissing(ch.cwd)
	ch.bump()
	if ch.cwdGone && a.current == ch && !a.showTasks {
		a.dialog.cwdGoneChat = ch
		if a.dialog.cwdGoneErr != nil {
			a.dialog.cwdGoneErr.Set("")
		}
		if a.dialog.cwdGoneOpen != nil {
			a.dialog.cwdGoneOpen.Set(true)
		}
	}
	return ch.cwdGone
}

// cwdMissing 报告会话的工作目录是否已经不可用。空路径不算：拿不到路径时无从新建。
func cwdMissing(cwd string) bool {
	if cwd == "" {
		return false
	}
	info, err := os.Stat(cwd)
	return err != nil || !info.IsDir()
}

// createCwd 在会话原来的路径上建目录，建好后重新打开。只建一级：父目录不在时多半是磁盘
// 没挂载，多建几级会造出一个空目录。失败时把原因留给对话框，用户改完可以再试。
func (a *App) createCwd(ch *chat) {
	if a.worktreeBlocked(ch.cwd) || a.wt.recoveries[ch.id].Root != "" {
		return
	}
	setErr := func(msg string) {
		if a.dialog.cwdGoneErr != nil {
			a.dialog.cwdGoneErr.Set(msg)
		}
	}
	done := func() {
		ch.cwdGone = false
		if a.dialog.cwdGoneOpen != nil {
			a.dialog.cwdGoneOpen.Set(false)
		}
		setErr("")
		ch.bump()
		if ch.id == "" {
			a.start(ch)
			return
		}
		a.openSaved(ch)
	}
	err := os.Mkdir(ch.cwd, 0o755)
	switch {
	case err == nil:
		done()
	case errors.Is(err, fs.ErrExist):
		if info, statErr := os.Stat(ch.cwd); statErr != nil || !info.IsDir() {
			setErr("同名文件已存在，请先处理它")
			return
		}
		done()
	case errors.Is(err, fs.ErrNotExist):
		setErr("父目录不存在，请检查磁盘是否已挂载")
	default:
		setErr("新建目录失败：" + err.Error())
	}
}

// loadOlder 在列表滚近顶部时再取前面一页记录；没有更早的记录或正在取时什么也不做。
// 大纲要跳到的提问还没加载时（ch.seekSeq），不论滚到哪里都取，最后一页恰好取到它为止。
// 列表的行有 Key，往前加入时当前看的位置不动。
func (a *App) loadOlder(ch *chat) {
	if ch.listEl == nil {
		return
	}
	first, last := ch.listEl.Visible()
	if (last < first || first >= olderNear) && ch.seekSeq == 0 {
		return
	}
	if ch.loading || ch.paging || ch.stream.Oldest <= 1 {
		return
	}
	limit := historyPage
	if ch.seekSeq > 0 {
		limit = min(limit, int(ch.stream.Oldest-ch.seekSeq))
	}
	ch.paging = true
	ch.bump()
	id, before, gen := ch.id, ch.stream.Oldest, ch.starts
	go func() {
		history, err := a.service.ListHistory(context.Background(),
			protocol.ListHistoryRequest{SessionID: id, Before: before, Limit: limit})
		a.post(func() {
			ch.paging = false
			if ch.starts != gen || a.chats[id] != ch {
				return
			}
			if err != nil {
				ch.err, ch.stream.Oldest, ch.seekSeq = err.Error(), 0, 0 // 不再重试
				ch.bump()
				return
			}
			ch.prepend(history.Updates, history.Oldest)
		})
	}()
}

// applySessionListUpdate 同步同进程内其他连接引发的列表变化；已知会话开始运行时仅原地更新
// 运行态避免冗余重查，结束、新建、重命名、删除或列表读取在途时再刷新完整列表。
func (a *App) applySessionListUpdate(u protocol.SessionListUpdate) {
	if u.Deleted && u.SessionID != "" {
		a.dropChat(u.SessionID)
		a.refresh()
		return
	}
	if u.Running != nil && u.SessionID != "" {
		found := a.setSessionInfoRunning(u.SessionID, *u.Running)
		if !found || !*u.Running || a.nav.reading || a.nav.duringDrag != nil {
			a.refresh()
		}
		return
	}
	a.refresh()
}

func (a *App) setSessionInfoRunning(id string, running bool) bool {
	i := slices.IndexFunc(a.nav.infos, func(s protocol.SessionInfo) bool {
		return s.SessionID == id
	})
	if i < 0 {
		return false
	}
	changed := a.nav.infos[i].Running != running
	a.nav.infos[i].Running = running
	if changed {
		a.bumpNav()
	}
	return true
}

// refresh 重新读取侧栏会话。同一次查询期间收到的请求只补读一次。
func (a *App) refresh() {
	if a.nav.reading {
		a.nav.readAgain = true
		return
	}
	a.nav.reading = true
	recoveries := maps.Clone(a.wt.recoveries)
	go func() {
		list, err := readSessionList(a.service, recoveries)
		a.post(func() {
			a.nav.reading = false
			if a.nav.readAgain {
				a.nav.readAgain = false
				a.refresh()
			}
			if err != nil {
				setSig(a.errSig, err.Error())
				a.bumpNav()
				return
			}
			if a.nav.drag.key != "" {
				a.deferSessionList(list)
				return
			}
			if a.applySessionList(list, nil) {
				a.saveSessionGroups()
			}
			if a.nav.foldSaveRetry {
				a.saveSessionGroupCollapsed()
			}
		})
	}()
}

// deferSessionList 保持拖动中的布局，同时记住后续列表可能覆盖的清空结果。
func (a *App) deferSessionList(list sessionList) {
	a.nav.duringDrag = new(list)
	present := make(map[string]bool, len(list.groups))
	for _, g := range list.groups {
		present[g.key] = true
	}
	for _, g := range a.nav.groups {
		if !present[g.key] && canClearGroupFold(list, g.key) {
			if a.nav.drag.emptied == nil {
				a.nav.drag.emptied = make(map[string]bool)
			}
			a.nav.drag.emptied[g.key] = true
		}
	}
}

// applySessionList 先将新组置顶，再按保存顺序发布侧栏的数据。
func (a *App) applySessionList(list sessionList, emptied map[string]bool) bool {
	order, collapsed := migrateSessionGroups(
		list, a.prefs.SessionGroupOrder, a.prefs.SessionGroupCollapsed,
	)
	known := make(map[string]bool, len(order))
	for _, key := range order {
		known[key] = true
	}
	byKey := make(map[string]group, len(list.groups))
	var added []string
	for _, g := range list.groups {
		byKey[g.key] = g
		if !known[g.key] {
			added = append(added, g.key)
		}
	}
	customGroups := make(map[string]bool)
	for _, name := range kit.CustomGroups(list.infos) {
		customGroups[name] = true
	}
	collapsed = slices.DeleteFunc(collapsed, func(key string) bool {
		if name, ok := strings.CutPrefix(key, viewFoldPrefix+"group:"); ok {
			return !customGroups[name]
		}
		if strings.HasPrefix(key, viewFoldPrefix) {
			return false
		}
		_, ok := byKey[key]
		return emptied[key] || !ok && canClearGroupFold(list, key)
	})
	order = append(added, order...)
	ordered := make([]group, 0, len(list.groups))
	for _, key := range order {
		if g, ok := byKey[key]; ok {
			ordered = append(ordered, g)
			delete(byKey, key)
		}
	}
	changed := !slices.Equal(order, a.prefs.SessionGroupOrder) ||
		!slices.Equal(collapsed, a.prefs.SessionGroupCollapsed)
	a.prefs.SessionGroupOrder, a.prefs.SessionGroupCollapsed = order, collapsed
	a.syncCollapsedSet()
	setSig(a.errSig, "")
	a.nav.infos, a.nav.groups, a.nav.listed = list.infos, ordered, true
	a.bumpNav()
	a.readCurrentActivity()
	return changed || a.nav.groupSaveRetry
}

// loadAllSessions 为启动器读取全部会话。请求失败时沿用侧栏列表，重开启动器后忽略旧结果。
func (a *App) loadAllSessions(gen int) {
	go func() {
		req := protocol.ListSessionsRequest{All: true}
		list, err := a.service.ListSessions(context.Background(), req)
		a.post(func() {
			if !a.launch.isOpen() || a.launch.gen != gen {
				return
			}
			if err != nil {
				a.launch.sessionErr = "未能读取全部会话，搜索结果可能不全"
				a.launch.bump()
				return
			}
			a.launch.infos = list.Sessions
			a.launch.bump()
		})
	}()
}

func (a *App) renameSession(id, title string) {
	service := a.service
	req := protocol.RenameSessionRequest{SessionID: id, Title: strings.TrimSpace(title)}
	go func() {
		err := service.RenameSession(context.Background(), req)
		a.post(func() {
			if err != nil {
				a.showToast("重命名失败：" + err.Error())
				return
			}
			a.refresh()
		})
	}()
}

func (a *App) deleteSession(id string, localOnly bool) {
	service := a.service
	req := protocol.DeleteSessionRequest{SessionID: id, LocalOnly: localOnly}
	go func() {
		err := service.DeleteSession(context.Background(), req)
		a.post(func() {
			if err != nil {
				a.showToast("删除会话失败：" + err.Error())
				return
			}
			a.dropChat(id)
			a.refresh()
			a.refreshHistory() // 侧栏以外的任务会话也沿用此入口。
		})
	}()
}

// dropChat 在会话被删除后关闭本地面板。若删的是当前会话，清空它再新建，避免已确认
// 丢弃的未保存修改再次拦截切换。定时任务视图仍保持打开。
func (a *App) dropChat(id string) {
	delete(a.viewCache, id)
	a.clearBadge(id)
	ch := a.chats[id]
	if ch == nil {
		return
	}
	a.closeSubagentSubscription(ch)
	ch.closePanels()
	delete(a.chats, id)
	if a.current == ch {
		showTasks, cwd := a.showTasks, a.newCwd
		if a.worktreeBlocked(cwd) {
			cwd = ch.cwd
			if cwdMissing(cwd) || cwd == "" || a.worktreeBlocked(cwd) {
				cwd = filepath.Dir(a.wt.mutating)
			}
		}
		a.current = nil
		a.newChatAtLazy(cwd)
		a.setShowTasks(showTasks)
		return
	}
	a.syncMountedChats()
}

// groupDeletion 固定待确认的会话与每条的本地移除语义，侧栏刷新不会改变删除范围。
type groupDeletion struct {
	title           string
	ids             []string
	localOnly       map[string]bool
	cwdCount        int
	removeOnlyCount int
}

func (a *App) askDeleteGroup(g kit.SidebarGroup) {
	if !g.Project || a.prefs.Sidebar.Filter != "" || len(g.Infos) == 0 ||
		len(a.dialog.groupDelete.ids) > 0 {
		return
	}
	ids := make([]string, 0, len(g.Infos))
	localOnly := make(map[string]bool)
	cwds := make(map[string]struct{})
	removeOnly := 0
	for _, info := range g.Infos {
		ids = append(ids, info.SessionID)
		cwds[info.Cwd] = struct{}{}
		if info.AgentID != "" && !info.Capabilities.Delete {
			localOnly[info.SessionID] = true
			removeOnly++
		}
	}
	a.dialog.groupDelete = groupDeletion{
		title: g.Title, ids: ids, localOnly: localOnly,
		cwdCount: len(cwds), removeOnlyCount: removeOnly,
	}
	bump(a.dialog.groupDeleteRev)
	if a.dialog.groupDeleteOpen != nil {
		a.dialog.groupDeleteOpen.Set(true)
	}
}

// deleteGroupSessions 逐个删除已经确认的会话，让忙碌会话或单条失败不影响其余会话。
func (a *App) deleteGroupSessions() {
	if a.dialog.groupDeletingOpen != nil {
		a.dialog.groupDeletingOpen.Set(true)
	}
	ids := a.dialog.groupDelete.ids
	localOnly := maps.Clone(a.dialog.groupDelete.localOnly)
	go func() {
		ctx := context.Background()
		var deleted, reasons []string
		for _, id := range ids {
			err := a.service.DeleteSession(ctx, protocol.DeleteSessionRequest{
				SessionID: id, LocalOnly: localOnly[id],
			})
			if err == nil {
				deleted = append(deleted, id)
			} else if reason := err.Error(); !slices.Contains(reasons, reason) {
				reasons = append(reasons, reason)
			}
		}
		a.post(func() {
			for _, id := range deleted {
				a.dropChat(id)
			}
			a.dialog.groupDelete = groupDeletion{}
			if a.dialog.groupDeletingOpen != nil {
				a.dialog.groupDeletingOpen.Set(false)
			}
			bump(a.dialog.groupDeleteRev)
			a.refresh()
			if len(reasons) > 0 {
				a.showToast(fmt.Sprintf("已删除 %d 个会话，保留 %d 个：%s",
					len(deleted), len(ids)-len(deleted), strings.Join(reasons, "、")))
			}
		})
	}()
}

// choose 让后端保存配置选择，由配置项更新重绘选择器。等待响应期间串行处理切换请求。
func (a *App) choose(ch *chat, id, value, thinking string) {
	a.chooseOption(ch, protocol.SetConfigOptionRequest{
		SessionID: ch.id, ConfigID: id, Value: value, Thinking: thinking,
	})
}

func (a *App) chooseBool(ch *chat, id string, value bool) {
	a.chooseOption(ch, protocol.SetConfigOptionRequest{
		SessionID: ch.id, ConfigID: id, BoolValue: new(value),
	})
}

func (a *App) chooseOption(ch *chat, req protocol.SetConfigOptionRequest) {
	if !ch.ready || ch.choosing || ch.refreshingOptions != 0 {
		return
	}
	ch.choosing = true
	ch.bump()
	starts, optionsGen := ch.starts, a.optionsRefresh
	newChat := ch.job == nil && ch.fresh() && ch.agentID == ""
	go func() {
		resp, err := a.service.SetConfigOption(context.Background(), req)
		a.post(func() {
			if ch.starts != starts {
				return
			}
			ch.choosing = false
			if err == nil && newChat {
				a.rememberNewOptions(resp.ConfigOptions)
			} else if err != nil && ch.ready {
				ch.err = err.Error()
			}
			ch.bump()
			if newChat && optionsGen != a.optionsRefresh {
				a.refreshDraftOptions(ch)
			}
		})
	}()
}

func (a *App) rememberNewOptions(options []protocol.ConfigOption) {
	a.newThinking = ""
	for _, opt := range options {
		switch opt.ID {
		case protocol.ConfigModel:
			a.newModel = opt.CurrentValue
		case protocol.ConfigThinking:
			a.newThinking = opt.CurrentValue
		}
	}
}

// setCwd 给还没发过消息的新会话换工作目录：工作目录在建会话时就定了，所以丢掉原来的，
// 按新目录再建一个。
func (a *App) setCwd(ch *chat, cwd string) {
	if !ch.fresh() || a.worktreeBlocked(cwd) || !a.canChangeDirectory(ch) || ch.cwd == cwd {
		return
	}
	ch.closePanels()
	if ch.changes != nil {
		ch.changes.stopDebounce()
	}
	ch.files, ch.changes = nil, nil
	ch.setInspectorOpen(false)
	setSig(ch.inspectorExpandedSig, false)
	if a.fileCreate != nil && a.fileCreate.ch == ch {
		a.fileCreate = nil
		a.bumpFileDlg()
	}
	ch.cwd, a.newCwd, a.cwd = cwd, cwd, cwd
	ch.bump()
	a.restartWith(ch, ch.id == "" && !ch.starting)
}

func (a *App) restartNow(ch *chat) { a.restartWith(ch, false) }

// restartWith 丢掉还没发过消息的新会话在核心里的那一个，按它现在的工作目录与 Agent 再建一个。
func (a *App) restartWith(ch *chat, lazy bool) {
	a.discard(ch)
	ch.id, ch.ready, ch.err, ch.options, ch.commands = "", false, "", nil, nil
	ch.starting, ch.plans = false, nil
	setSig(ch.planOpen, false)
	ch.side.Reset()
	setSig(ch.side.OpenSig, false)
	ch.cwdGone = false
	ch.usage = protocol.Usage{}
	setSig(ch.usageOpen, false)
	ch.bump()
	a.startSession(ch, lazy)
}

// refreshOptions 在设置变更后让已打开的会话重新读取模型清单。
func (a *App) refreshOptions() {
	a.optionsRefresh++
	gen := a.optionsRefresh
	a.settings.models.refreshErr = ""
	a.bumpSettings()
	for _, ch := range slices.Collect(maps.Values(a.chats)) {
		if ch.job != nil || ch.agentID != "" || !ch.ready || a.worktreeBlocked(ch.cwd) {
			continue
		}
		if !ch.saved {
			a.refreshDraftOptions(ch)
			continue
		}
		id, epoch, starts := ch.id, ch.epoch, ch.starts
		ch.refreshingOptions = gen
		ch.bump()
		endOpen := a.trackSessionOpen(ch.cwd)
		waitOp, finishOp := a.queueSessionOp(id)
		go func() {
			defer finishOp()
			waitOp()
			resp, err := a.service.OpenSession(context.Background(),
				protocol.OpenSessionRequest{SessionID: id})
			finishOp()
			a.post(func() {
				endOpen()
				if ch.refreshingOptions == gen {
					ch.refreshingOptions = 0
				}
				if gen != a.optionsRefresh || a.chats[id] != ch || ch.starts != starts {
					if err == nil && a.chats[id] == nil {
						a.closeSession(id)
					}
					return
				}
				if err == nil && resp.State.Epoch != epoch {
					a.askReopen(ch)
					return
				}
				if err != nil {
					ch.bump()
					a.modelRefreshFailed(err)
					return
				}
				ch.options = resp.ConfigOptions
				ch.bump()
				if a.current != ch {
					a.evictIdleChats()
				}
			})
		}()
	}
}

// refreshDraftOptions 用最新设置重建还未发送的会话，建成之前保留原会话。
func (a *App) refreshDraftOptions(ch *chat) {
	if !ch.ready || !ch.fresh() || ch.choosing || a.worktreeBlocked(ch.cwd) {
		return
	}
	id, starts, gen := ch.id, ch.starts, a.optionsRefresh
	ch.refreshingOptions = gen
	ch.bump()
	req := a.newSessionRequest(ch)
	endOpen := a.trackSessionOpen(req.Cwd)
	go func() {
		resp, err := a.service.NewSession(context.Background(), req)
		a.post(func() {
			endOpen()
			if ch.refreshingOptions == gen {
				ch.refreshingOptions = 0
			}
			if gen != a.optionsRefresh || a.chats[id] != ch || ch.starts != starts ||
				!ch.ready || !ch.fresh() {
				if err == nil {
					a.closeSession(resp.SessionID)
				}
				return
			}
			if err != nil {
				ch.bump()
				a.modelRefreshFailed(err)
				return
			}
			delete(a.chats, id)
			a.closeSession(id)
			ch.id = resp.SessionID
			a.chats[ch.id] = ch
			ch.attach(resp.ConfigOptions, resp.State)
		})
	}()
}

func (a *App) modelRefreshFailed(err error) {
	if a.settings.models.refreshErr == "" {
		a.settings.models.refreshErr = "部分会话的模型列表未刷新：" + err.Error()
		a.bumpSettings()
	}
}

// discard 让核心不再保留这个会话，并从已打开的会话里去掉它。
func (a *App) discard(ch *chat) {
	ch.starts++ // 使尚未返回的会话与分支结果失效
	a.closeSubagentSubscription(ch)
	ch.stopWatchHead()
	ch.branch = branchState{}
	id := ch.id
	if id == "" {
		return
	}
	delete(a.chats, id)
	a.syncMountedChats()
	if ch.fresh() {
		a.releaseUnusedSession(id, ch.agentID, ch.agentStatus, ch.caps.Delete)
		return
	}
	a.closeSession(id)
}

// releaseUnusedSession 释放从未发送过消息的新会话：仅在外部 Agent 已就绪且支持远端删除时
// 删除空会话，避免断连时拉起子进程或向本地索引写入隐藏条目。
func (a *App) releaseUnusedSession(
	id, agentID string, status protocol.AgentStatus, canDelete bool,
) {
	if agentID != "" && status == protocol.AgentReady && canDelete {
		a.discardExternalSession(id)
		return
	}
	a.closeSession(id)
}

func (a *App) discardExternalSession(id string) {
	if a.service == nil || id == "" {
		return
	}
	waitOp, finishOp := a.queueSessionOp(id)
	go func() {
		defer finishOp()
		waitOp()
		ctx := context.Background()
		if err := a.service.DeleteSession(ctx, protocol.DeleteSessionRequest{
			SessionID: id,
		}); err != nil {
			_ = a.service.CloseSession(ctx, protocol.CloseSessionRequest{SessionID: id})
		}
	}()
}

// closeSession 在后台通知核心，这个界面不再订阅会话 id。
func (a *App) closeSession(id string) {
	if a.service == nil || id == "" {
		return
	}
	waitOp, finishOp := a.queueSessionOp(id)
	go func() {
		defer finishOp()
		waitOp()
		_ = a.service.CloseSession(context.Background(),
			protocol.CloseSessionRequest{SessionID: id})
	}()
}

func (a *App) cancelTurn(ch *chat) {
	if !ch.run.Running || ch.id == "" {
		return
	}
	service := a.service
	req := protocol.CancelTurnRequest{SessionID: ch.id, RunID: ch.run.RunID}
	go func() { _ = service.CancelTurn(context.Background(), req) }()
}

// send 记下按键时看到的轮次。运行中仍可继续输入，由 sendNext 按提交顺序交给核心。
func (a *App) send(ch *chat, text string, nextTurn bool) bool {
	if q, ok := kit.ParseBTW(text); ok {
		externalBTW := !ch.caps.SideChat && slices.ContainsFunc(ch.commands, func(c protocol.Command) bool {
			return c.Name == "btw"
		})
		if !externalBTW {
			if !a.ensureSideChatReady(ch) {
				return false
			}
			if len(ch.attachments) > 0 {
				a.showToast("旁白暂不支持附件")
				return false
			}
			if q == "" {
				a.openSideChat(ch)
				return true
			}
			return a.sendSidePrompt(ch, q)
		}
	}
	draft := promptDraft{input: text, attachments: ch.attachments}
	prompt := draftPrompt(strings.TrimSpace(text), draft.attachments)
	if !a.submitPrompt(ch, draft, prompt, nextTurn) {
		return false
	}
	ch.attachments = nil
	ch.bump()
	return true
}

func (a *App) submitPrompt(
	ch *chat, draft promptDraft, prompt []protocol.ContentBlock, nextTurn bool,
) bool {
	if a.branchSwitchPending(ch.cwd, ch.branch.dir) {
		a.showToast(branchSwitchWait)
		return false
	}
	if a.worktreeBlocked(ch.cwd) {
		a.showToast("工作树正在维护，请稍后再试")
		return false
	}
	if ch.cwdGone && a.askCwdGone(ch) {
		return false
	}
	if len(prompt) == 0 {
		return false
	}
	if !ch.canSend() {
		switch {
		case ch.picking > 0:
			a.showToast("正在选择图片，请先完成选择")
		case ch.preparing > 0:
			a.showToast("正在处理图片，请稍候")
		case ch.queueEditing != nil:
			a.showToast("请先结束编辑待发消息")
		case ch.loading || ch.id == "" || (ch.choosing && ch.fresh()):
			a.showToast("会话正在准备中，请稍候")
		default:
			a.showToast("上一条消息正在发送中，请稍候")
		}
		return false
	}
	if ch.needsReopen {
		a.askReopen(ch)
		return false
	}
	if slices.ContainsFunc(prompt, func(b protocol.ContentBlock) bool {
		return b.Type == protocol.ContentImage
	}) && !ch.acceptsImages() {
		a.showToast(ch.noImagesHint())
		return false
	}
	req := protocol.SendPromptRequest{SessionID: ch.id, Prompt: prompt}
	if ch.run.Running {
		req.RunID = ch.run.RunID
		req.Delivery = protocol.PromptInTurn
		if nextTurn {
			req.Delivery = protocol.PromptNextTurn
		} else if ch.run.Kind == protocol.RunCompaction {
			a.showToast("手动压缩期间仅支持排到下一轮")
			return false
		} else if (ch.agentID == "" || ch.caps.Compact) && len(prompt) == 1 &&
			prompt[0].Type == protocol.ContentText && prompt[0].Text == "/compact" {
			a.showToast("/compact 仅支持排到下一轮")
			return false
		}
	}
	ch.submissions = append(ch.submissions, promptSubmission{request: req, draft: draft})
	ch.err = ""
	ch.bump()
	if len(ch.submissions) == 1 {
		a.sendNext(ch)
	}
	return true
}

func (ch *chat) canRetryRun() bool {
	if ch.run.Running || ch.err == "" || ch.err != ch.run.Error {
		return false
	}
	return ch.runPromptSeq > 0 || (ch.agentID != "" && len(ch.lastPrompt) > 0)
}

func (a *App) retryFailedRun(ch *chat) {
	if !ch.canRetryRun() || !ch.canSend() || ch.loadingRetry {
		return
	}
	if ch.agentID != "" && ch.runPromptSeq <= 0 && len(ch.lastPrompt) > 0 {
		prompt := slices.Clone(ch.lastPrompt)
		draft := ch.promptDraftFrom(prompt)
		a.submitPrompt(ch, draft, prompt, false)
		return
	}
	ch.loadingRetry = true
	ch.bump()
	service := a.service
	id, seq, starts, version := ch.id, ch.runPromptSeq, ch.starts, ch.run.Version
	go func() {
		history, err := service.ListHistory(context.Background(), protocol.ListHistoryRequest{
			SessionID: id, Before: seq + 1, Limit: 1,
		})
		var prompt []protocol.ContentBlock
		for _, update := range history.Updates {
			if u, ok := update.(protocol.UserMessageChunk); ok && u.Seq == seq && u.Skill == "" {
				prompt = append(prompt, u.Content)
			}
		}
		a.post(func() {
			ch.loadingRetry = false
			ch.bump()
			if a.current != ch || ch.starts != starts || ch.run.Version != version ||
				!ch.canRetryRun() {
				return
			}
			if err != nil || len(prompt) == 0 {
				a.showToast("无法读取用于重试的用户消息")
				return
			}
			draft := ch.promptDraftFrom(prompt)
			a.submitPrompt(ch, draft, prompt, false)
		})
	}()
}

func (a *App) sendNext(ch *chat) {
	submission := ch.submissions[0]
	id, ready, gen, cwd := ch.id, ch.ready, ch.starts, ch.cwd
	if id == "" && ch.agentID != "" {
		a.sendLazyExternal(ch, submission, gen)
		return
	}
	record := a.wt.recoveries[id]
	var waitOp, finishOp func()
	if !ready {
		waitOp, finishOp = a.queueSessionOp(id)
	}
	go func() {
		if finishOp != nil {
			defer finishOp()
		}
		ctx := context.Background()
		err := requireWorktreeRecovery(record, cwd)
		if err == nil && !ready {
			waitOp()
			var resp protocol.OpenSessionResponse
			resp, err = a.service.OpenSession(ctx, protocol.OpenSessionRequest{SessionID: id})
			finishOp()
			if err == nil {
				// 打开时的快照须先于此次发送产生的更新进入主线程队列。
				a.post(func() {
					if ch.starts == gen && a.chats[id] == ch {
						ch.attach(resp.ConfigOptions, resp.State)
					}
				})
			}
		}
		if err == nil {
			_, err = a.service.SendPrompt(ctx, submission.request)
		}
		a.post(func() { a.finishSubmission(ch, submission, gen, err) })
	}()
}

// sendLazyExternal 为尚未冷启动的外部 Agent 新会话在首条消息发送时建立会话并紧接着发送。
func (a *App) sendLazyExternal(ch *chat, submission promptSubmission, gen int) {
	newReq := a.newSessionRequest(ch)
	ch.starting = true
	ch.bump()
	endOpen := a.trackSessionOpen(newReq.Cwd)
	go func() {
		ctx := context.Background()
		resp, err := a.service.NewSession(ctx, newReq)
		if err != nil {
			a.post(func() {
				endOpen()
				if ch.starts == gen {
					ch.starting = false
					ch.bump()
					a.refreshAgents()
				}
				a.finishSubmission(ch, submission, gen, err)
			})
			return
		}
		attached := make(chan bool, 1)
		a.post(func() {
			endOpen()
			if ch.starts != gen {
				a.releaseUnusedSession(resp.SessionID, newReq.AgentID,
					resp.State.AgentStatus, resp.State.Capabilities.Delete)
				attached <- false
				return
			}
			ch.starting = false
			ch.id, ch.err = resp.SessionID, ""
			a.chats[resp.SessionID] = ch
			ch.attach(resp.ConfigOptions, resp.State)
			if len(ch.submissions) > 0 {
				ch.submissions[0].request.SessionID = resp.SessionID
			}
			if a.current == ch {
				a.cwd = resp.State.Cwd
				a.syncSelectedSession()
			}
			a.refreshAgents()
			attached <- true
		})
		if !<-attached {
			return
		}
		submission.request.SessionID = resp.SessionID
		_, sendErr := a.service.SendPrompt(ctx, submission.request)
		a.post(func() { a.finishSubmission(ch, submission, gen, sendErr) })
	}()
}

func (a *App) finishSubmission(ch *chat, finished promptSubmission, gen int, err error) {
	id := finished.request.SessionID
	live := (id != "" && ch.id == id && a.chats[id] == ch) ||
		(id == "" && ch.id == "" && ch.starts == gen)
	if !live || len(ch.submissions) == 0 {
		return
	}
	ch.submissions = slices.Delete(ch.submissions, 0, 1)
	if err != nil {
		if ch.queueEditing == nil && !ch.hasDraft() && !ch.imageBusy() &&
			len(ch.submissions) == 0 && len(ch.failedDrafts) == 0 {
			ch.promptDraft = finished.draft
			ch.setInput(finished.draft.input)
			a.loadDraftThumbnails(ch, finished.draft.attachments)
		} else {
			ch.keepFailedDraft(finished.draft, err.Error())
		}
		if ch.starts == gen {
			a.finish(ch, err)
		}
	}
	ch.bump()
	if len(ch.submissions) != 0 {
		a.sendNext(ch)
	}
}

// finish 显示核心没有受理这条消息的原因；受理之后的错误经 run_state 更新送达。
func (a *App) finish(ch *chat, err error) {
	switch {
	case errors.Is(err, protocol.ErrNothingToCompact):
		a.showToast(err.Error())
	case err != nil:
		ch.err = err.Error()
		ch.bump()
		if ch.id != "" &&
			(errors.Is(err, protocol.ErrConflict) || errors.Is(err, protocol.ErrNotFound)) {
			a.askReopen(ch)
		}
		// 发送时才发现工作目录没了：与打开时一样给出恢复的对话框。
		if errors.Is(err, fs.ErrNotExist) {
			a.askCwdGone(ch)
		}
	}
}

// pickDir 让用户为尚未保存的新会话选择工作目录。
func (a *App) pickDir(ch *chat) {
	a.pickDirectory(ch, func(cwd string) {
		d := newWorktreePicker(ch)
		a.wt.picker = d
		a.bumpWorktree()
		a.useWorktree(d, cwd)
	})
}

func (a *App) pickDirectory(ch *chat, apply func(string)) {
	starts := ch.starts
	options := mygo.OpenDialogOptions{
		Parent: a.win, Title: "选择工作目录", DefaultPath: ch.cwd, Directory: true,
	}
	go func() {
		paths, err := mygo.Dialog.Open(options)
		if err != nil || len(paths) == 0 {
			return
		}
		a.post(func() {
			if a.current == ch && !a.showTasks && ch.starts == starts && ch.fresh() {
				apply(paths[0])
			}
		})
	}()
}
