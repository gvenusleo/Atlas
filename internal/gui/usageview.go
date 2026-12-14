package gui

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	quotaFreshTTL    = 60 * time.Second
	quotaTickPadding = 50 * time.Millisecond
)

var usageBtnStyle = s.Of(
	s.Width(controlHeightSM), s.Height(controlHeightSM),
	s.Radius(controlHeightSM/2), s.Justify(s.Center), s.Align(s.Center),
	s.Hover(s.Background(tokenFillHover)),
	s.Pressed(s.Background(tokenFillPressed)),
)

type agentQuotaState struct {
	groups      []protocol.QuotaGroup
	fetchedAt   time.Time
	loading     bool
	gen         uint64
	cachedGen   uint64
	inFlightGen uint64
	err         string
	seq         int
}

type barSegment struct {
	tokens int64
	color  s.Color
}

// contextUsageButton 绘制底栏右端的上下文占用圆环按钮，点击向上弹出上下文与订阅用量浮层。
func (a *App) contextUsageButton(ch *chat) {
	hasContext := func() bool {
		ch.stateRev.Get()
		return ch.usage.ContextWindow > 0
	}
	hasQuota := func() bool {
		ch.stateRev.Get()
		a.agentsRev.Get()
		return a.supportsQuota(ch)
	}
	show := func() bool { return hasContext() || hasQuota() }
	ui.Watch(show, func(v, _ bool) {
		if !v && ch.usageOpen.Peek() {
			ch.usageOpen.Set(false)
		}
	})
	ui.Show(show, func() {
		usedRatio := func() float32 {
			ch.stateRev.Get()
			if ch.usage.ContextWindow <= 0 {
				return 0
			}
			return min(max(float32(ch.usage.Used)/float32(ch.usage.ContextWindow), 0), 1)
		}
		label := func() string {
			if hasContext() {
				return fmt.Sprintf("上下文已用 %.0f%%", usedRatio()*100)
			}
			return "上下文与用量详情"
		}
		btn := ui.ButtonBase().Key("usage-btn").Style(usageBtnStyle).
			Style(s.When(ch.usageOpen, selectedFillStyle)).
			Label(label).
			OnClick(func() {
				next := !ch.usageOpen.Peek()
				ch.usageOpen.Set(next)
				if next && a.supportsQuota(ch) {
					a.ensureAgentQuota(ch.agentID)
				}
			})
		btn.Children(func() {
			ring := ui.Box().Style(s.Width(iconMD), s.Height(iconMD), s.Rotate(-90))
			ring.Draw(func(p *ui.Painter, r ui.Rect) {
				t := p.Theme()
				var used float32
				if ch.usage.ContextWindow > 0 {
					used = min(max(float32(ch.usage.Used)/float32(ch.usage.ContextWindow), 0), 1)
				}
				cx, cy, radius := r.X+r.W/2, r.Y+r.H/2, r.W/2-1.5
				p.StrokePath((&ui.Path{}).Circle(cx, cy, radius), 2, usageTrackColor(t))
				if used > 0 {
					p.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Trim(0, used), 2, usageColor(t, used))
				}
			})
			ui.Effect(func() {
				usedRatio()
				a.themeCfg.Get()
				ring.Repaint()
			})
		})
		ui.PopoverBase(btn, ch.usageOpen, func(panel ui.Element) {
			upwardPopupPanel(panel).Style(
				s.Width(usagePopoverW),
				s.Padding(space3), s.Gap(space3),
			).Children(func() {
				a.drawUsagePopover(ch, hasContext, hasQuota)
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: space2})
	})
}

func (a *App) supportsQuota(ch *chat) bool {
	if ch.agentID == "" {
		return false
	}
	if a.agentsLoaded {
		return a.agentSupportsQuota(ch.agentID)
	}
	return ch.caps.Quota
}

func (a *App) agentSupportsQuota(agentID string) bool {
	if agentID == "" {
		return false
	}
	ag, ok := a.agentInfo(agentID)
	return ok && ag.Capabilities.Quota
}

func (a *App) isQuotaPopoverVisible(agentID string) bool {
	return !a.showTasks && a.current != nil &&
		a.current.agentID == agentID && peekSig(a.current.usageOpen)
}

func (a *App) drawUsagePopover(ch *chat, hasContext, hasQuota func() bool) {
	ui.Show(hasContext, func() {
		drawContextSection(a, ch)
	})
	ui.Show(func() bool { return hasContext() && hasQuota() }, func() {
		ui.Divider().Key("usage-sep")
	})
	ui.Show(hasQuota, func() {
		a.drawQuotaSection(ch.agentID)
	})
}

func drawContextSection(a *App, ch *chat) {
	usageFn := func() protocol.Usage {
		ch.stateRev.Get()
		return ch.usage
	}
	ui.Column().Key("usage-context").Style(s.Gap(space2)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space2)).Children(func() {
				ui.Text("上下文").Style(
					s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
				ui.Text(func() string {
					u := usageFn()
					if u.ContextWindow <= 0 {
						return "0%"
					}
					used := min(max(float32(u.Used)/float32(u.ContextWindow), 0), 1)
					return fmt.Sprintf("%.0f%%", used*100)
				}).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
					s.FontSize(uiSize), s.SingleLine(true),
				)
			})
			ui.Text(func() string {
				u := usageFn()
				return fmt.Sprintf("%s / %s", formatTokens(u.Used), formatTokens(u.ContextWindow))
			}).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
		drawContextBar(a, ch)
		ui.Dynamic(func() {
			if u := usageFn(); len(u.Segments) > 0 {
				drawContextLegend(u)
			}
		})
	})
}

