package desktop

import (
	"context"
	"slices"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (ch *chat) ensureSubagentView() *kit.SubagentObserver {
	if ch.subagentView == nil {
		ch.subagentView = kit.NewSubagentObserver()
	}
	return ch.subagentView
}

func (ch *chat) hasRunningSubagent() bool {
	return kit.RunningSubagents(ch.subagents) > 0
}

func (ch *chat) hasPendingAutoWake() bool {
	return ch.subagents.PendingCount > 0 && !ch.subagents.AutoWakePaused
}

func (ch *chat) hasSubagents() bool {
	return len(ch.subagents.Items) > 0
}

func (ch *chat) setSubagents(st protocol.SubagentState) {
	st.Items = slices.Clone(st.Items)
	ch.subagents = st
	if ch.subagentsSig != nil {
		ch.subagentsSig.Set(st)
	}
	ch.syncTaskRun()
}

func (ch *chat) applySubagentsSnapshot(st protocol.SubagentState) {
	if next, ok := ch.subagents.ApplySnapshot(st); ok {
		ch.setSubagents(next)
	}
}

func (ch *chat) applySubagentUpdate(u protocol.SubagentUpdate) {
	if next, ok := ch.subagents.Apply(u); ok {
		ch.setSubagents(next)
	}
}

func (a *App) stopPrimaryOrSubagents(ch *chat) {
	if ch == nil {
		return
	}
	if ch.run.Running {
		a.cancelTurn(ch)
		return
	}
	if ch.hasRunningSubagent() {
		a.stopSubagent(ch, "")
	}
}

func (a *App) toggleSubagents() {
	if a.current == nil || !a.current.hasSubagents() {
		return
	}
	a.togglePanel(subagentPanel)
}

func (a *App) openSubagentPanel(ch *chat, subagentID string) {
	if ch == nil {
		return
	}
	if subagentID == "" && len(ch.subagents.Items) > 0 {
		subagentID = ch.subagents.Items[0].SessionID
	}
	if subagentID == "" {
		return
	}
	a.setShowTasks(false)
	ch.setInspectorOpen(true)
	ch.setInspectorTab(subagentPanel)
	a.selectSubagent(ch, subagentID)
	a.syncWatch(ch)
}

func (a *App) selectSubagent(ch *chat, id string) {
	if ch == nil {
		return
	}
	v := ch.ensureSubagentView()
	if id == "" && len(ch.subagents.Items) > 0 {
		id = ch.subagents.Items[0].SessionID
	}
	if id == "" {
		a.closeSubagentSubscription(ch)
		v.Clear()
		return
	}
	if v.SameHealthy(id) {
		return
	}
	a.closeSubagentSubscription(ch)
	loadGen := v.BeginLoad(id)
	service := a.service
	if service == nil {
		v.FailImmediate("服务尚未就绪")
		return
	}
	if a.subagentViews == nil {
		a.subagentViews = map[string]*chat{}
	}
	a.subagentViews[id] = ch
	a.loadSubagentAsync(ch, v, service, id, loadGen)
}

func (a *App) loadSubagentAsync(
	ch *chat, v *kit.SubagentObserver, service protocol.Service, id string, loadGen int,
) {
	waitOp, finishOp := a.queueSessionOp(id)
	go func() {
		defer finishOp()
		ctx := context.Background()
		waitOp()
		resp, openErr := service.OpenSession(ctx, protocol.OpenSessionRequest{SessionID: id})
		finishOp()
		var history protocol.ListHistoryResponse
		var histErr error
		if openErr == nil {
			history, histErr = service.ListHistory(ctx, protocol.ListHistoryRequest{
				SessionID: id, Before: resp.LastSeq + 1, Limit: historyPage,
			})
		}
		a.post(func() {
			if ch.subagentView != v || !v.FinishLoad(id, loadGen, resp, openErr, history, histErr) {
				if openErr == nil && a.subagentViews[id] == nil {
					a.closeSession(id)
				}
				return
			}
			if openErr != nil && a.subagentViews[id] == ch {
				delete(a.subagentViews, id)
			}
		})
	}()
}

func (a *App) closeSubagentSubscription(ch *chat) {
	if ch == nil || ch.subagentView == nil {
		return
	}
	if id := ch.subagentView.ResetSubscription(); id != "" {
		if a.subagentViews[id] == ch {
			delete(a.subagentViews, id)
		}
		a.closeSession(id)
	}
}

// loadOlderSubagent 在子代理记录列表滚近顶部时加载更早一页历史。
func (a *App) loadOlderSubagent(ch *chat, v *kit.SubagentObserver) {
	if ch == nil || v == nil || v.ListEl == nil || a.service == nil {
		return
	}
	first, last := v.ListEl.Visible()
	if last < first || first >= olderNear {
		return
	}
	if v.Loading || v.Paging || v.PagingErr != "" || v.Stream.Oldest <= 1 || v.SubscribedID == "" {
		return
	}
	a.fetchOlderSubagent(ch, v)
}

func (a *App) fetchOlderSubagent(ch *chat, v *kit.SubagentObserver) {
	if ch == nil || v == nil || a.service == nil ||
		v.Paging || v.Stream.Oldest <= 1 || v.SubscribedID == "" {
		return
	}
	v.Paging = true
	v.PagingErr = ""
	v.Bump()
	id, before, loadGen := v.SubscribedID, v.Stream.Oldest, v.LoadGen
	service := a.service
	go func() {
		history, err := service.ListHistory(context.Background(), protocol.ListHistoryRequest{
			SessionID: id, Before: before, Limit: historyPage,
		})
		a.post(func() {
			if ch.subagentView != v || v.LoadGen != loadGen || v.SubscribedID != id {
				return
			}
			v.Paging = false
			if err != nil {
				v.PagingErr = err.Error()
				v.Bump()
				return
			}
			v.PagingErr = ""
			v.Stream.Prepend(history.Updates, history.Oldest)
			v.Bump()
		})
	}()
}

func (a *App) applySubagentNotification(ch *chat, n protocol.Notification) {
	if ch == nil || ch.subagentView == nil {
		return
	}
	ch.subagentView.ApplyNotification(n)
}

func (a *App) stopSubagent(ch *chat, subagentID string) {
	if ch == nil || ch.id == "" || a.service == nil {
		return
	}
	service := a.service
	req := protocol.StopSubagentRequest{SessionID: ch.id, SubagentID: subagentID}
	go func() {
		if err := service.StopSubagent(context.Background(), req); err != nil {
			a.post(func() { a.showToast("停止子代理失败：" + err.Error()) })
		}
	}()
}

func (a *App) flushSubagentResults(ch *chat) {
	if ch == nil || ch.id == "" || a.service == nil {
		return
	}
	service := a.service
	req := protocol.FlushSubagentResultsRequest{SessionID: ch.id}
	go func() {
		if err := service.FlushSubagentResults(context.Background(), req); err != nil {
			a.post(func() { a.showToast("交付子代理结果失败：" + err.Error()) })
		}
	}()
}
