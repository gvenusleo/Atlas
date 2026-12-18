package kit

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const quotaTickPadding = 50 * time.Millisecond

type barSegment struct {
	tokens int64
	color  s.Color
}

// UsageRatio 计算上下文已用占比并钳制到 [0, 1]。
func UsageRatio(u protocol.Usage) float32 {
	if u.ContextWindow <= 0 {
		return 0
	}
	return min(max(float32(u.Used)/float32(u.ContextWindow), 0), 1)
}

// UsageRing 绘制输入区底栏的上下文占用圆环，在用量或主题变化时自动重绘。
func UsageRing(
	size float32, watch func(), peekUsage func() protocol.Usage, themeCfg *ui.Signal[ThemeConfig],
) {
	ring := ui.Box().Style(s.Width(size), s.Height(size), s.Rotate(-90))
	ring.Draw(func(p *ui.Painter, r ui.Rect) {
		used := UsageRatio(peekUsage())
		cx, cy, radius := r.X+r.W/2, r.Y+r.H/2, r.W/2-1.5
		p.StrokePath((&ui.Path{}).Circle(cx, cy, radius), 2, TokenFillHover)
		if used > 0 {
			arc := (&ui.Path{}).Circle(cx, cy, radius).Trim(0, used)
			p.StrokePath(arc, 2, UsageColor(used))
		}
	})
	ui.Effect(func() {
		if watch != nil {
			watch()
		}
		if themeCfg != nil {
			themeCfg.Get()
		}
		ring.Repaint()
	})
}

// ContextUsageSection 渲染上下文占比标题、分段进度条与 3×2 分类图例，供桌面浮层与移动 Sheet 共用。
func ContextUsageSection(
	watch func(),
	peekUsage func() protocol.Usage,
	peekScheme func() Scheme,
	themeCfg *ui.Signal[ThemeConfig],
	uiFont, captionFont float32,
) {
	getUsage := func() protocol.Usage {
		if watch != nil {
			watch()
		}
		return peekUsage()
	}
	ui.Column().Key("usage-context").Style(s.Gap(Space2)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(Space2)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(Space2)).Children(func() {
				ui.Text("上下文").Style(
					s.FontSize(uiFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
				ui.Text(func() string {
					return fmt.Sprintf("%.0f%%", UsageRatio(getUsage())*100)
				}).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
					s.FontSize(uiFont), s.SingleLine(true),
				)
			})
			ui.Text(func() string {
				u := getUsage()
				return fmt.Sprintf("%s / %s", FormatTokens(u.Used), FormatTokens(u.ContextWindow))
			}).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
				s.FontSize(captionFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
		ContextUsageBar(watch, peekUsage, peekScheme, themeCfg)
		ui.Dynamic(func() {
			u := getUsage()
			if themeCfg != nil {
				themeCfg.Get()
			}
			if len(u.Segments) > 0 {
				drawContextLegend(peekScheme(), u, captionFont)
			}
		})
	})
}

// ContextUsageBar 绘制按系统/技能/工具/消息/剩余/预留切分的上下文进度条。
func ContextUsageBar(
	watch func(),
	peekUsage func() protocol.Usage,
	peekScheme func() Scheme,
	themeCfg *ui.Signal[ThemeConfig],
) {
	bar := ui.Box().Key("usage-context-bar").Style(s.Height(UsageBarHeight))
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		u := peekUsage()
		segs, total := buildContextBarSegments(p.Theme(), peekScheme(), u, UsageRatio(u))
		if r.W <= 0 || len(segs) == 0 || total <= 0 {
			p.Fill(r, TokenFillHover, UsageBarRadius)
			return
		}
		widths := allocateBarWidths(r.W, segs, total)
		x := r.X
		for i, seg := range segs {
			if widths[i] <= 0 {
				continue
			}
			p.Fill(ui.Rect{X: x, Y: r.Y, W: widths[i], H: r.H}, seg.color, UsageBarRadius)
			x += widths[i] + UsageSegmentGap
		}
	})
	ui.Effect(func() {
		if watch != nil {
			watch()
		}
		if themeCfg != nil {
			themeCfg.Get()
		}
		bar.Repaint()
	})
}

// QuotaProgressBar 绘制外部 Agent 订阅剩余额度细进度条。
func QuotaProgressBar(
	watch func(), peekRemaining func() float32, themeCfg *ui.Signal[ThemeConfig],
) {
	bar := ui.Box().Style(s.Height(QuotaBarHeight))
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		remaining := min(max(peekRemaining(), 0), 1)
		radius := r.H / 2
		p.Fill(r, TokenFillHover, radius)
		if remaining <= 0 || r.W <= 0 {
			return
		}
		fillW := max(min(r.W*remaining, r.W), min(r.W, QuotaBarHeight))
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, QuotaColor(remaining), radius)
	})
	ui.Effect(func() {
		if watch != nil {
			watch()
		}
		if themeCfg != nil {
			themeCfg.Get()
		}
		bar.Repaint()
	})
}