func drawContextBar(a *App, ch *chat) {
	bar := ui.Box().Key("usage-context-bar").Style(s.Height(usageBarHeight))
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		t := p.Theme()
		u := ch.usage
		var usedRatio float32
		if u.ContextWindow > 0 {
			usedRatio = min(max(float32(u.Used)/float32(u.ContextWindow), 0), 1)
		}
		segs, total := buildContextBarSegments(t, u, usedRatio)
		if r.W <= 0 || len(segs) == 0 || total <= 0 {
			p.Fill(r, usageTrackColor(t), usageBarRadius)
			return
		}
		widths := allocateBarWidths(r.W, segs, total)
		x := r.X
		for i, seg := range segs {
			if widths[i] <= 0 {
				continue
			}
			p.Fill(ui.Rect{X: x, Y: r.Y, W: widths[i], H: r.H}, seg.color, usageBarRadius)
			x += widths[i] + usageSegmentGap
		}
	})
	ui.Effect(func() {
		ch.stateRev.Get()
		a.themeCfg.Get()
		bar.Repaint()
	})
}

func buildContextBarSegments(
	t *ui.Theme, u protocol.Usage, usedRatio float32,
) ([]barSegment, int64) {
	var segs []barSegment
	if len(u.Segments) > 0 {
		for _, kind := range [...]protocol.ContextSegmentKind{
			protocol.ContextSegmentSystem,
			protocol.ContextSegmentSkills,
			protocol.ContextSegmentTools,
			protocol.ContextSegmentMessages,
		} {
			if tok := segmentTokens(u.Segments, kind); tok > 0 {
				segs = append(segs, barSegment{tokens: tok, color: contextSegmentColor(t, kind)})
			}
		}
		if free := max(0, u.ContextWindow-u.Used-u.Reserved); free > 0 {
			segs = append(segs, barSegment{tokens: free, color: usageTrackColor(t)})
		}
		if u.Reserved > 0 {
			segs = append(segs, barSegment{tokens: u.Reserved, color: usageReservedColor(t)})
		}
	} else {
		if u.Used > 0 {
			segs = append(segs, barSegment{tokens: u.Used, color: usageColor(t, usedRatio)})
		}
		if free := max(0, u.ContextWindow-u.Used); free > 0 {
			segs = append(segs, barSegment{tokens: free, color: usageTrackColor(t)})
		}
	}
	var total int64
	for _, seg := range segs {
		total += seg.tokens
	}
	return segs, total
}

