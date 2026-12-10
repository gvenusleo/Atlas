package gui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	quotaFreshTTL    = 60 * time.Second
	quotaTickPadding = 50 * time.Millisecond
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
	color  ui.Color
}

// contextUsageButton 绘制底栏右端的上下文占用圆环按钮，点击向上弹出上下文与订阅用量浮层。
func (a *App) contextUsageButton(c *ui.Context, t *ui.Theme, ch *chat) {
	hasContext := ch.usage.ContextWindow > 0
	hasQuota := a.supportsQuota(ch)
	if !hasContext && !hasQuota {
		ch.usageOpen = false
		return
	}
	var used float32
	if hasContext {
		used = min(max(float32(ch.usage.Used)/float32(ch.usage.ContextWindow), 0), 1)
	}
	label := "上下文与用量详情"
	if hasContext {
		label = fmt.Sprintf("上下文已用 %.0f%%", used*100)
	}
	btn := ui.ButtonBase(c.Key("usage-btn")).Size(controlHeightSM, controlHeightSM).
		Radius(controlHeightSM / 2).Justify(ui.Center).AlignItems(ui.Center).Label(label)
	switch {
	case ch.usageOpen:
		btn.Background(fillSelected(t))
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() {
		ch.usageOpen = !ch.usageOpen
		if ch.usageOpen && hasQuota {
			a.ensureAgentQuota(ch.agentID)
		}
	})
	ringColor := usageColor(t, used)
	btn.Children(func() {
		ui.Box(c).Size(iconMD, iconMD).Rotate(-90).Draw(func(p *ui.Painter, r ui.Rect) {
			cx, cy, radius := r.X+r.W/2, r.Y+r.H/2, r.W/2-1.5
			p.StrokePath((&ui.Path{}).Circle(cx, cy, radius), 2, usageTrackColor(t))
			if used > 0 {
				p.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Trim(0, used), 2, ringColor)
			}
		})
	})
	if !ch.usageOpen {
		return
	}
	ui.PopoverBase(c.Key("usage-popover"), btn, &ch.usageOpen, func(panel ui.Element) {
		upwardPopupPanel(panel, t).AttachTo(btn, ui.AnchorTopEnd, ui.AnchorBottomEnd).
			Width(usagePopoverW).Margin(space1, 0, space1, 0).Padding(space3).Gap(space3).
			Children(func() {
				a.drawUsagePopover(c, t, ch, hasContext, hasQuota)
			})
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
		a.current.agentID == agentID && a.current.usageOpen
}

func (a *App) drawUsagePopover(
	c *ui.Context, t *ui.Theme, ch *chat, hasContext, hasQuota bool,
) {
	if hasContext {
		drawContextSection(c, t, ch.usage)
	}
	if hasContext && hasQuota {
		ui.Divider(c.Key("usage-sep"))
	}
	if hasQuota {
		a.drawQuotaSection(c, t, ch.agentID)
	}
}

func drawContextSection(c *ui.Context, t *ui.Theme, u protocol.Usage) {
	used := min(max(float32(u.Used)/float32(u.ContextWindow), 0), 1)
	pct := fmt.Sprintf("%.0f%%", used*100)
	summary := fmt.Sprintf("%s / %s", formatTokens(u.Used), formatTokens(u.ContextWindow))

	ui.Column(c.Key("usage-context")).Gap(space2).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space2).Children(func() {
				ui.Text(c, "上下文").FontSize(uiSize).TextColor(t.TextMuted).SingleLine()
				ui.Text(c, pct).FontSize(uiSize).SingleLine()
			})
			ui.Text(c, summary).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		})
		drawContextBar(c, t, u, used)
		if len(u.Segments) > 0 {
			drawContextLegend(c, t, u)
		}
	})
}

func drawContextBar(c *ui.Context, t *ui.Theme, u protocol.Usage, usedRatio float32) {
	segs, total := buildContextBarSegments(t, u, usedRatio)
	ui.Box(c.Key("usage-context-bar")).Height(usageBarHeight).Draw(func(p *ui.Painter, r ui.Rect) {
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
	for _, s := range segs {
		total += s.tokens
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
	for i, s := range segs {
		w := avail * float32(s.tokens) / float32(total)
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

func drawContextLegend(c *ui.Context, t *ui.Theme, u protocol.Usage) {
	free := max(0, u.ContextWindow-u.Used-u.Reserved)
	rows := [3][2]struct {
		label    string
		tokens   int64
		color    ui.Color
		outlined bool
	}{
		{
			{
				label:  "系统提示词",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentSystem),
				color:  contextSegmentColor(t, protocol.ContextSegmentSystem),
			},
			{
				label:  "工具",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentTools),
				color:  contextSegmentColor(t, protocol.ContextSegmentTools),
			},
		},
		{
			{
				label:  "技能",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentSkills),
				color:  contextSegmentColor(t, protocol.ContextSegmentSkills),
			},
			{
				label:  "消息",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentMessages),
				color:  contextSegmentColor(t, protocol.ContextSegmentMessages),
			},
		},
		{
			{
				label:    "剩余",
				tokens:   free,
				color:    surfaceSidebar(t),
				outlined: true,
			},
			{
				label:  "预留",
				tokens: u.Reserved,
				color:  usageReservedColor(t),
			},
		},
	}
	ui.Column(c.Key("usage-legend")).Gap(space2).Padding(space1, 0, 0, 0).Children(func() {
		for _, pair := range rows {
			ui.Row(c).Gap(space5).AlignItems(ui.Center).Children(func() {
				for _, item := range pair {
					drawLegendItem(c, t, item.label, item.tokens, item.color, item.outlined)
				}
			})
		}
	})
}

func drawLegendItem(
	c *ui.Context, t *ui.Theme, label string, tok int64, swatch ui.Color, outlined bool,
) {
	ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space2).Children(func() {
		dot := ui.Box(c).Size(usageSwatchSize, usageSwatchSize).Radius(usageSwatchRadius).
			Background(swatch).Shrink(0)
		if outlined {
			dot.Border(1, borderDefault(t))
		}
		ui.Text(c, label).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().
			Grow(1).MinWidth(0)
		ui.Text(c, formatTokens(tok)).FontSize(captionSize).SingleLine()
	})
}

