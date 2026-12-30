package kit

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// QuotaFreshTTL 是订阅额度缓存未标脏时的有效时长。
const QuotaFreshTTL = 60 * time.Second

// QuotaFetcher 发起一次按需或强制刷新的订阅额度查询。
type QuotaFetcher func(
	ctx context.Context, req protocol.GetAgentQuotaRequest,
) (protocol.GetAgentQuotaResponse, error)

// QuotaState 保存单个外部 Agent 的账号级订阅额度快照与在途请求代次。
type QuotaState struct {
	Pools       []protocol.QuotaPool
	FetchedAt   time.Time
	Loading     bool
	Err         string
	gen         uint64
	cachedGen   uint64
	inFlightGen uint64
	seq         int
}

// QuotaStore 管理全部外部 Agent 的订阅额度缓存与并发去重，供桌面端与移动端共用。
type QuotaStore struct {
	Rev    *ui.Signal[int]
	states map[string]*QuotaState
}

// NewQuotaStore 创建空的订阅额度缓存容器。
func NewQuotaStore() *QuotaStore {
	return &QuotaStore{
		Rev:    ui.NewSignal(0),
		states: make(map[string]*QuotaState),
	}
}

func (q *QuotaStore) bump() {
	if q.Rev != nil {
		q.Rev.Set(q.Rev.Peek() + 1)
	}
}

// State 返回指定 Agent 的当前额度缓存快照；未拉取过时返回 nil。
func (q *QuotaStore) State(agentID string) *QuotaState {
	if q == nil || q.states == nil {
		return nil
	}
	return q.states[agentID]
}

// Clear 清空所有额度缓存，用于移动端切换目标主机或清除配对。
func (q *QuotaStore) Clear() {
	clear(q.states)
	q.bump()
}

// DeleteFunc 按条件清理不再存在的 Agent 缓存条目。
func (q *QuotaStore) DeleteFunc(del func(agentID string) bool) {
	if len(q.states) == 0 {
		return
	}
	maps.DeleteFunc(q.states, func(id string, _ *QuotaState) bool {
		return del(id)
	})
	q.bump()
}

// ResetInFlight 在连接断开或重置时中止在途状态标记，避免界面永久卡在加载态。
func (q *QuotaStore) ResetInFlight() {
	for _, st := range q.states {
		st.Loading = false
		st.seq++
	}
	q.bump()
}

// Ensure 在打开用量视图时按需拉取额度：未标脏且仍在 TTL 内时直接复用缓存。
func (q *QuotaStore) Ensure(
	agentID string, fetch QuotaFetcher, post func(func()), visible func() bool,
) {
	st := q.State(agentID)
	if st != nil && len(st.Pools) > 0 && st.cachedGen == st.gen &&
		time.Since(st.FetchedAt) < QuotaFreshTTL {
		return
	}
	q.Load(agentID, false, fetch, post, visible)
}

// OnAgentReady 在外部 Agent 首次就绪时静默预热；若视图正打开且缓存需更新则立即刷新。
func (q *QuotaStore) OnAgentReady(
	agentID string, fetch QuotaFetcher, post func(func()), visible func() bool,
) {
	st := q.State(agentID)
	if st == nil {
		q.Load(agentID, false, fetch, post, visible)
		return
	}
	if visible != nil && visible() && (st.Err != "" || st.cachedGen != st.gen) {
		q.Load(agentID, false, fetch, post, visible)
	}
}

// Invalidate 仅递增失效代次（不立即发请求），用于断连或鉴权失效时防止复用旧账号快照。
func (q *QuotaStore) Invalidate(agentID string) {
	if agentID == "" {
		return
	}
	if st := q.State(agentID); st != nil {
		st.gen++
	}
}

// MarkDirty 在轮次结束、切号、重连或鉴权完成后递增失效代次；若用量视图正可见则顺带刷新。
func (q *QuotaStore) MarkDirty(
	agentID string, fetch QuotaFetcher, post func(func()), visible func() bool,
) {
	if agentID == "" {
		return
	}
	q.Invalidate(agentID)
	if visible != nil && visible() {
		q.Load(agentID, false, fetch, post, visible)
	}
}