// allocateBarWidths 按占比分配各段宽度，为极小非零段保留最小可见宽度且保证总和不超出容器宽度。
func allocateBarWidths(totalW float32, segs []barSegment, total int64) []float32 {
	n := len(segs)
	widths := make([]float32, n)
	avail := totalW - float32(n-1)*usageSegmentGap
	if avail <= 0 {
		return widths
	}
	minW := min(float32(usageSegmentMinW), avail/float32(n))
	var deficit, flex float32
	for i, seg := range segs {
		w := avail * float32(seg.tokens) / float32(total)
		if w < minW {
			deficit += minW - w
			widths[i] = minW
		} else {
			widths[i] = w
			flex += w - minW
		}
	}
	if deficit > 0 && flex > 0 {
		scale := max(0, (flex-deficit)/flex)
		for i, w := range widths {
			if w > minW {
				widths[i] = minW + (w-minW)*scale
			}
		}
	}
	return widths
}

func drawContextLegend(u protocol.Usage) {
	c := ui.Current()
	free := max(0, u.ContextWindow-u.Used-u.Reserved)
	type legendEntry struct {
		label    string
		tokens   int64
		color    func(*ui.Theme) s.Color
		outlined bool
	}
	rows := [3][2]legendEntry{
		{
			{
				label:  "系统",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentSystem),
				color:  func(t *ui.Theme) s.Color { return contextSegmentColor(t, protocol.ContextSegmentSystem) },
			},
			{
				label:  "工具",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentTools),
				color:  func(t *ui.Theme) s.Color { return contextSegmentColor(t, protocol.ContextSegmentTools) },
			},
		},
		{
			{
				label:  "技能",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentSkills),
				color:  func(t *ui.Theme) s.Color { return contextSegmentColor(t, protocol.ContextSegmentSkills) },
			},
			{
				label:  "消息",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentMessages),
				color:  func(t *ui.Theme) s.Color { return contextSegmentColor(t, protocol.ContextSegmentMessages) },
			},
		},
		{
			{
				label:    "剩余",
				tokens:   free,
				color:    surfaceSidebar,
				outlined: true,
			},
			{
				label:  "预留",
				tokens: u.Reserved,
				color:  usageReservedColor,
			},
		},
	}
	ui.Column().Key("usage-legend").Style(s.Gap(space2), s.Padding(space1, 0, 0, 0)).Children(func() {
		for _, pair := range rows {
			ui.Row().Style(s.Gap(space5), s.Align(s.Center)).Children(func() {
				for _, item := range pair {
					it := item
					ui.Row().Style(
						s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space2),
					).Children(func() {
						dot := ui.Box().Style(
							s.Width(usageSwatchSize), s.Height(usageSwatchSize),
							s.Radius(usageSwatchRadius), s.NoShrink(true),
							s.Background(func() s.Color { return it.color(c.Theme()) }),
						)
						if it.outlined {
							dot.Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border))
						}
						ui.Text(it.label).Style(
							s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						)
						ui.Text(formatTokens(it.tokens)).Style(
							s.FontSize(captionSize), s.SingleLine(true),
						)
					})
				}
			})
		}
	})
}

func segmentTokens(segments []protocol.ContextSegment, kind protocol.ContextSegmentKind) int64 {
	for _, seg := range segments {
		if seg.Kind == kind {
			return seg.Tokens
		}
	}
	return 0
}

