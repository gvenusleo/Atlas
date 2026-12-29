package kit

import (
	"cmp"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// SubagentObserver 维护单个只读子代理详情观察器的界面状态，由桌面端检查器与移动端详情页共用。
type SubagentObserver struct {
	ActiveID     string
	SubscribedID string
	Epoch        uint64
	HistoryEnd   int64
	LoadGen      int // 异步加载与退订代次
	PageGen      int // 移动端路由挂载代次，与 LoadGen 分离，防止切换/重试/重连后退出页面漏退订
	Loading      bool
	Paging       bool
	PagingErr    string
	Err          string
	Pending      []protocol.Notification
	Stream       *Stream
	Run          protocol.RunStateUpdate
	RunSig       *ui.Signal[protocol.RunStateUpdate]
	LastRunText  string
	Rev          *ui.Signal[int]
	Scroll       *ui.ScrollState
	ListEl       *ui.ListElement[*ChatBlock, int]
	PickerOpen   *ui.Signal[bool]
}

// NewSubagentObserver 创建空的只读子代理观察器状态。
func NewSubagentObserver() *SubagentObserver {
	return &SubagentObserver{
		Stream:     NewStream(),
		RunSig:     ui.NewSignal(protocol.RunStateUpdate{}),
		Rev:        ui.NewSignal(0),
		Scroll:     ui.NewScrollState(),
		PickerOpen: ui.NewSignal(false),
	}
}

// Bump 通知依赖观察器状态的界面刷新。
func (v *SubagentObserver) Bump() { Bump(v.Rev) }

// SameHealthy 报告当前是否已健康订阅目标子会话，无需重复重开。
func (v *SubagentObserver) SameHealthy(id string) bool {
	return id != "" && v.SubscribedID == id && v.ActiveID == id && v.Err == ""
}

// BeginLoad 初始化一次子会话订阅与历史加载，返回新的异步加载代次。
func (v *SubagentObserver) BeginLoad(id string) int {
	v.ActiveID = id
	v.SubscribedID = id
	v.Epoch = 0
	v.HistoryEnd = 0
	v.Loading = true
	v.Paging = false
	v.PagingErr = ""
	v.Err = ""
	v.Pending = nil
	v.LastRunText = ""
	v.Scroll = ui.NewScrollState()
	v.Run = protocol.RunStateUpdate{}
	v.RunSig.Set(protocol.RunStateUpdate{})
	v.Stream.Load(nil, 0)
	v.LoadGen++
	v.Bump()
	return v.LoadGen
}

// FailImmediate 在无法发起请求（如未连接）时立即结束加载态并记录错误。
func (v *SubagentObserver) FailImmediate(msg string) {
	v.Loading = false
	v.SubscribedID = ""
	v.Err = msg
	v.Bump()
}

// FinishLoad 落地 OpenSession 与 ListHistory 的返回结果；OpenSession 失败时清除脏订阅并不加载历史。
// 返回是否被当前有效代次消费。
func (v *SubagentObserver) FinishLoad(
	id string, loadGen int,
	openResp protocol.OpenSessionResponse, openErr error,
	histResp protocol.ListHistoryResponse, histErr error,
) bool {
	if v.LoadGen != loadGen || v.SubscribedID != id {
		return false
	}
	pending := v.Pending
	v.Loading, v.Pending = false, nil
	if openErr != nil {
		v.SubscribedID = ""
		v.Err = openErr.Error()
		v.Bump()
		return true
	}
	v.Epoch = openResp.State.Epoch
	v.Run = openResp.State.Run
	v.RunSig.Set(openResp.State.Run)
	if histErr == nil {
		v.Stream.Load(histResp.Updates, histResp.Oldest)
		v.HistoryEnd = openResp.LastSeq
	} else {
		v.Err = histErr.Error()
	}
	v.Bump()
	for _, n := range pending {
		v.ApplyNotification(n)
	}
	return true
}

// ResetSubscription 使在途加载失效并返回需要退订的旧子会话 ID。
func (v *SubagentObserver) ResetSubscription() string {
	v.LoadGen++
	v.Loading = false
	v.Paging = false
	v.PagingErr = ""
	v.Pending = nil
	if v.PickerOpen != nil {
		v.PickerOpen.Set(false)
	}
	id := v.SubscribedID
	v.SubscribedID = ""
	return id
}

// ResetInFlight 清理断连时被中断的在途加载与订阅标记；若正处于首次加载且无内容，
// 则记录 disconnectErr 防止页面退化为空白页。
func (v *SubagentObserver) ResetInFlight(disconnectErr string) {
	v.LoadGen++
	wasLoading := v.Loading
	v.Loading = false
	v.Paging = false
	v.PagingErr = ""
	v.Pending = nil
	v.SubscribedID = ""
	if wasLoading && disconnectErr != "" && len(v.Stream.Items) == 0 && v.Err == "" {
		v.Err = disconnectErr
	}
	v.Bump()
}

// Clear 彻底清空观察器展示内容、运行态与活跃 ID，释放对话流引用。
func (v *SubagentObserver) Clear() {
	v.ActiveID = ""
	v.Err = ""
	v.PagingErr = ""
	v.LastRunText = ""
	v.Run = protocol.RunStateUpdate{}
	v.RunSig.Set(protocol.RunStateUpdate{})
	v.Stream.Load(nil, 0)
	v.Bump()
}

// ApplyNotification 消费属于当前订阅子会话的一条实时通知。
func (v *SubagentObserver) ApplyNotification(n protocol.Notification) bool {
	if v.SubscribedID != n.SessionID {
		return false
	}
	if v.Loading {
		v.Pending = append(v.Pending, n)
		return true
	}
	if n.Epoch != 0 && v.Epoch != 0 && n.Epoch != v.Epoch ||
		n.Seq != 0 && n.Seq <= v.HistoryEnd {
		return true
	}
	if res := v.Stream.Apply(n.Update); res.Handled {
		if res.StructureChanged {
			v.Bump()
		}
		return true
	}
	if u, ok := n.Update.(protocol.RunStateUpdate); ok {
		if !AcceptsRunState(v.Run, u) {
			return true
		}
		v.Run = u
		v.RunSig.Set(u)
		if !u.Running || u.PreviousRunID != 0 {
			v.Stream.Settle("已中断")
		}
		v.Bump()
	}
	return true
}

// SubagentRows 组合子代理详情流的虚拟列表行，与主对话/旁白共用 attachedRun 衔接及独立翻页错误行。
func SubagentRows(v *SubagentObserver, showPagingErr bool) (
	rows *ui.Memo[[]*ChatBlock], attachedRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
	runTarget := func() float32 {
		if v.RunSig.Get().Running && !v.Stream.IsCompacting() {
			return 1
		}
		return 0
	}
	runAlpha = ui.AnimateTo(runTarget, ActionFadeIn)
	showRun := ui.NewMemo(func() bool { return runTarget() > 0 || runAlpha.Get() > 0 })
	showOlderErr := ui.NewMemo(func() bool {
		if !showPagingErr {
			return false
		}
		v.Rev.Get()
		return !v.Paging && v.PagingErr != ""
	})
	attachedRun = ui.NewMemo(func() bool {
		if !showRun.Get() {
			return false
		}
		blocks := v.Stream.BlocksSig.Get()
		return len(blocks) > 0 && blocks[len(blocks)-1].Kind == BlockReplyActions
	})
	rows = ui.NewMemoFunc(func() []*ChatBlock {
		blocks := v.Stream.BlocksSig.Get()
		hasOlder, hasRun := showOlderErr.Get(), showRun.Get()
		if !hasOlder && !hasRun {
			return blocks
		}
		attached := hasRun && attachedRun.Get()
		out := make([]*ChatBlock, 0, len(blocks)+2)
		if hasOlder {
			out = append(out, OlderStatusRow)
		}
		if attached {
			out = append(out, blocks[:len(blocks)-1]...)
			out = append(out, RunStatusRow)
			return out
		}
		out = append(out, blocks...)
		if hasRun {
			out = append(out, RunStatusRow)
		}
		return out
	}, nil)
	return rows, attachedRun, runAlpha
}

// SubagentStateEqual 比较两份子代理状态快照是否完全等价，用于细粒度信号去重。
func SubagentStateEqual(a, b protocol.SubagentState) bool {
	return a.Version == b.Version &&
		a.PendingCount == b.PendingCount &&
		a.AutoWakePaused == b.AutoWakePaused &&
		slices.Equal(a.Items, b.Items)
}

// FindSubagent 在状态快照中按子会话 ID 查找对应摘要。
func FindSubagent(state protocol.SubagentState, id string) (protocol.SubagentSummary, bool) {
	for _, item := range state.Items {
		if item.SessionID == id {
			return item, true
		}
	}
	return protocol.SubagentSummary{}, false
}

// RunningSubagents 返回当前处于运行中的子代理数量。
func RunningSubagents(state protocol.SubagentState) int {
	var count int
	for _, item := range state.Items {
		if item.Status == protocol.SubagentRunning {
			count++
		}
	}
	return count
}

// SettleInvalidatedSubagents 在父会话失效时收敛本地子代理运行态与待唤醒计数，
// 防止核心跳过 SubagentUpdate 广播导致加载动画、停止按钮与侧栏脉冲永久卡死。
func SettleInvalidatedSubagents(st protocol.SubagentState) protocol.SubagentState {
	next := st
	next.PendingCount = 0
	next.AutoWakePaused = false
	if len(st.Items) > 0 {
		next.Items = slices.Clone(st.Items)
		for i := range next.Items {
			if next.Items[i].Status == protocol.SubagentRunning {
				next.Items[i].Status = protocol.SubagentStopped
				next.Items[i].CurrentAction = ""
			}
		}
	}
	return next
}

// SubagentRunTick 在 active() 且 visible() 均为真时每秒递增一次信号，经 Memo 收敛为布尔值，
// 防止 250ms 进展推送反复重置 1 秒定时器或在隐藏视图上后台空转。
func SubagentRunTick(c *ui.Context, active, visible func() bool) *ui.Signal[int] {
	tick := ui.NewSignal(0)
	on := ui.NewMemo(func() bool {
		if active == nil || !active() {
			return false
		}
		return visible == nil || visible()
	})
	ui.Effect(func() {
		if !on.Get() {
			return
		}
		var cancel func()
		var step func()
		step = func() {
			tick.Set(tick.Peek() + 1)
			cancel = c.After(time.Second, step)
		}
		cancel = c.After(time.Second, step)
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	})
	return tick
}

// ResolveActiveSubagent 按优先 ID 返回当前待展示的子代理摘要；
// 若 activeID 非空但已被 50 条窗口裁剪则不误回退到其他子代理，仅 activeID 为空时取首项。
func ResolveActiveSubagent(
	st protocol.SubagentState, activeID string,
) (protocol.SubagentSummary, bool) {
	if activeID != "" {
		return FindSubagent(st, activeID)
	}
	if len(st.Items) > 0 {
		return st.Items[0], true
	}
	return protocol.SubagentSummary{}, false
}

// SubagentActiveError 合并子代理摘要、实时运行态与历史加载错误说明，供详情页横幅展示。
func SubagentActiveError(
	sum protocol.SubagentSummary, run protocol.RunStateUpdate, loadErr string,
) string {
	return cmp.Or(sum.Error, run.Error, loadErr)
}

// ComputeTaskRun 合并主轮与活跃子代理（含自动唤醒防抖等待期）的连续运行态与计时起点，
// 使主对话尾项在整轮任务未完成前保持统一的加载动画与连续耗时。
func ComputeTaskRun(
	prevSince time.Time, run protocol.RunStateUpdate, sub protocol.SubagentState,
) (protocol.RunStateUpdate, time.Time) {
	runBusy := run.Running && run.Kind != protocol.RunCompaction
	runningCount := RunningSubagents(sub)
	subBusy := runningCount > 0 || (sub.PendingCount > 0 && !sub.AutoWakePaused)
	if !runBusy && !subBusy {
		return protocol.RunStateUpdate{}, time.Time{}
	}
	since := prevSince
	if runBusy && !run.Since.IsZero() && (since.IsZero() || run.Since.Before(since)) {
		since = run.Since
	}
	// 仅在首次建立任务计时起点（如冷加载已有运行中子代理）时参考子代理的 StartedAt，
	// 避免新一轮主对话续跑历史子代理时，被子代理为累计耗时回推的 StartedAt 拉前主轮计时。
	if since.IsZero() {
		for _, it := range sub.Items {
			if it.Status == protocol.SubagentRunning && !it.StartedAt.IsZero() &&
				(since.IsZero() || it.StartedAt.Before(since)) {
				since = it.StartedAt
			}
		}
	}
	if since.IsZero() {
		since = time.Now()
	}
	return protocol.RunStateUpdate{
		Running: true,
		Kind:    protocol.RunConversation,
		Since:   since,
	}, since
}