// Load 发起一次额度请求；同一代次已有在途非强制请求时自动去重，返回时若期间又被标脏且可见则补刷。
func (q *QuotaStore) Load(
	agentID string, refresh bool, fetch QuotaFetcher, post func(func()), visible func() bool,
) {
	if agentID == "" || fetch == nil || post == nil {
		return
	}
	if q.states == nil {
		q.states = make(map[string]*QuotaState)
	}
	st := q.states[agentID]
	if st == nil {
		st = &QuotaState{}
		q.states[agentID] = st
	}
	if st.Loading && !refresh && st.inFlightGen == st.gen {
		return
	}
	if refresh {
		st.gen++
	}
	st.Loading = true
	st.Err = ""
	st.seq++
	st.inFlightGen = st.gen
	q.bump()

	seq, startGen := st.seq, st.gen
	go func() {
		resp, err := fetch(context.Background(), protocol.GetAgentQuotaRequest{
			AgentID: agentID,
			Refresh: refresh,
		})
		post(func() {
			cur := q.states[agentID]
			if cur != st || cur.seq != seq {
				return
			}
			cur.Loading = false
			if err != nil {
				cur.Err = err.Error()
				q.bump()
				return
			}
			cur.Pools = resp.Pools
			cur.FetchedAt = resp.FetchedAt
			cur.cachedGen = startGen
			cur.Err = ""
			q.bump()
			if cur.gen != startGen && visible != nil && visible() {
				q.Load(agentID, false, fetch, post, visible)
			}
		})
	}()
}

// QuotaSectionOptions 配置跨端共享的订阅额度渲染区样式与交互回调。
type QuotaSectionOptions struct {
	Store           *QuotaStore
	AgentID         string
	Title           func() string
	ThemeCfg        *ui.Signal[ThemeConfig]
	OnRefresh       func()
	HeaderFont      float32
	CaptionFont     float32
	SectionGap      float32
	GroupGap        float32
	ActionSlotSize  float32
	ActionIconSize  float32
	LoadingIconSize float32
	ScrollMaxHeight float32 // >0 时在固定高度滚动容器中渲染多分组（桌面浮层）
	RenderRetry     func(onClick func())
}

type quotaViewMode uint8

const (
	quotaModeLoading quotaViewMode = iota
	quotaModeError
	quotaModeEmpty
	quotaModeReady
)

// QuotaSection 渲染外部 Agent 的订阅剩余额度区块（标题、固定刷新槽、加载/报错/空态与倒计时分组）。
func QuotaSection(opts QuotaSectionOptions) {
	c := ui.Current()
	tick := ui.NewSignal(0)
	poolsMemo := ui.NewMemoFunc(func() []protocol.QuotaPool {
		opts.Store.Rev.Get()
		st := opts.Store.State(opts.AgentID)
		if st == nil {
			return nil
		}
		return visibleQuotaPools(st.Pools)
	}, func(_, _ []protocol.QuotaPool) bool { return false })

	ui.Effect(func() {
		tick.Get()
		pools := poolsMemo.Get()
		if len(pools) == 0 {
			return
		}
		delay := NextQuotaResetTick(pools, time.Now())
		if delay <= 0 {
			return
		}
		cancel := c.After(delay, func() { tick.Set(tick.Peek() + 1) })
		ui.OnCleanup(cancel)
	})

	modeFn := func() quotaViewMode {
		opts.Store.Rev.Get()
		st := opts.Store.State(opts.AgentID)
		pools := poolsMemo.Get()
		switch {
		case st == nil || (st.Loading && len(pools) == 0):
			return quotaModeLoading
		case !st.Loading && st.Err != "" && len(pools) == 0:
			return quotaModeError
		case len(pools) == 0:
			return quotaModeEmpty
		default:
			return quotaModeReady
		}
	}

	sectionGap := cmp.Or(opts.SectionGap, float32(Space2))
	ui.Column().Key("usage-quota").Style(s.Width(s.Fill), s.Gap(sectionGap)).Children(func() {
		quotaHeaderRow(opts, modeFn)
		quotaBody(opts, modeFn, poolsMemo, tick)
	})
}

func quotaHeaderRow(opts QuotaSectionOptions, modeFn func() quotaViewMode) {
	showAction := func() bool {
		m := modeFn()
		return m != quotaModeLoading && m != quotaModeError
	}
	isLoading := func() bool {
		opts.Store.Rev.Get()
		st := opts.Store.State(opts.AgentID)
		return st != nil && st.Loading
	}
	slotSize := cmp.Or(opts.ActionSlotSize, float32(ControlHeightSM))
	iconSize := cmp.Or(opts.ActionIconSize, float32(IconSM))

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(Space2)).Children(func() {
		ui.Text(opts.Title).Style(
			s.FontSize(opts.HeaderFont), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		ui.Show(showAction, func() {
			ui.Row().Style(
				s.Width(slotSize), s.Height(slotSize),
				s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Show(isLoading, func() {
					loading.Ring(loading.Options{Size: iconSize, Color: s.Palette.TextMuted})
				}, func() {
					ui.ButtonBase().Label("刷新额度").Tooltip("刷新额度").
						OnClick(opts.OnRefresh).
						Style(
							s.Width(slotSize), s.Height(slotSize), s.Radius(RadiusSM),
							s.Align(s.Center), s.Justify(s.Center),
							s.Hover(s.Background(TokenFillHover)),
							s.Pressed(s.Background(TokenFillPressed)),
						).Children(func() {
						ui.Icon(RotateCCWIcon).Style(
							s.FontSize(iconSize), s.TextColor(s.Palette.TextMuted),
						)
					})
				})
			})
		})
	})
}