func buildContextBarSegments(
	t *ui.Theme, sc Scheme, u protocol.Usage, usedRatio float32,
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
				c := ContextSegmentDrawColor(t, sc, kind)
				segs = append(segs, barSegment{tokens: tok, color: c})
			}
		}
		if free := max(0, u.ContextWindow-u.Used-u.Reserved); free > 0 {
			segs = append(segs, barSegment{tokens: free, color: TokenFillHover})
		}
		if u.Reserved > 0 {
			segs = append(segs, barSegment{tokens: u.Reserved, color: TokenUsageReserved})
		}
	} else {
		if u.Used > 0 {
			segs = append(segs, barSegment{tokens: u.Used, color: UsageColor(usedRatio)})
		}
		if free := max(0, u.ContextWindow-u.Used); free > 0 {
			segs = append(segs, barSegment{tokens: free, color: TokenFillHover})
		}
	}
	var total int64
	for _, seg := range segs {
		total += seg.tokens
	}
	return segs, total
}

// allocateBarWidths 按占比分配各段宽度，为极小非零段保留最小可见宽度且不超出容器宽度。
func allocateBarWidths(totalW float32, segs []barSegment, total int64) []float32 {
	n := len(segs)
	widths := make([]float32, n)
	avail := totalW - float32(n-1)*UsageSegmentGap
	if avail <= 0 {
		return widths
	}
	minW := min(float32(UsageSegmentMinW), avail/float32(n))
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

func drawContextLegend(sc Scheme, u protocol.Usage, captionFont float32) {
	free := max(0, u.ContextWindow-u.Used-u.Reserved)
	type legendEntry struct {
		label    string
		tokens   int64
		color    s.Color
		outlined bool
	}
	rows := [3][2]legendEntry{
		{
			{
				label:  "系统",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentSystem),
				color:  ContextSegmentColor(sc, protocol.ContextSegmentSystem),
			},
			{
				label:  "工具",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentTools),
				color:  ContextSegmentColor(sc, protocol.ContextSegmentTools),
			},
		},
		{
			{
				label:  "技能",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentSkills),
				color:  ContextSegmentColor(sc, protocol.ContextSegmentSkills),
			},
			{
				label:  "消息",
				tokens: segmentTokens(u.Segments, protocol.ContextSegmentMessages),
				color:  ContextSegmentColor(sc, protocol.ContextSegmentMessages),
			},
		},
		{
			{
				label:    "剩余",
				tokens:   free,
				color:    s.Palette.Surface,
				outlined: true,
			},
			{
				label:  "预留",
				tokens: u.Reserved,
				color:  TokenUsageReserved,
			},
		},
	}
	ui.Column().Key("usage-legend").Style(s.Gap(Space2), s.Padding(Space1, 0, 0, 0)).Children(func() {
		for _, pair := range rows {
			ui.Row().Style(s.Gap(Space5), s.Align(s.Center)).Children(func() {
				for _, item := range pair {
					ui.Row().Style(
						s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(Space2),
					).Children(func() {
						dot := ui.Box().Style(
							s.Width(UsageSwatchSize), s.Height(UsageSwatchSize),
							s.Radius(UsageSwatchRadius), s.NoShrink(true),
							s.Background(item.color),
						)
						if item.outlined {
							dot.Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border))
						}
						ui.Text(item.label).Style(
							s.FontSize(captionFont), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						)
						ui.Text(FormatTokens(item.tokens)).Style(
							s.FontSize(captionFont), s.SingleLine(true),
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

// NextQuotaResetTick 返回全部额度桶下一次倒计时文本变化的最短等待时间。
func NextQuotaResetTick(groups []protocol.QuotaGroup, now time.Time) time.Duration {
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

// FormatTokens 将 token 数量格式化为紧凑字符串（如 12.3k、1.5M）。
func FormatTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e6), ".0") + "M"
	case n >= 1000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e3), ".0") + "k"
	}
	return strconv.FormatInt(n, 10)
}

// FormatQuotaReset 将外部 Agent 额度重置时间格式化为紧凑倒计时。
func FormatQuotaReset(resetAt time.Time, remaining float32, now time.Time) string {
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
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%dm", mins))
	}
	return strings.Join(parts, " ")
}
