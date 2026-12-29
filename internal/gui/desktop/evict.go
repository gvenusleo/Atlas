package desktop

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxIdleChats 是内存里最多保留的后台空闲会话数；超出后按最近使用顺序回收，
// 避免后台常驻时历史会话、图片位图与目录监视器无界增长。
const maxIdleChats = 12

// maxMountedViews 是主区最多同时保持挂载（非当前项隐藏）的会话视图数；
// 按最近查看顺序 LRU 淘汰，避免切换或停留后重复销毁重建整棵视图树与重排 Markdown。
const maxMountedViews = 4

const (
	// idleChatTTL 是窗口可见时后台空闲会话的超时回收时长。
	idleChatTTL = 30 * time.Minute
	// idleMountedTTL 是非当前挂载视图的超时卸载时长（仅卸 UI 树，会话留在 a.chats）。
	idleMountedTTL = 10 * time.Minute
	// idleResourceTTL 是因终端或草稿无法整体回收的后台会话降级释放只读 PDF 与图片缓存的时长。
	idleResourceTTL = 15 * time.Minute
	// hiddenWindowDelay 是主窗口隐藏到托盘后执行全面瘦身的宽限时长。
	hiddenWindowDelay = 10 * time.Minute
)

// sessionBadge 在后台会话被回收后保留侧栏与任务历史的轻量状态点，
// 以及未写入历史的运行错误，重开时恢复显示。
type sessionBadge struct {
	err       string
	unread    bool
	scheduled bool
}

// sessionViewMemo 在会话被回收后保留轻量的界面状态，再次打开时恢复。
type sessionViewMemo struct {
	openFiles     []string
	activeFile    string
	inspectorOpen bool
	inspectorTab  sidePanel
}

func badgeOf(ch *chat) (sessionBadge, bool) {
	if ch == nil || ch.err == "" && !ch.unread {
		return sessionBadge{}, false
	}
	return sessionBadge{err: ch.err, unread: ch.unread, scheduled: ch.job != nil}, true
}

func (a *App) touchChat(ch *chat) {
	if ch == nil {
		return
	}
	a.chatUse++
	ch.used = a.chatUse
}

func (a *App) takeBadge(id string) sessionBadge {
	b := a.badges[id]
	delete(a.badges, id)
	return b
}

func (a *App) clearBadge(id string) {
	delete(a.badges, id)
}

// evictIdleChats 按最近使用顺序回收超过 maxIdleChats 的后台空闲会话（普通与已结束任务会话共用配额）。
func (a *App) evictIdleChats() {
	var idle []*chat
	for _, ch := range a.chats {
		if !a.canEvictChat(ch) {
			continue
		}
		idle = append(idle, ch)
	}
	if len(idle) <= maxIdleChats {
		return
	}
	slices.SortFunc(idle, func(x, y *chat) int {
		return cmp.Or(cmp.Compare(x.used, y.used), cmp.Compare(x.id, y.id))
	})
	for _, ch := range idle[:len(idle)-maxIdleChats] {
		a.evictChat(ch)
	}
}

func chatBusyForIdle(ch *chat) bool {
	if ch == nil {
		return false
	}
	if ch.run.Running || ch.hasRunningSubagent() || ch.hasPendingAutoWake() ||
		ch.side.Run.Running || ch.side.Sending || ch.side.Clearing ||
		ch.loading || ch.paging || ch.choosing || ch.loadingRetry ||
		ch.refreshingOptions != 0 || ch.resuming || ch.imageBusy() {
		return true
	}
	return ch.job != nil && (ch.job.sending || !ch.job.titled && ch.err == "")
}

func (a *App) markChatIdle(ch *chat) {
	if ch == nil || ch == a.current {
		return
	}
	if chatBusyForIdle(ch) {
		ch.idleSince = time.Time{}
		return
	}
	if ch.idleSince.IsZero() {
		ch.idleSince = a.now()
	}
}

