package mobile

import (
	"slices"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/ws"
)

type mobileSubagentView struct {
	parent *chatSession
	obs    *kit.SubagentObserver
}

func newMobileSubagentView() *mobileSubagentView {
	return &mobileSubagentView{obs: kit.NewSubagentObserver()}
}

func (ch *chatSession) hasRunningSubagent() bool {
	return kit.RunningSubagents(ch.subagents) > 0
}

func (ch *chatSession) hasPendingAutoWake() bool {
	return ch.subagents.PendingCount > 0 && !ch.subagents.AutoWakePaused
}

func (ch *chatSession) setSubagents(st protocol.SubagentState) {
	st.Items = slices.Clone(st.Items)
	ch.subagents = st
	if ch.subagentsSig != nil {
		ch.subagentsSig.Set(st)
	}
	ch.syncTaskRun()
}

func (ch *chatSession) applySubagentsSnapshot(st protocol.SubagentState) {
	if next, ok := ch.subagents.ApplySnapshot(st); ok {
		ch.setSubagents(next)
	}
}

func (ch *chatSession) applySubagentUpdate(u protocol.SubagentUpdate) {
	if next, ok := ch.subagents.Apply(u); ok {
		ch.setSubagents(next)
	}
}

func (a *App) stopMobilePrimaryOrSubagents(ch *chatSession) {
	if ch == nil {
		return
	}
	if ch.run.Running {
		a.cancelTurn(ch)
		return
	}
	if ch.hasRunningSubagent() {
		a.stopMobileSubagent(ch, "")
	}
}

func (a *App) ensureSubagentView() *mobileSubagentView {
	if a.subagentView == nil {
		a.subagentView = newMobileSubagentView()
	}
	return a.subagentView
}

func (a *App) openSubagentView(ch *chatSession, id string) {
	if ch == nil {
		return
	}
	if id == "" && len(ch.subagents.Items) > 0 {
		id = ch.subagents.Items[0].SessionID
	}
	if id == "" {
		return
	}
	a.closeAllPickers()
	v := a.ensureSubagentView()
	if a.router == nil || a.router.Path() != "/subagent" {
		v.obs.PageGen++
	}
	a.selectMobileSubagent(ch, id)
	if a.router != nil && a.router.Path() != "/subagent" {
		a.router.Push("/subagent")
	}
}

func (a *App) selectMobileSubagent(ch *chatSession, id string) {
	v := a.ensureSubagentView()
	if v.parent == ch && v.obs.SameHealthy(id) {
		return
	}
	a.closeSubagentSubscription()
	v.parent = ch
	loadGen := v.obs.BeginLoad(id)
	cli, cgen := a.client, a.connGen
	if cli == nil || id == "" {
		v.obs.FailImmediate("未连接到桌面端")
		return
	}
	a.loadMobileSubagentAsync(v, cli, cgen, id, loadGen)
}

func (a *App) loadMobileSubagentAsync(
	v *mobileSubagentView, cli *ws.Client, cgen int, id string, loadGen int,
) {
	waitOp, finishOp := a.queueSessionOp(id)
	go func() {
		defer finishOp()
		waitOp()
		ctx, cancel := withTimeout()
		defer cancel()
		resp, openErr := cli.OpenSession(ctx, protocol.OpenSessionRequest{SessionID: id})
		finishOp()
		var history protocol.ListHistoryResponse
		var histErr error
		if openErr == nil {
			history, histErr = cli.ListHistory(ctx, protocol.ListHistoryRequest{
				SessionID: id, Before: resp.LastSeq + 1, Limit: historyPage,
			})
		}
		a.post(func() {
			if a.connGen != cgen || a.subagentView != v ||
				!v.obs.FinishLoad(id, loadGen, resp, openErr, history, histErr) {
				if openErr == nil && a.connGen == cgen &&
					(a.subagentView == nil || a.subagentView.obs.SubscribedID != id) {
					a.closeSession(cli, id)
				}
			}
		})
	}()
}