func quotaBody(
	opts QuotaSectionOptions, modeFn func() quotaViewMode,
	poolsMemo *ui.Memo[[]protocol.QuotaPool], tick *ui.Signal[int],
) {
	loadIcon := cmp.Or(opts.LoadingIconSize, float32(IconSM))
	ui.DynamicOn(modeFn, func(m quotaViewMode) {
		switch m {
		case quotaModeLoading:
			ui.Row().Style(s.Align(s.Center), s.Gap(Space2), s.Padding(Space1, 0)).Children(func() {
				loading.Ring(loading.Options{Size: loadIcon, Color: s.Palette.TextMuted}).
					Style(s.NoShrink(true))
				ui.Text("正在获取订阅额度…").Style(
					s.FontSize(opts.CaptionFont), s.TextColor(s.Palette.TextMuted),
				)
			})
		case quotaModeError:
			quotaErrorBlock(opts)
		case quotaModeEmpty:
			ui.Text("暂无可用的订阅额度信息").Style(
				s.FontSize(opts.CaptionFont), s.TextColor(s.Palette.TextMuted),
			)
		default:
			quotaReadyBlock(opts, poolsMemo, tick)
		}
	})
}

func quotaErrorBlock(opts QuotaSectionOptions) {
	ui.Column().Style(s.Gap(Space2)).Children(func() {
		ui.Text(func() string {
			opts.Store.Rev.Get()
			if st := opts.Store.State(opts.AgentID); st != nil {
				return st.Err
			}
			return ""
		}).Style(s.FontSize(opts.CaptionFont), s.TextColor(s.Palette.Danger))
		if opts.RenderRetry != nil {
			opts.RenderRetry(opts.OnRefresh)
		} else {
			ui.Button("重试").OnClick(opts.OnRefresh)
		}
	})
}

func quotaReadyBlock(
	opts QuotaSectionOptions, poolsMemo *ui.Memo[[]protocol.QuotaPool], tick *ui.Signal[int],
) {
	ui.Show(func() bool {
		opts.Store.Rev.Get()
		st := opts.Store.State(opts.AgentID)
		return st != nil && st.Err != ""
	}, func() {
		ui.Text(func() string {
			opts.Store.Rev.Get()
			if st := opts.Store.State(opts.AgentID); st != nil && st.Err != "" {
				return "刷新失败：" + st.Err
			}
			return ""
		}).Style(s.FontSize(opts.CaptionFont), s.TextColor(s.Palette.Danger))
	})

	poolIndices := ui.NewMemoFunc(func() []int {
		pools := poolsMemo.Get()
		out := make([]int, len(pools))
		for i := range pools {
			out[i] = i
		}
		return out
	}, func(a, b []int) bool { return len(a) == len(b) })

	list := func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(cmp.Or(opts.GroupGap, float32(Space3)))).
			Children(func() {
				ui.For(poolIndices, func(i int) int { return i }, func(i int) {
					drawQuotaPool(opts, poolsMemo, i, tick)
				})
			})
	}
	if opts.ScrollMaxHeight > 0 {
		ui.ScrollView().Key("usage-quota-scroll").
			Style(s.MaxHeight(opts.ScrollMaxHeight)).Children(list)
		return
	}
	list()
}