func (a *App) canEvictChat(ch *chat) bool {
	if ch == nil || ch == a.current || ch.id == "" || !ch.saved {
		return false
	}
	if ch.agentID != "" && !ch.caps.CanReload {
		return false
	}
	if chatBusyForIdle(ch) {
		return false
	}
	if len(ch.submissions) != 0 || len(ch.failedDrafts) != 0 ||
		len(ch.queue.Items) != 0 || ch.queueEditing != nil || ch.hasDraft() ||
		strings.TrimSpace(ch.side.InputSig.Peek()) != "" {
		return false
	}
	if len(ch.terms) != 0 || ch.busyFiles() {
		return false
	}
	return !a.chatReferenced(ch)
}

// sweepIdleChats 由主窗口每分钟时钟驱动：回收超时空闲会话、卸载超时非当前挂载视图，
// 并在窗口隐藏到托盘超过宽限期时收紧后台资源；对因终端或草稿无法整体回收的后台会话，
// 同步降级释放可重建的只读 PDF 查看器与 Markdown 图片缓存。
func (a *App) sweepIdleChats() {
	now := a.now()
	for _, ch := range a.chats {
		if ch == a.current || chatBusyForIdle(ch) {
			ch.idleSince = time.Time{}
			continue
		}
		if ch.idleSince.IsZero() {
			ch.idleSince = now
		}
	}
	hiddenSweep := a.windowHidden && !a.hiddenAt.IsZero() &&
		now.Sub(a.hiddenAt) >= hiddenWindowDelay

	for _, ch := range slices.Collect(maps.Values(a.chats)) {
		if !a.canEvictChat(ch) {
			continue
		}
		if hiddenSweep || (!ch.idleSince.IsZero() && now.Sub(ch.idleSince) >= idleChatTTL) {
			a.evictChat(ch)
		}
	}

	nextMounted := slices.DeleteFunc(slices.Clone(a.mountedChats), func(ch *chat) bool {
		if ch == nil || !a.chatActive(ch) {
			return true
		}
		if ch == a.current {
			return false
		}
		return hiddenSweep || (!ch.idleSince.IsZero() && now.Sub(ch.idleSince) >= idleMountedTTL)
	})
	if !slices.Equal(nextMounted, a.mountedChats) {
		a.mountedChats = nextMounted
		setSig(a.mountedChatsSig, nextMounted)
	}

	for _, ch := range a.chats {
		if ch == a.current || chatBusyForIdle(ch) {
			continue
		}
		if hiddenSweep || (!ch.idleSince.IsZero() && now.Sub(ch.idleSince) >= idleResourceTTL) {
			a.trimBackgroundChat(ch)
		}
	}
}

// trimBackgroundChat 无损释放后台留存会话中可按需重建的附属重资源：清空 Markdown 图片缓存，
// 并挂起无密码的只读 PDF 查看器（保留路径与页码，切回标签时自动恢复）。
func (a *App) trimBackgroundChat(ch *chat) {
	ch.mdImages.Clear()
	if ch.files == nil {
		return
	}
	for _, tb := range ch.files.tabs {
		tb.mdImages.Clear()
		tb.suspendPDF()
	}
}

func (a *App) chatReferenced(ch *chat) bool {
	if a.unsaved.ch == ch || a.fileCreate != nil && a.fileCreate.ch == ch ||
		a.fileRename != nil && a.fileRename.ch == ch {
		return true
	}
	if a.wt.picker != nil && a.wt.picker.ch == ch {
		return true
	}
	if a.dialog.reopenOpen != nil && a.dialog.reopenOpen.Peek() && a.dialog.reopenChat == ch ||
		a.dialog.cwdGoneOpen != nil && a.dialog.cwdGoneOpen.Peek() && a.dialog.cwdGoneChat == ch {
		return true
	}
	return false
}

func (a *App) chatActive(ch *chat) bool {
	if ch == nil {
		return false
	}
	if ch == a.current {
		return true
	}
	if ch.id != "" {
		return a.chats[ch.id] == ch
	}
	for _, other := range a.chats {
		if other == ch {
			return true
		}
	}
	return false
}