func (a *App) closeSubagentSubscription() {
	if a.subagentView == nil {
		return
	}
	if id := a.subagentView.obs.ResetSubscription(); id != "" && a.client != nil {
		a.closeSession(a.client, id)
	}
}

// closeSubagentSubscriptionIf 仅在页面挂载代次未变化时关闭订阅并释放父会话引用，
// 避免返回动画延迟清理误关快速重进的新页面，同时确保页内切换/重试/重连后退出必能退订。
func (a *App) closeSubagentSubscriptionIf(pageGen int) {
	if a.subagentView == nil || a.subagentView.obs.PageGen != pageGen {
		return
	}
	a.closeSubagentSubscription()
	a.subagentView.parent = nil
	a.subagentView.obs.Clear()
}

// resetSubagentInFlight 清理断连时被中断的子代理详情在途加载状态。
func (a *App) resetSubagentInFlight() {
	if a.subagentView == nil {
		return
	}
	a.subagentView.obs.ResetInFlight("与桌面端的连接已断开")
}

// leaveSubagentView 在父会话被删除或切换服务器时关闭并退出子代理详情页。
func (a *App) leaveSubagentView() {
	if a.subagentView != nil {
		a.closeSubagentSubscription()
		a.subagentView.parent = nil
		a.subagentView.obs.Clear()
	}
	if a.router != nil && a.router.Path() == "/subagent" {
		a.router.Back()
	}
}

func (a *App) maybeLoadOlderSubagent(v *mobileSubagentView) {
	if v == nil || v.obs.ListEl == nil {
		return
	}
	first, last := v.obs.ListEl.Visible()
	if last < first || first >= olderNear {
		return
	}
	o := v.obs
	if o.Loading || o.Paging || o.PagingErr != "" || o.Stream.Oldest <= 1 || o.SubscribedID == "" {
		return
	}
	a.loadOlderSubagent(v)
}

func (a *App) loadOlderSubagent(v *mobileSubagentView) {
	cli := a.client
	if cli == nil || v == nil {
		return
	}
	o := v.obs
	if o.Paging || o.Stream.Oldest <= 1 || o.SubscribedID == "" {
		return
	}
	cgen, loadGen, id, before := a.connGen, o.LoadGen, o.SubscribedID, o.Stream.Oldest
	o.Paging = true
	o.PagingErr = ""
	o.Bump()

	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.ListHistory(ctx, protocol.ListHistoryRequest{
			SessionID: id, Before: before, Limit: historyPage,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen || a.subagentView != v ||
				o.LoadGen != loadGen || o.SubscribedID != id {
				return
			}
			o.Paging = false
			if err != nil {
				o.PagingErr = err.Error()
				o.Bump()
				return
			}
			o.PagingErr = ""
			if len(resp.Updates) > 0 {
				o.Stream.Prepend(resp.Updates, resp.Oldest)
			} else {
				o.Stream.Oldest = resp.Oldest
			}
			o.Bump()
		})
	}()
}

func (a *App) applySubagentNotification(n protocol.Notification) {
	if a.subagentView == nil {
		return
	}
	a.subagentView.obs.ApplyNotification(n)
}

func (a *App) stopMobileSubagent(ch *chatSession, subagentID string) {
	cli := a.client
	if cli == nil || ch == nil || ch.id == "" {
		return
	}
	req := protocol.StopSubagentRequest{SessionID: ch.id, SubagentID: subagentID}
	go func() {
		ctx, cancel := withTimeout()
		err := cli.StopSubagent(ctx, req)
		cancel()
		if err != nil {
			a.post(func() { a.showToast("停止子代理失败：" + err.Error()) })
		}
	}()
}

func (a *App) flushMobileSubagentResults(ch *chatSession) {
	cli := a.client
	if cli == nil || ch == nil || ch.id == "" {
		return
	}
	req := protocol.FlushSubagentResultsRequest{SessionID: ch.id}
	go func() {
		ctx, cancel := withTimeout()
		err := cli.FlushSubagentResults(ctx, req)
		cancel()
		if err != nil {
			a.post(func() { a.showToast("交付子代理结果失败：" + err.Error()) })
		}
	}()
}