func drawQuotaPool(
	opts QuotaSectionOptions, poolsMemo *ui.Memo[[]protocol.QuotaPool],
	idx int, tick *ui.Signal[int],
) {
	poolFn := func() protocol.QuotaPool {
		if pools := poolsMemo.Get(); idx < len(pools) {
			return pools[idx]
		}
		return protocol.QuotaPool{}
	}
	meterIndices := ui.NewMemoFunc(func() []int {
		p := poolFn()
		out := make([]int, len(p.Meters))
		for j := range p.Meters {
			out[j] = j
		}
		return out
	}, func(a, b []int) bool { return len(a) == len(b) })

	ui.Column().Key("quota-pool-"+strconv.Itoa(idx)).
		Style(s.Width(s.Fill), s.Gap(Space2)).Children(func() {
		ui.Show(func() bool { return quotaPoolTitle(poolsMemo.Get(), idx) != "" }, func() {
			ui.Text(func() string { return quotaPoolTitle(poolsMemo.Get(), idx) }).Style(
				s.FontSize(opts.CaptionFont), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true),
			)
		})
		ui.For(meterIndices, func(j int) int { return j }, func(j int) {
			drawQuotaMeter(opts, poolsMemo, idx, j, tick)
		})
		ui.Show(func() bool {
			p := poolFn()
			return len(p.Meters) == 0 && poolStateText(p.State) != ""
		}, func() {
			ui.Text(func() string { return poolStateText(poolFn().State) }).Style(
				s.FontSize(opts.CaptionFont),
				s.TextColor(func() s.Color {
					if poolFn().State == protocol.QuotaPoolExhausted {
						return s.Palette.Danger
					}
					return s.Palette.TextMuted
				}),
				s.SingleLine(true),
			)
		})
	})
}

func drawQuotaMeter(
	opts QuotaSectionOptions, poolsMemo *ui.Memo[[]protocol.QuotaPool],
	poolIdx, meterIdx int, tick *ui.Signal[int],
) {
	peekMeter := func() protocol.QuotaMeter {
		pools := poolsMemo.Peek()
		if poolIdx < len(pools) && meterIdx < len(pools[poolIdx].Meters) {
			return pools[poolIdx].Meters[meterIdx]
		}
		return protocol.QuotaMeter{}
	}
	meterFn := func() protocol.QuotaMeter {
		pools := poolsMemo.Get()
		if poolIdx < len(pools) && meterIdx < len(pools[poolIdx].Meters) {
			return pools[poolIdx].Meters[meterIdx]
		}
		return protocol.QuotaMeter{}
	}
	hasRatioFn := func() bool {
		_, ok := quotaMeterRemaining(meterFn())
		return ok
	}
	key := fmt.Sprintf("quota-meter-%d-%d", poolIdx, meterIdx)

	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(Space1)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(Space2)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(Space1)).
				Children(func() {
					ui.Text(func() string { return quotaMeterLabel(meterFn()) }).Style(
						s.FontSize(opts.CaptionFont), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
					)
					drawQuotaMeterValue(opts.CaptionFont, meterFn, hasRatioFn)
				})
			resetText := func() string {
				tick.Get()
				m := meterFn()
				if rem, ok := quotaMeterRemaining(m); ok {
					return FormatQuotaReset(m.ResetsAt, float32(rem), time.Now())
				}
				if m.ResetsAt.IsZero() {
					return ""
				}
				return FormatQuotaReset(m.ResetsAt, 0, time.Now())
			}
			ui.Show(func() bool { return resetText() != "" }, func() {
				ui.Text(resetText).Style(
					s.FontSize(opts.CaptionFont), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoShrink(true),
				)
			})
		})
		ui.Show(hasRatioFn, func() {
			QuotaProgressBar(func() { opts.Store.Rev.Get() }, func() float32 {
				rem, _ := quotaMeterRemaining(peekMeter())
				return float32(rem)
			}, opts.ThemeCfg)
		})
	})
}

func drawQuotaMeterValue(
	captionFont float32, meterFn func() protocol.QuotaMeter, hasRatioFn func() bool,
) {
	ui.Show(hasRatioFn, func() {
		ui.Text(func() string {
			rem, _ := quotaMeterRemaining(meterFn())
			return fmt.Sprintf("%.0f%%", math.Round(rem*100))
		}).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
			s.FontSize(captionFont), s.SingleLine(true), s.NoShrink(true),
		)
		ui.Show(func() bool { return formatQuotaLimitDetail(meterFn()) != "" }, func() {
			ui.Text(func() string { return formatQuotaLimitDetail(meterFn()) }).Style(
				s.FontSize(captionFont), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoShrink(true),
			)
		})
	}, func() {
		ui.Text(func() string { return formatQuotaBalance(meterFn()) }).
			ContentTransition(ui.ContentTransition{Numeric: true}).Style(
			s.FontSize(captionFont),
			s.TextColor(func() s.Color {
				switch meterFn().Status {
				case protocol.QuotaMeterExceeded:
					return s.Palette.Danger
				case protocol.QuotaMeterWarning:
					return s.Palette.Warning
				default:
					return s.Palette.Text
				}
			}),
			s.SingleLine(true), s.NoShrink(true),
		)
	})
}