func (a *App) drawQuotaSection(agentID string) {
	c := ui.Current()
	tick := ui.NewSignal(0)
	ui.Effect(func() {
		a.quotaRev.Get()
		tick.Get()
		st := a.quotas[agentID]
		if st == nil || len(st.groups) == 0 {
			return
		}
		delay := nextQuotaResetTick(st.groups, time.Now())
		if delay <= 0 {
			return
		}
		cancel := c.After(delay, func() { tick.Set(tick.Peek() + 1) })
		ui.OnCleanup(cancel)
	})

	type quotaMode uint8
	const (
		quotaLoading quotaMode = iota
		quotaError
		quotaEmpty
		quotaReady
	)
	modeFn := func() quotaMode {
		a.quotaRev.Get()
		st := a.quotas[agentID]
		switch {
		case st == nil || (st.loading && len(st.groups) == 0):
			return quotaLoading
		case !st.loading && st.err != "" && len(st.groups) == 0:
			return quotaError
		case len(st.groups) == 0:
			return quotaEmpty
		default:
			return quotaReady
		}
	}
	showHeaderAction := func() bool {
		m := modeFn()
		return m != quotaLoading && m != quotaError
	}

	titleFn := func() string {
		a.agentsRev.Get()
		ag, _ := a.agentInfo(agentID)
		return cmp.Or(ag.Subscription, "订阅剩余额度")
	}

	ui.Column().Key("usage-quota").Style(s.Gap(space2)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			ui.Text(titleFn).Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Show(showHeaderAction, func() {
				// 固定 20×20 槽位，避免在刷新按钮与加载环之间切换时引发行高抖动。
				ui.Row().Style(
					s.Width(actionButton), s.Height(actionButton),
					s.Justify(s.Center), s.Align(s.Center),
				).Children(func() {
					isLoading := func() bool {
						a.quotaRev.Get()
						st := a.quotas[agentID]
						return st != nil && st.loading
					}
					ui.Show(isLoading, func() {
						loading.Ring(loading.Options{Size: iconXS, Color: s.Palette.TextMuted})
					}, func() {
						iconButton(rotateCCWIcon, "刷新额度", actionButton, func() {
							a.loadAgentQuota(agentID, true)
						})
					})
				})
			})
		})

		ui.DynamicOn(modeFn, func(m quotaMode) {
			switch m {
			case quotaLoading:
				ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.Padding(space1, 0)).Children(func() {
					loading.Ring(loading.Options{Size: iconSM, Color: s.Palette.TextMuted}).
						Style(s.NoShrink(true))
					ui.Text("正在获取订阅额度…").Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
					)
				})
			case quotaError:
				ui.Column().Style(s.Gap(space2)).Children(func() {
					ui.Text(func() string {
						a.quotaRev.Get()
						if st := a.quotas[agentID]; st != nil {
							return st.err
						}
						return ""
					}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
					ui.Row().Style(s.Justify(s.End)).Children(func() {
						uiButton(btnSecondary, rotateCCWIcon, "重试", false, func() {
							a.loadAgentQuota(agentID, true)
						})
					})
				})
			case quotaEmpty:
				ui.Text("暂无可用的订阅额度信息").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				)
			case quotaReady:
				ui.Show(func() bool {
					a.quotaRev.Get()
					st := a.quotas[agentID]
					return st != nil && st.err != ""
				}, func() {
					ui.Text(func() string {
						a.quotaRev.Get()
						if st := a.quotas[agentID]; st != nil && st.err != "" {
							return "刷新失败：" + st.err
						}
						return ""
					}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
				})
				groupIndices := ui.NewMemoFunc(func() []int {
					a.quotaRev.Get()
					st := a.quotas[agentID]
					if st == nil {
						return nil
					}
					out := make([]int, len(st.groups))
					for i := range st.groups {
						out[i] = i
					}
					return out
				}, func(a, b []int) bool { return len(a) == len(b) })
				ui.ScrollView().Key("usage-quota-scroll").Style(s.MaxHeight(quotaListMaxHeight)).
					Children(func() {
						ui.Column().Style(s.Gap(space3)).Children(func() {
							ui.For(groupIndices, func(i int) int { return i }, func(i int) {
								a.drawQuotaGroup(agentID, i, tick)
							})
						})
					})
			}
		})
	})
}

