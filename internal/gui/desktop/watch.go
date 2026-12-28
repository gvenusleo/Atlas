package desktop

import (
	"context"
	"path"
	"strings"

	"github.com/egoist/mygo"
)

// watchFiles 开始监视 ch 的工作目录：文件面板里读过的目录有变化就重读，打开的文件被别处
// 改动时同步到标签，更改面板开着时重新读取更改。只要“某个目录里有变化”的提示
// （HintsOnly）：不给整棵树做快照，工作目录是家目录这样的大目录时也不费事，而我们本来就只是
// 重读读过的目录、核对所有标签。目录太大监视不了时不监视，只在打开面板与切换标签时核对。
func (a *App) watchFiles(ch *chat) {
	cwd, starts := ch.cwd, ch.starts
	ch.stopWatch()
	ctx, cancel := context.WithCancel(context.Background())
	ch.unwatch = cancel
	go func() {
		opts := mygo.FileWatchOptions{Recursive: true, HintsOnly: true, Ignore: watchSkips}
		w, err := mygo.WatchFiles(ctx, cwd, opts)
		if err != nil {
			return
		}
		defer w.Close()
		for {
			events, err := w.Next(ctx)
			if err != nil {
				return
			}
			a.post(func() {
				if ctx.Err() != nil || ch.starts != starts || !a.chatActive(ch) {
					return
				}
				a.filesChanged(ch, cwd, events)
			})
		}
	}()
}

// shouldWatch 报告 ch 是否需要保持目录与 Git 文件系统监视：仅当前可见的活跃会话挂载监视器，
// 切离会话、进入定时任务视图或窗口隐藏到托盘时立即释放，避免后台多开会话空转消费系统句柄。
func (a *App) shouldWatch(ch *chat) bool {
	return ch != nil && ch == a.current && !a.windowHidden && !a.showTasks && a.chatActive(ch)
}

// watchHead 监视 Git 目录的直接子项，覆盖 HEAD 与索引变化；仅对当前可见会话启用。
func (a *App) watchHead(ch *chat) {
	if ch.unwatchHead != nil || !a.shouldWatch(ch) || ch.branch.dir == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch.unwatchHead = cancel
	dir, starts := ch.branch.dir, ch.starts
	go func() {
		w, err := mygo.WatchFiles(ctx, dir, mygo.FileWatchOptions{HintsOnly: true})
		if err != nil {
			return
		}
		defer w.Close()
		for {
			if _, err := w.Next(ctx); err != nil {
				return
			}
			a.post(func() {
				if ctx.Err() != nil || ch.starts != starts || !a.chatActive(ch) {
					return
				}
				a.refreshBranch(ch, true)
				if cp := ch.changes; cp != nil && ch.panelOpen(changesPanel) && cp.cwd == ch.cwd {
					a.scheduleRefreshChanges(ch)
				}
			})
		}
	}()
}

// stopWatchHead 停止监视 Git 目录。
func (ch *chat) stopWatchHead() {
	if ch.unwatchHead != nil {
		ch.unwatchHead()
		ch.unwatchHead = nil
	}
}

// syncWatch 让监视与面板一致：仅当会话为当前可见会话且更改或文件面板开着（或已有打开的
// 文件标签）时监视工作目录，否则停止。
func (a *App) syncWatch(ch *chat) {
	if !a.shouldWatch(ch) {
		ch.stopWatch()
		return
	}
	hasOpenTabs := ch.files != nil && len(ch.files.tabs) > 0
	if !ch.panelOpen(changesPanel) && !ch.panelOpen(filesPanel) && !hasOpenTabs {
		ch.stopWatch()
		return
	}
	if ch.unwatch == nil {
		a.watchFiles(ch)
	}
}

// resumeActiveChat 在切回会话或从托盘恢复窗口时重新挂载监视器，并补做一次轻量同步以衔接
// 后台停监视期间可能发生的文件或 Git 变更。
func (a *App) resumeActiveChat(ch *chat) {
	if !a.shouldWatch(ch) || !a.canPost() {
		return
	}
	a.syncWatch(ch)
	if ch.branch.dir != "" {
		a.watchHead(ch)
	}
	if !ch.loading && (ch.ready || ch.branch.dir != "") {
		a.refreshBranch(ch, false)
	}
	if ch.changes != nil && ch.panelOpen(changesPanel) {
		a.refreshChanges(ch)
	}
	if fp := ch.files; fp != nil {
		filesVisible := ch.panelOpen(filesPanel)
		if filesVisible && fp.cwd == ch.cwd {
			a.refreshFileTree(ch)
		}
		for i, tb := range fp.tabs {
			if tb.pdfSuspended && (!filesVisible || i != fp.active) {
				continue
			}
			a.syncTab(tb)
		}
	}
}

// stopWatch 停止监视工作目录。
func (ch *chat) stopWatch() {
	if ch.unwatch != nil {
		ch.unwatch()
		ch.unwatch = nil
	}
	if ch.changes != nil {
		ch.changes.stopDebounce()
	}
}

// watchSkips 是监视时不看的目录：.git 里的变化太碎，node_modules 太大。
func watchSkips(p string, isDir bool) bool {
	name := path.Base(p)
	return isDir && (name == ".git" || name == "node_modules")
}

// filesChanged 处理工作目录里的一批变化：更改面板开着就重新读取更改，文件面板里读过的目录
// 有变化的重新读，打开的文件核对一遍。事件的 Path 是“其中或其下有变化”的目录，"." 是整个
// 工作目录。
func (a *App) filesChanged(ch *chat, cwd string, events []mygo.FileEvent) {
	if !a.chatActive(ch) {
		return
	}
	if cp := ch.changes; cp != nil && ch.panelOpen(changesPanel) && cp.cwd == cwd {
		a.scheduleRefreshChanges(ch)
	}
	fp := ch.files
	if fp == nil || fp.cwd != cwd || (!ch.panelOpen(filesPanel) && len(fp.tabs) == 0) {
		return
	}
	if ch.panelOpen(filesPanel) {
		for dir := range fp.kids {
			// 已折叠的目录在重新展开时会重读，无需在折叠期间触发后台读取。
			if dir != "" && !fp.openDirs.PeekHas(dir) {
				continue
			}
			for _, ev := range events {
				if ev.Path == "." || dir == ev.Path || strings.HasPrefix(dir, ev.Path+"/") {
					a.readDir(ch, dir)
					break
				}
			}
		}
	}
	filesVisible := ch.panelOpen(filesPanel)
	for i, tb := range fp.tabs {
		if tb.pdfSuspended && (!filesVisible || i != fp.active) {
			continue
		}
		a.syncTab(tb)
	}
}
