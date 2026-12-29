package kit

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

var (
	subagentCardStyle = s.Of(
		s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, Space3),
		s.Radius(RadiusMD), s.Background(TokenFillSubtle),
		s.BorderWidth(1), s.BorderColor(TokenBorderSubtle),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
		s.NoShrink(false), s.Shrink(1),
	)
	subagentCardInlineStyle = s.Of(
		s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, Space3),
		s.Hover(s.Background(TokenFillSubtle)),
		s.Pressed(s.Background(TokenFillPressed)),
		s.NoShrink(false), s.Shrink(1),
	)
	subagentBarStyle = s.Of(
		s.Align(s.Center), s.Gap(Space2),
		s.Padding(Space1+2, Space3),
		s.Margin(0, 0, Space2, 0),
		s.Radius(RadiusMD),
		s.Background(TokenFillSubtle),
		s.BorderWidth(1), s.BorderColor(TokenBorderSubtle),
	)
	subagentBarTouchStyle = s.Of(
		subagentBarStyle,
		s.MinHeight(planTouchMinH),
	)
	subagentActionBtnStyle = s.Of(
		s.Height(ControlHeightSM), s.Padding(0, Space2), s.Radius(RadiusSM),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.BorderWidth(1), s.BorderColor(TokenBorderSubtle),
		s.Background(s.Palette.Background),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
	subagentActionTouchBtnStyle = s.Of(
		subagentActionBtnStyle,
		s.Height(touchActionSize), s.Padding(0, Space3),
	)
)

// SubagentStatusLabel 返回子代理状态的中文短标签。
func SubagentStatusLabel(status protocol.SubagentStatus) string {
	switch status {
	case protocol.SubagentRunning:
		return "运行中"
	case protocol.SubagentCompleted:
		return "已完成"
	case protocol.SubagentMaxRequests:
		return "已达步数上限"
	case protocol.SubagentError:
		return "运行失败"
	case protocol.SubagentStopped:
		return "已停止"
	default:
		return "已完成"
	}
}

// subagentAbnormalDotColor 返回非正常终态子代理圆点的语义色。
func subagentAbnormalDotColor(status protocol.SubagentStatus) s.Color {
	switch status {
	case protocol.SubagentMaxRequests:
		return s.Palette.Warning
	case protocol.SubagentError:
		return s.Palette.Danger
	default:
		return s.Palette.TextMuted
	}
}

// SubagentStatusDot 统一渲染子代理运行加载指示或非正常终态状态点，由卡片、顶栏与选择器共用。
// 正常已完成保持静默不显示圆点，避免大面积绿色圆点产生视觉噪声。
func SubagentStatusDot(status protocol.SubagentStatus) {
	switch status {
	case "", protocol.SubagentCompleted:
		return
	case protocol.SubagentRunning:
		loading.Eclipse(loading.Options{Size: IconXS, Color: s.Palette.Accent}).
			Style(s.NoShrink(true))
	default:
		InlineStatusDot(subagentAbnormalDotColor(status))
	}
}

// SubagentDurationText 格式化子代理运行耗时，并对跨端时钟偏差做非负钳制。
func SubagentDurationText(item protocol.SubagentSummary) string {
	if item.Status == protocol.SubagentRunning && !item.StartedAt.IsZero() {
		return RunTime(max(time.Since(item.StartedAt), 0))
	}
	if item.DurationMS > 0 {
		return RunTime(time.Duration(item.DurationMS) * time.Millisecond)
	}
	return ""
}

// SubagentErrorBanner 在子代理详情流上方展示失败原因横幅，无错误时隐藏。
func SubagentErrorBanner(errText func() string, touchMode bool) {
	padX, fontSize := float32(Space4), float32(CaptionSize)
	if touchMode {
		fontSize = touchCaptionSize
	}
	ui.Show(func() bool { return errText != nil && strings.TrimSpace(errText()) != "" }, func() {
		ui.Box().Style(
			s.Width(s.Fill), s.Padding(Space2, padX, 0, padX), s.NoShrink(true),
		).Children(func() {
			ui.Row().Style(
				BannerStyle(s.Palette.Danger, Space2), s.Align(s.Center), s.Gap(Space2),
			).Children(func() {
				ui.Text(errText).Style(
					s.FontSize(fontSize), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0),
				).Selectable()
			})
		})
	})
}

// SubagentPendingBar 仅在后台触发暂缓自动唤醒且存在待处理回报时，在输入卡上方渲染轻量交付提示条。
func SubagentPendingBar(
	stateSig *ui.Signal[protocol.SubagentState],
	touchMode bool,
	disabled func() bool,
	onFlush func(),
) {
	if stateSig == nil {
		return
	}
	show := func() bool {
		st := stateSig.Get()
		return st.AutoWakePaused && st.PendingCount > 0
	}
	rowStyle, uiFont, capFont := subagentBarStyle, float32(UISize), float32(CaptionSize)
	if touchMode {
		rowStyle, uiFont, capFont = subagentBarTouchStyle, touchUISize, touchCaptionSize
	}
	ui.Show(show, func() {
		ui.Row().Key("subagent-bar").Style(rowStyle).Children(func() {
			renderPendingSubagentBar(stateSig, touchMode, uiFont, capFont, disabled, onFlush)
		})
	})
}