func (a *App) drawQuotaGroup(agentID string, idx int, tick *ui.Signal[int]) {
	groupFn := func() protocol.QuotaGroup {
		a.quotaRev.Get()
		if st := a.quotas[agentID]; st != nil && idx < len(st.groups) {
			return st.groups[idx]
		}
		return protocol.QuotaGroup{}
	}
	bucketIndices := ui.NewMemoFunc(func() []int {
		g := groupFn()
		out := make([]int, len(g.Buckets))
		for j := range g.Buckets {
			out[j] = j
		}
		return out
	}, func(a, b []int) bool { return len(a) == len(b) })

	ui.Column().Key("quota-group-" + strconv.Itoa(idx)).Style(s.Gap(space2)).Children(func() {
		ui.Show(func() bool { return groupFn().Name != "" }, func() {
			ui.Text(func() string { return groupFn().Name }).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
		ui.For(bucketIndices, func(j int) int { return j }, func(j int) {
			a.drawQuotaBucket(agentID, idx, j, tick)
		})
	})
}

func (a *App) drawQuotaBucket(agentID string, groupIdx, bucketIdx int, tick *ui.Signal[int]) {
	bucketFn := func() protocol.QuotaBucket {
		a.quotaRev.Get()
		if st := a.quotas[agentID]; st != nil && groupIdx < len(st.groups) &&
			bucketIdx < len(st.groups[groupIdx].Buckets) {
			return st.groups[groupIdx].Buckets[bucketIdx]
		}
		return protocol.QuotaBucket{}
	}
	remainingFn := func() float32 {
		return float32(min(max(bucketFn().RemainingFraction, 0), 1))
	}
	key := fmt.Sprintf("quota-bucket-%d-%d", groupIdx, bucketIdx)

	ui.Column().Key(key).Style(s.Gap(space1)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1)).Children(func() {
				ui.Text(func() string { return bucketFn().Label }).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
				ui.Text(func() string {
					return fmt.Sprintf("%.0f%%", math.Round(float64(remainingFn())*100))
				}).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
					s.FontSize(captionSize), s.SingleLine(true),
				)
			})
			resetText := func() string {
				tick.Get()
				b := bucketFn()
				return formatQuotaReset(b.ResetAt, float32(min(max(b.RemainingFraction, 0), 1)), time.Now())
			}
			ui.Show(func() bool { return resetText() != "" }, func() {
				ui.Text(resetText).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
		})
		bar := ui.Box().Style(s.Height(quotaBarHeight))
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			t := p.Theme()
			var remaining float32
			if st := a.quotas[agentID]; st != nil && groupIdx < len(st.groups) &&
				bucketIdx < len(st.groups[groupIdx].Buckets) {
				remaining = float32(min(max(st.groups[groupIdx].Buckets[bucketIdx].RemainingFraction, 0), 1))
			}
			radius := r.H / 2
			p.Fill(r, usageTrackColor(t), radius)
			if remaining <= 0 || r.W <= 0 {
				return
			}
			fillW := max(min(r.W*remaining, r.W), min(r.W, quotaBarHeight))
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, quotaColor(t, remaining), radius)
		})
		ui.Effect(func() {
			a.quotaRev.Get()
			a.themeCfg.Get()
			bar.Repaint()
		})
	})
}

// ensureAgentQuota 在打开浮层时按需拉取额度：未标脏且仍在 TTL 内时直接复用缓存，避免闪烁。
func (a *App) ensureAgentQuota(agentID string) {
	st := a.quotas[agentID]
	if st != nil && len(st.groups) > 0 && st.cachedGen == st.gen &&
		time.Since(st.fetchedAt) < quotaFreshTTL {
		return
	}
	a.loadAgentQuota(agentID, false)
}

