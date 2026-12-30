package kit

import (
	"cmp"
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

// NextQuotaResetTick 返回全部额度指标下一次倒计时文本变化的最短等待时间。
func NextQuotaResetTick(pools []protocol.QuotaPool, now time.Time) time.Duration {
	var minWait time.Duration
	for _, p := range pools {
		for _, m := range p.Meters {
			if m.ResetsAt.IsZero() {
				continue
			}
			diff := m.ResetsAt.Sub(now)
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

// visibleQuotaPools 先过滤掉无展示信息的空池；当存在其他可渲染的可用池时，隐藏仅含零余额项的池
// （如未购买 Credits 时服务端固定返回的 balance=0 池），避免干扰主窗口阅读。
func visibleQuotaPools(pools []protocol.QuotaPool) []protocol.QuotaPool {
	renderable := make([]protocol.QuotaPool, 0, len(pools))
	hasOtherAvailable := false
	for _, p := range pools {
		if len(p.Meters) == 0 && poolStateText(p.State) == "" {
			continue
		}
		renderable = append(renderable, p)
		if !isZeroBalanceOnlyPool(p) && isPoolAvailable(p) {
			hasOtherAvailable = true
		}
	}
	if !hasOtherAvailable {
		return renderable
	}
	out := make([]protocol.QuotaPool, 0, len(renderable))
	for _, p := range renderable {
		if isZeroBalanceOnlyPool(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func isZeroBalanceOnlyPool(p protocol.QuotaPool) bool {
	if len(p.Meters) == 0 {
		return false
	}
	for _, m := range p.Meters {
		if _, ok := quotaMeterRemaining(m); ok {
			return false
		}
		// 仅隐藏余额恰为 0 的纯余额项；负余额（欠费）与正余额均需向用户呈现。
		if m.Remaining == nil || *m.Remaining != 0 {
			return false
		}
	}
	return true
}

func isPoolAvailable(p protocol.QuotaPool) bool {
	if p.State == protocol.QuotaPoolExhausted || p.State == protocol.QuotaPoolUnavailable {
		return false
	}
	for _, m := range p.Meters {
		if rem, ok := quotaMeterRemaining(m); ok {
			if rem > 0 {
				return true
			}
			continue
		}
		if m.Remaining != nil && *m.Remaining > 0 {
			return true
		}
	}
	return false
}

func quotaPoolTitle(pools []protocol.QuotaPool, idx int) string {
	if idx < 0 || idx >= len(pools) {
		return ""
	}
	p := pools[idx]
	if p.Label != "" {
		return p.Label
	}
	if len(pools) == 1 {
		return ""
	}
	return titleCaseASCII(p.ID)
}

func titleCaseASCII(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 0 || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func poolStateText(state protocol.QuotaPoolState) string {
	switch state {
	case protocol.QuotaPoolExhausted:
		return "已耗尽"
	case protocol.QuotaPoolUnavailable:
		return "暂不可用"
	default:
		return ""
	}
}

// quotaMeterRemaining 将协议中的 QuotaMeter 换算为 0..1 剩余比例；
// 纯余额型指标（既无 UsedPercent 也无正向 Limit）返回 false。
func quotaMeterRemaining(m protocol.QuotaMeter) (float64, bool) {
	var rem float64
	switch {
	case m.UsedPercent != nil:
		rem = 1 - *m.UsedPercent/100
	case m.Limit != nil && *m.Limit > 0:
		switch {
		case m.Remaining != nil:
			rem = *m.Remaining / *m.Limit
		case m.Used != nil:
			rem = 1 - *m.Used / *m.Limit
		default:
			return 0, false
		}
	default:
		return 0, false
	}
	if math.IsNaN(rem) || math.IsInf(rem, 0) {
		return 0, false
	}
	return min(max(rem, 0), 1), true
}

func quotaMeterLabel(m protocol.QuotaMeter) string {
	winText := quotaWindowDisplayName(m.Window)
	if m.Label != "" && (winText == "" || genericWindowDisplayName(m.Label) != winText) {
		return m.Label
	}
	if winText != "" {
		return winText
	}
	if strings.EqualFold(m.ID, "balance") {
		return "余额"
	}
	return cmp.Or(m.Window, m.ID)
}

func quotaWindowDisplayName(window string) string {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "5h", "pt5h":
		return "5 小时"
	case "daily", "p1d", "pt24h":
		return "每日"
	case "weekly", "p7d", "p1w":
		return "每周"
	case "monthly", "p1m":
		return "每月"
	default:
		return ""
	}
}

func genericWindowDisplayName(label string) string {
	name := strings.ToLower(strings.TrimSpace(label))
	if trimmed, ok := strings.CutSuffix(name, " remaining"); ok {
		name = strings.TrimSpace(trimmed)
	}
	if trimmed, ok := strings.CutSuffix(name, " spend limit"); ok {
		name = strings.TrimSpace(trimmed)
	} else if trimmed, ok := strings.CutSuffix(name, " limit"); ok {
		name = strings.TrimSpace(trimmed)
	}
	switch name {
	case "5h", "5 hour", "5-hour", "5 hours", "five hour", "five-hour", "five hours":
		return "5 小时"
	case "daily", "24h", "24 hour", "24-hour", "24 hours", "1d", "1 day", "1-day":
		return "每日"
	case "weekly", "7d", "7 day", "7-day", "7 days", "1w", "1 week", "1-week":
		return "每周"
	case "monthly", "30d", "1m", "1 month", "1-month":
		return "每月"
	default:
		return ""
	}
}

func formatQuotaLimitDetail(m protocol.QuotaMeter) string {
	if m.Limit == nil || *m.Limit <= 0 {
		return ""
	}
	var rem float64
	switch {
	case m.Remaining != nil:
		rem = *m.Remaining
	case m.Used != nil:
		rem = *m.Limit - *m.Used
	default:
		return ""
	}
	rem = min(max(rem, 0), *m.Limit)
	if strings.EqualFold(m.Unit, "usd") {
		return fmt.Sprintf("%s / %s", formatQuotaAmount(rem, "usd"), formatQuotaAmount(*m.Limit, "usd"))
	}
	if m.Unit != "" {
		return fmt.Sprintf("%s / %s %s", formatQuotaNumber(rem), formatQuotaNumber(*m.Limit), m.Unit)
	}
	return fmt.Sprintf("%s / %s", formatQuotaNumber(rem), formatQuotaNumber(*m.Limit))
}

func formatQuotaBalance(m protocol.QuotaMeter) string {
	if m.Remaining != nil {
		return formatQuotaAmount(*m.Remaining, m.Unit)
	}
	if m.Used != nil {
		return "已用 " + formatQuotaAmount(max(*m.Used, 0), m.Unit)
	}
	return ""
}

func formatQuotaAmount(val float64, unit string) string {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		val = 0
	}
	neg := val < 0
	num := formatQuotaNumber(math.Abs(val))
	prefix := ""
	if neg && num != "0" {
		prefix = "-"
	}
	if strings.EqualFold(unit, "usd") {
		return prefix + "$" + num
	}
	if unit != "" {
		return prefix + num + " " + unit
	}
	return prefix + num
}

func formatQuotaNumber(val float64) string {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return "0"
	}
	if math.Abs(val) >= 1e15 {
		return strconv.FormatFloat(val, 'g', 4, 64)
	}
	rounded := math.Round(val*100) / 100
	if rounded == 0 {
		return "0"
	}
	return strconv.FormatFloat(rounded, 'f', -1, 64)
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