func renderPendingSubagentBar(
	stateSig *ui.Signal[protocol.SubagentState],
	touchMode bool,
	uiFont, capFont float32, disabled func() bool, onFlush func(),
) {
	labelText := func() string {
		return fmt.Sprintf("%d 条子代理结果待处理", stateSig.Get().PendingCount)
	}
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(Space2)).Children(func() {
		InlineStatusDot(s.Palette.Warning)
		ui.Text(labelText).Style(
			s.FontSize(uiFont), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
		)
	})
	if onFlush == nil {
		return
	}
	btnStyle := subagentActionBtnStyle
	if touchMode {
		btnStyle = subagentActionTouchBtnStyle
	}
	isDisabled := func() bool { return disabled != nil && disabled() }
	ui.ButtonBase().Key("subagent-bar-flush").Style(btnStyle).
		Disabled(isDisabled).Label("交给 Agent").OnClick(func() {
		if !isDisabled() {
			onFlush()
		}
	}).Children(func() {
		ui.Text("交给 Agent").Style(s.FontSize(capFont), s.SingleLine(true))
	})
}

// RenderSubagentToolCard 渲染主对话中可点击直达子代理详情的工具卡片。
func RenderSubagentToolCard(it *Item, card bool, opts *StreamViewOptions) {
	c := ui.Current()
	style := subagentCardStyle
	if card {
		style = subagentCardInlineStyle
	}
	if opts.TouchMode {
		style = s.Of(style, s.MinHeight(touchTriggerMinH))
	}
	readInfo := subagentCardReader(it, opts.SubagentsSig)
	tick := SubagentRunTick(c, func() bool {
		_, sum, ok := readInfo(false)
		return ok && sum.Status == protocol.SubagentRunning
	}, opts.isVisible)
	ui.ButtonBase().Key(it.ID).Style(style).
		Label(func() string {
			d, sum, _ := readInfo(false)
			return "子代理：" + cmp.Or(sum.Title, d.Title, "子代理")
		}).
		OnClick(func() {
			d, _, _ := readInfo(true)
			if d.SessionID != "" && opts.OnOpenSubagent != nil {
				opts.OnOpenSubagent(d.SessionID)
			}
		}).
		Children(func() {
			renderSubagentToolCardContent(readInfo, tick, opts.uiSize(), opts.captionSize())
		})
}

type subagentCardReadFn func(peek bool) (protocol.SubagentDetails, protocol.SubagentSummary, bool)

func subagentCardReader(
	it *Item, sig *ui.Signal[protocol.SubagentState],
) subagentCardReadFn {
	return func(peek bool) (protocol.SubagentDetails, protocol.SubagentSummary, bool) {
		if peek {
			it.Rev.Peek()
		} else {
			it.Rev.Get()
		}
		d, _ := SubagentDetailsOf(it)
		if sig != nil && d.SessionID != "" {
			var st protocol.SubagentState
			if peek {
				st = sig.Peek()
			} else {
				st = sig.Get()
			}
			if sum, ok := FindSubagent(st, d.SessionID); ok {
				return d, sum, true
			}
		}
		return d, protocol.SubagentSummary{}, false
	}
}

func renderSubagentToolCardContent(
	readInfo subagentCardReadFn, tick *ui.Signal[int], uiFont, capFont float32,
) {
	actionTag := func() string {
		d, _, _ := readInfo(false)
		switch d.Action {
		case "send":
			return "续发"
		case "stop":
			return "停止"
		default:
			return ""
		}
	}
	ui.Show(func() bool { return actionTag() != "" }, func() {
		ui.Text(actionTag).Style(
			s.FontSize(capFont), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoShrink(true),
		)
	})
	ui.Text(func() string {
		d, sum, _ := readInfo(false)
		return cmp.Or(sum.Title, d.Title, "子代理")
	}).Style(
		s.FontSize(uiFont), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.Shrink(1),
	)
	ui.Show(func() bool {
		_, _, ok := readInfo(false)
		return ok
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(Space1+2), s.NoShrink(true)).Children(func() {
			ui.DynamicOn(func() protocol.SubagentStatus {
				_, sum, _ := readInfo(false)
				return sum.Status
			}, SubagentStatusDot)
			ui.Text(func() string {
				tick.Get()
				_, sum, ok := readInfo(false)
				if !ok {
					return ""
				}
				return subagentCardMetaText(sum)
			}).Style(
				s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
	ui.Icon(ChevronIcon).Style(
		s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
	)
}

func subagentCardMetaText(sum protocol.SubagentSummary) string {
	var parts []string
	if sum.Status == protocol.SubagentRunning && sum.CurrentAction != "" {
		parts = append(parts, sum.CurrentAction)
	} else if sum.Status != protocol.SubagentCompleted {
		parts = append(parts, SubagentStatusLabel(sum.Status))
	}
	if dur := SubagentDurationText(sum); dur != "" {
		parts = append(parts, dur)
	}
	if len(parts) == 0 {
		parts = append(parts, SubagentStatusLabel(sum.Status))
	}
	return strings.Join(parts, " · ")
}