// onAgentReadyForQuota 在支持额度的外部 Agent 就绪时静默预热首次数据；
// 若当前正打开该 Agent 的用量浮层且缓存需更新，则立即刷新。
func (a *App) onAgentReadyForQuota(agentID string) {
	if !a.agentSupportsQuota(agentID) {
		return
	}
	st := a.quotas[agentID]
	if st == nil {
		a.loadAgentQuota(agentID, false)
		return
	}
	if a.isQuotaPopoverVisible(agentID) && (st.err != "" || st.cachedGen != st.gen) {
		a.loadAgentQuota(agentID, false)
	}
}

// markAgentQuotaDirty 在轮次结束、重连或鉴权完成后递增失效代次；若浮层正开则顺带刷新。
func (a *App) markAgentQuotaDirty(agentID string) {
	if !a.agentSupportsQuota(agentID) {
		return
	}
	if st := a.quotas[agentID]; st != nil {
		st.gen++
	}
	if a.isQuotaPopoverVisible(agentID) {
		a.loadAgentQuota(agentID, false)
	}
}

func (a *App) loadAgentQuota(agentID string, refresh bool) {
	if agentID == "" || a.service == nil || a.win == nil {
		return
	}
	if a.quotas == nil {
		a.quotas = make(map[string]*agentQuotaState)
	}
	st := a.quotas[agentID]
	if st == nil {
		st = &agentQuotaState{}
		a.quotas[agentID] = st
	}
	if st.loading && !refresh && st.inFlightGen == st.gen {
		return
	}
	if refresh {
		st.gen++
	}
	st.loading = true
	st.err = ""
	st.seq++
	st.inFlightGen = st.gen
	a.bumpQuota()
	seq, startGen := st.seq, st.gen
	svc, win := a.service, a.win
	go func() {
		resp, err := svc.GetAgentQuota(context.Background(), protocol.GetAgentQuotaRequest{
			AgentID: agentID,
			Refresh: refresh,
		})
		win.Update(func() {
			cur := a.quotas[agentID]
			if cur != st || cur.seq != seq {
				return
			}
			cur.loading = false
			if err != nil {
				cur.err = err.Error()
				a.bumpQuota()
				return
			}
			cur.groups = resp.Groups
			cur.fetchedAt = resp.FetchedAt
			cur.cachedGen = startGen
			cur.err = ""
			a.bumpQuota()
			if cur.gen != startGen && a.isQuotaPopoverVisible(agentID) {
				a.loadAgentQuota(agentID, false)
			}
		})
	}()
}

// nextQuotaResetTick 返回全部额度桶下一次倒计时文本变化的最短等待时间。
func nextQuotaResetTick(groups []protocol.QuotaGroup, now time.Time) time.Duration {
	var minWait time.Duration
	for _, g := range groups {
		for _, b := range g.Buckets {
			if b.ResetAt.IsZero() {
				continue
			}
			diff := b.ResetAt.Sub(now)
			if diff <= 0 {
				continue
			}
			wait := diff % time.Minute
			if wait == 0 {
				wait = time.Minute
			}
			wait += quotaTickPadding
			if minWait == 0 || wait < minWait {
				minWait = wait
			}
		}
	}
	return minWait
}

func formatTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + "M"
	case n >= 1000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e3), ".0") + "k"
	}
	return strconv.FormatInt(n, 10)
}

func formatQuotaReset(resetAt time.Time, remaining float32, now time.Time) string {
	if resetAt.IsZero() {
		if remaining >= 0.999 {
			return "未开始计窗"
		}
		return ""
	}
	diff := resetAt.Sub(now)
	if diff <= 0 {
		return "即将重置"
	}
	totalMins := max(int(math.Ceil(diff.Minutes())), 1)
	days := totalMins / (24 * 60)
	hours := (totalMins % (24 * 60)) / 60
	mins := totalMins % 60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d 天", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d 时", hours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%d 分", mins))
	}
	return strings.Join(parts, " ")
}