// queueSessionOp 保证同一会话的打开、刷新与关闭按主线程发起顺序串行执行，
// 避免回收发起的 CloseSession 晚于重开的 OpenSession 到达核心而取消新订阅。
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
		if a.canPost() {
			a.post(func() {
				if a.sessionOps[id] == done {
					delete(a.sessionOps, id)
				}
			})
		}
	})
	wait = func() {
		if prev != nil {
			<-prev
		}
	}
	return wait, finish
}

// syncMountedChats 按最近查看顺序维护主区挂载视图池，超出 maxMountedViews 时仅卸载 UI 树，
// 后台会话状态与后端订阅仍保留在 a.chats 中。
func (a *App) syncMountedChats() {
	next := slices.DeleteFunc(slices.Clone(a.mountedChats), func(ch *chat) bool {
		return ch == nil || !a.chatActive(ch)
	})
	if a.current != nil && !slices.Contains(next, a.current) {
		next = append(next, a.current)
	}
	for len(next) > maxMountedViews {
		dropIdx := -1
		for i, ch := range next {
			if ch == a.current {
				continue
			}
			if dropIdx < 0 || ch.used < next[dropIdx].used {
				dropIdx = i
			}
		}
		if dropIdx < 0 {
			break
		}
		next = slices.Delete(next, dropIdx, dropIdx+1)
	}
	a.mountedChats = next
	setSig(a.mountedChatsSig, next)
}

func (a *App) evictChat(ch *chat) {
	if b, ok := badgeOf(ch); ok {
		if a.badges == nil {
			a.badges = map[string]sessionBadge{}
		}
		a.badges[ch.id] = b
	}
	a.saveViewMemo(ch)
	if ch.job != nil && a.tasks.launched[ch.job.task.ID] == ch {
		delete(a.tasks.launched, ch.job.task.ID)
	}
	ch.mdImages.Clear()
	a.closeSubagentSubscription(ch)
	ch.closePanels()
	delete(a.chats, ch.id)
	a.syncMountedChats()
	a.closeSession(ch.id)
}

func (a *App) saveViewMemo(ch *chat) {
	if ch == nil || ch.id == "" {
		return
	}
	var memo sessionViewMemo
	if ch.inspectorOpen && ch.inspectorTab != termPanel {
		memo.inspectorOpen, memo.inspectorTab = true, ch.inspectorTab
	}
	if ch.files != nil {
		for _, tb := range ch.files.tabs {
			memo.openFiles = append(memo.openFiles, tb.path)
		}
		memo.activeFile = ch.files.activePath()
	}
	if !memo.inspectorOpen && len(memo.openFiles) == 0 {
		delete(a.viewCache, ch.id)
		return
	}
	if a.viewCache == nil {
		a.viewCache = map[string]sessionViewMemo{}
	}
	a.viewCache[ch.id] = memo
}

func (a *App) restoreViewMemo(ch *chat) {
	memo, ok := a.viewCache[ch.id]
	if !ok {
		return
	}
	delete(a.viewCache, ch.id)
	if len(memo.openFiles) > 0 {
		if ch.files == nil {
			ch.files = newFilePanel()
		}
		for _, p := range memo.openFiles {
			a.openFile(ch, p)
		}
		if memo.activeFile != "" {
			if i := slices.IndexFunc(ch.files.tabs, func(tb *fileTab) bool {
				return tb.path == memo.activeFile
			}); i >= 0 {
				ch.files.setActive(i)
			}
		}
	}
	if memo.inspectorOpen {
		if memo.inspectorTab == subagentPanel {
			if ch.hasSubagents() {
				if ch == a.current && !a.windowHidden && !a.showTasks {
					a.switchInspectorTab(ch, subagentPanel)
				} else {
					ch.setInspectorOpen(true)
					ch.setInspectorTab(subagentPanel)
				}
			}
		} else {
			a.switchInspectorTab(ch, memo.inspectorTab)
		}
	}
}