func segmentTokens(segments []protocol.ContextSegment, kind protocol.ContextSegmentKind) int64 {
	for _, s := range segments {
		if s.Kind == kind {
			return s.Tokens
		}
	}
	return 0
}

func (a *App) drawQuotaSection(c *ui.Context, t *ui.Theme, agentID string) {
	st := a.quotas[agentID]
	initialLoading := st == nil || (st.loading && len(st.groups) == 0)
	initialError := st != nil && !st.loading && st.err != "" && len(st.groups) == 0
	showHeaderAction := !initialLoading && !initialError

	ui.Column(c.Key("usage-quota")).Gap(space3).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			ui.Text(c, "订阅剩余额度").FontSize(uiSize).TextColor(t.TextMuted).SingleLine().
				Grow(1).MinWidth(0)
			if showHeaderAction {
				// 固定 20×20 槽位，避免在刷新按钮与加载环之间切换时引发行高抖动。
				ui.Row(c).Size(actionButton, actionButton).Justify(ui.Center).AlignItems(ui.Center).
					Children(func() {
						if st.loading {
							loading.Ring(c, loading.Options{Size: iconXS, Color: t.TextMuted})
						} else {
							iconButton(c.Key("quota-refresh"), t, rotateCCWIcon, "刷新额度",
								actionButton, func() {
									a.loadAgentQuota(agentID, true)
								})
						}
					})
			}
		})

		switch {
		case initialLoading:
			ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(space1, 0).Children(func() {
				loading.Ring(c, loading.Options{Size: iconSM, Color: t.TextMuted}).Shrink(0)
				ui.Text(c, "正在获取订阅额度…").FontSize(captionSize).TextColor(t.TextMuted)
			})
		case initialError:
			ui.Column(c).Gap(space2).Children(func() {
				ui.Text(c, st.err).FontSize(captionSize).TextColor(t.Danger)
				ui.Row(c).Justify(ui.End).Children(func() {
					uiButton(c.Key("quota-retry"), t, btnSecondary, rotateCCWIcon, "重试",
						false, func() { a.loadAgentQuota(agentID, true) })
				})
			})
		case len(st.groups) == 0:
			ui.Text(c, "暂无可用的订阅额度信息").FontSize(captionSize).TextColor(t.TextMuted)
		default:
			if st.err != "" {
				ui.Text(c, "刷新失败："+st.err).FontSize(captionSize).TextColor(t.Danger)
			}
			now := time.Now()
			if delay := nextQuotaResetTick(st.groups, now); delay > 0 {
				c.After(delay)
			}
			ui.Scroll(c.Key("usage-quota-scroll")).MaxHeight(quotaListMaxHeight).Children(func() {
				ui.Column(c).Gap(space3).Children(func() {
					for i, g := range st.groups {
						drawQuotaGroup(c, t, i, g, now)
					}
				})
			})
		}
	})
}

func drawQuotaGroup(c *ui.Context, t *ui.Theme, idx int, g protocol.QuotaGroup, now time.Time) {
	ui.Column(c.Key("quota-group-" + strconv.Itoa(idx))).Gap(space2).Children(func() {
		if g.Name != "" {
			ui.Text(c, g.Name).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		}
		for j, b := range g.Buckets {
			drawQuotaBucket(c, t, idx, j, b, now)
		}
	})
}

func drawQuotaBucket(
	c *ui.Context, t *ui.Theme, groupIdx, bucketIdx int, b protocol.QuotaBucket, now time.Time,
) {
	remaining := float32(min(max(b.RemainingFraction, 0), 1))
	pct := fmt.Sprintf("%.0f%%", math.Round(float64(remaining)*100))
	resetText := formatQuotaReset(b.ResetAt, remaining, now)
	barColor := quotaColor(t, remaining)
	key := fmt.Sprintf("quota-bucket-%d-%d", groupIdx, bucketIdx)

	ui.Column(c.Key(key)).Gap(space1).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1).Children(func() {
				ui.Text(c, b.Label).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
				ui.Text(c, pct).FontSize(captionSize).SingleLine()
			})
			if resetText != "" {
				ui.Text(c, resetText).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
			}
		})
		ui.Box(c).Height(quotaBarHeight).Draw(func(p *ui.Painter, r ui.Rect) {
			radius := r.H / 2
			p.Fill(r, usageTrackColor(t), radius)
			if remaining <= 0 || r.W <= 0 {
				return
			}
			fillW := max(min(r.W*remaining, r.W), min(r.W, quotaBarHeight))
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, barColor, radius)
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
				return
			}
			cur.groups = resp.Groups
			cur.fetchedAt = resp.FetchedAt
			cur.cachedGen = startGen
			cur.err = ""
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
		parts = append(parts, fmt.Sprintf("%d 小时", hours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%d 分", mins))
	}
	return strings.Join(parts, " ") + "后重置"
}
