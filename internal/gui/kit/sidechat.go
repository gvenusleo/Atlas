package kit

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

var (
	sideBarRowStyle = s.Of(
		s.Margin(0, 0, Space2, 0), s.Radius(RadiusMD),
		s.Background(TokenFillSubtle), s.BorderWidth(1),
		s.BorderColor(TokenBorderSubtle), s.Overflow(s.Clip),
		s.Align(s.Center),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
	sideBarMainBtnStyle = s.Of(
		s.NoShrink(false), s.Shrink(1), s.Grow(1), s.MinWidth(0),
		s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, Space3),
	)
	sideBarMainTouchBtnStyle = s.Of(
		sideBarMainBtnStyle,
		s.MinHeight(planTouchMinH),
	)
	sideBarClearStyle = s.Of(
		s.Radius(RadiusSM), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Background(TokenFillSelected)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
	sideBannerCloseStyle = s.Of(
		s.Radius(RadiusSM), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
)

// ParseBTW 解析主输入框中的 /btw 命令；仅当命令名恰好为 /btw 时返回 true 与后续问题文本。
func ParseBTW(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	rest, ok := strings.CutPrefix(trimmed, "/btw")
	if !ok {
		return "", false
	}
	if rest == "" {
		return "", true
	}
	first, _ := utf8.DecodeRuneInString(rest)
	if !unicode.IsSpace(first) {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

// SideChat 维护单会话内存旁白的界面状态，由桌面端与移动端共同使用。
type SideChat struct {
	Stream      *Stream
	Gen         uint64 // 服务端旁白代次水位，用于丢弃旧代次增量与重复清空
	Seq         uint64 // 服务端同代旁白序号水位，用于重开快照后对 pending 通知去重
	Run         protocol.RunStateUpdate
	RunSig      *ui.Signal[protocol.RunStateUpdate]
	OpenSig     *ui.Signal[bool]
	InputSig    *ui.Signal[string]
	Rev         *ui.Signal[int]
	OpGen       uint64 // 本地操作代次，重置或清空时递增以丢弃过期的在途发送回调
	Sending     bool
	Clearing    bool
	Err         string
	Retry       string
	LastRunText string
}

// NewSideChat 创建空的旁白视图状态。
func NewSideChat() *SideChat {
	return &SideChat{
		Stream:   NewStream(),
		RunSig:   ui.NewSignal(protocol.RunStateUpdate{}),
		OpenSig:  ui.NewSignal(false),
		InputSig: ui.NewSignal(""),
		Rev:      ui.NewSignal(0),
	}
}

// Bump 通知依赖旁白状态的界面刷新。
func (sc *SideChat) Bump() {
	if sc.Rev != nil {
		sc.Rev.Set(sc.Rev.Peek() + 1)
	}
}

// Attach 使用 OpenSession / NewSession 返回的旁白快照同步本地状态与水位。
func (sc *SideChat) Attach(state protocol.SideChatState) {
	sc.OpGen++
	sc.Gen = state.Gen
	sc.Seq = state.Seq
	sc.Stream.Load(state.Updates, 0)
	sc.Run = state.Run
	sc.RunSig.Set(state.Run)
	sc.Sending = false
	sc.Clearing = false
	sc.Retry = ""
	sc.Err = state.Run.Error
	sc.LastRunText = ""
	if !sc.HasContent() {
		sc.OpenSig.Set(false)
	}
	sc.Bump()
}

// Reset 在切换或重建会话时彻底重置旁白状态与水位。
func (sc *SideChat) Reset() {
	sc.OpGen++
	sc.Gen = 0
	sc.Seq = 0
	sc.Stream.Load(nil, 0)
	sc.Run = protocol.RunStateUpdate{}
	sc.RunSig.Set(protocol.RunStateUpdate{})
	sc.Sending = false
	sc.Clearing = false
	sc.Err = ""
	sc.Retry = ""
	sc.LastRunText = ""
	sc.Bump()
}

// ClearLocal 在会话已失效或服务端确认不存在时仅清空本地展示并保留版本水位，防止旧通知回弹。
func (sc *SideChat) ClearLocal() {
	sc.OpGen++
	sc.Stream.Load(nil, 0)
	sc.Run = protocol.RunStateUpdate{Version: sc.Run.Version}
	sc.RunSig.Set(sc.Run)
	sc.Sending = false
	sc.Clearing = false
	sc.Err = ""
	sc.Retry = ""
	sc.LastRunText = ""
	sc.OpenSig.Set(false)
	sc.Bump()
}

// SettleInvalidated 在主会话失效或未落库会话于重连后消失时收尾旁白运行态，避免转圈锁死。
func (sc *SideChat) SettleInvalidated() {
	if !sc.Run.Running && !sc.Sending && !sc.Clearing {
		return
	}
	sc.Run.Running = false
	sc.RunSig.Set(sc.Run)
	sc.Sending = false
	sc.Clearing = false
	sc.Retry = ""
	sc.Stream.Settle("已中断")
	sc.Bump()
}

// ApplyRunStart 应用 SendSidePrompt 响应带回的运行态，避免远程响应早于通知时短暂闪回空闲态。
func (sc *SideChat) ApplyRunStart(run protocol.RunStateUpdate) {
	sc.Sending = false
	if run.Running && AcceptsRunState(sc.Run, run) {
		sc.Run = run
		sc.RunSig.Set(run)
		sc.Err = ""
		sc.Retry = ""
	}
	sc.Bump()
}

// Apply 应用核心推送的一条旁白更新。
func (sc *SideChat) Apply(u protocol.SideChatUpdate) {
	if u.Gen < sc.Gen {
		return
	}
	if u.Gen == sc.Gen && u.Seq != 0 && u.Seq <= sc.Seq {
		return
	}
	if u.Gen == sc.Gen && u.Cleared {
		return
	}
	if u.Cleared {
		if u.Gen > sc.Gen {
			sc.Gen = u.Gen
		}
		sc.Seq = u.Seq
		sc.ClearLocal()
		return
	}
	if u.Gen > sc.Gen {
		sc.Gen = u.Gen
		sc.Seq = 0
	}
	if u.Seq > sc.Seq {
		sc.Seq = u.Seq
	}
	if u.Update == nil {
		return
	}
	if res := sc.Stream.Apply(u.Update); res.Handled {
		if res.RetryCleared && sc.Retry != "" {
			sc.Retry = ""
			sc.Bump()
		}
		if res.RetryMessage != "" {
			sc.Retry = res.RetryMessage
			sc.Bump()
		}
		if res.StructureChanged {
			sc.Bump()
		}
		return
	}
	if run, ok := u.Update.(protocol.RunStateUpdate); ok {
		if !AcceptsRunState(sc.Run, run) {
			return
		}
		sc.Run = run
		sc.RunSig.Set(run)
		if run.Running {
			sc.Sending = false
			sc.Clearing = false
			sc.Err = ""
			sc.Retry = ""
		}
		if !run.Running || run.PreviousRunID != 0 {
			sc.Retry = ""
			sc.Stream.Settle("已中断")
			if run.Error != "" {
				sc.Err = run.Error
			}
		}
		sc.Bump()
	}
}

// HasContent 报告旁白是否存在已显示内容、正在运行或存在错误提示。
func (sc *SideChat) HasContent() bool {
	return len(sc.Stream.Items) > 0 || sc.Run.Running || sc.Sending || sc.Err != ""
}

// Turns 统计旁白中的用户提问轮数。
func (sc *SideChat) Turns() int {
	n := 0
	for _, it := range sc.Stream.Items {
		if it.Kind == ItemUser {
			n++
		}
	}
	return n
}

// Summary 生成收起态折叠条的摘要文案。
func (sc *SideChat) Summary() string {
	turns := sc.Turns()
	switch {
	case sc.Run.Running || sc.Sending:
		if turns > 0 {
			return fmt.Sprintf("旁白 · 第 %d 轮回复中", turns)
		}
		return "旁白 · 回复中"
	case sc.Err != "":
		return "旁白 · 出错"
	case turns > 0:
		return fmt.Sprintf("旁白 · %d 轮", turns)
	default:
		return "旁白"
	}
}

// SideChatRows 组合旁白对话流的虚拟列表行与运行态尾项动画。
func SideChatRows(sc *SideChat) (
	rows *ui.Memo[[]*ChatBlock], attachedRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
	runTarget := func() float32 {
		if sc.RunSig.Get().Running {
			return 1
		}
		return 0
	}
	runAlpha = ui.AnimateTo(runTarget, ActionFadeIn)
	showRun := ui.NewMemo(func() bool { return runTarget() > 0 || runAlpha.Get() > 0 })
	attachedRun = ui.NewMemo(func() bool {
		if !showRun.Get() {
			return false
		}
		blocks := sc.Stream.BlocksSig.Get()
		return len(blocks) > 0 && blocks[len(blocks)-1].Kind == BlockReplyActions
	})
	rows = ui.NewMemoFunc(func() []*ChatBlock {
		blocks := sc.Stream.BlocksSig.Get()
		if !showRun.Get() {
			return blocks
		}
		if attachedRun.Get() {
			out := make([]*ChatBlock, len(blocks))
			copy(out, blocks[:len(blocks)-1])
			out[len(blocks)-1] = RunStatusRow
			return out
		}
		out := make([]*ChatBlock, len(blocks)+1)
		copy(out, blocks)
		out[len(blocks)] = RunStatusRow
		return out
	}, nil)
	return rows, attachedRun, runAlpha
}

// SideChatBar 在主输入卡上方渲染收起态旁白的单行紧凑折叠条。
func SideChatBar(sc *SideChat, touchMode bool, onOpen, onClear func()) {
	show := func() bool {
		sc.Rev.Get()
		sc.RunSig.Get()
		sc.Stream.BlocksSig.Get()
		return !sc.OpenSig.Get() && sc.HasContent()
	}
	ui.Show(show, func() {
		drawSideChatBarRow(sc, touchMode, onOpen, onClear)
	})
}

func drawSideChatBarRow(sc *SideChat, touchMode bool, onOpen, onClear func()) {
	btnStyle, fontSize := sideBarMainBtnStyle, float32(CaptionSize)
	iconSize, clearSize, tip := float32(IconSM), float32(ControlHeightSM), "展开旁白 (⌘;)"
	if touchMode {
		btnStyle, fontSize = sideBarMainTouchBtnStyle, touchCaptionSize
		iconSize, clearSize, tip = IconMD, touchActionSize, "展开旁白"
	}
	summaryFn := func() string {
		sc.Rev.Get()
		sc.RunSig.Get()
		sc.Stream.BlocksSig.Get()
		return sc.Summary()
	}
	runningFn := func() bool {
		sc.Rev.Get()
		return sc.RunSig.Get().Running || sc.Sending
	}
	ui.Row().Key("side-chat-bar").Style(sideBarRowStyle).Children(func() {
		ui.ButtonBase().Key("side-chat-bar-open").Label(summaryFn).Tooltip(tip).
			OnClick(onOpen).Style(btnStyle).Children(func() {
			ui.Show(runningFn, func() {
				loading.Ring(loading.Options{Size: iconSize, Color: s.Palette.Accent}).
					Style(s.NoShrink(true))
			}, func() {
				ui.Icon(ScrollIcon).Style(
					s.FontSize(iconSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				)
			})
			ui.Text(summaryFn).Style(
				s.FontSize(fontSize), s.TextColor(s.Palette.Text),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Icon(ChevronIcon).Style(
				s.FontSize(iconSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		})
		ui.ButtonBase().Key("side-chat-bar-clear").Label("清空旁白").Tooltip("清空旁白").
			OnClick(onClear).
			Style(sideBarClearStyle, s.Width(clearSize), s.Height(clearSize),
				s.Margin(0, Space1, 0, 0)).Children(func() {
			ui.Icon(CloseIcon).Style(s.FontSize(iconSize), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// SideChatBanner 在旁白面板顶部渲染错误与重试提示条，供桌面端与移动端共用。
func SideChatBanner(sc *SideChat, touchMode bool) {
	padX, fontSize, closeSz := float32(Space3), float32(CaptionSize), float32(ControlHeightSM)
	if touchMode {
		padX, fontSize, closeSz = Space4, touchCaptionSize, touchActionSize
	}
	ui.Show(func() bool {
		sc.Rev.Get()
		return sc.Err != "" || sc.Retry != ""
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(Space2, padX, 0, padX), s.NoShrink(true),
		).Children(func() {
			drawSideErrorBanner(sc, fontSize, closeSz)
			drawSideRetryBanner(sc, fontSize)
		})
	})
}

func drawSideErrorBanner(sc *SideChat, fontSize, closeSz float32) {
	ui.Show(func() bool {
		sc.Rev.Get()
		return sc.Err != ""
	}, func() {
		ui.Row().Style(
			BannerStyle(s.Palette.Danger, Space2), s.Align(s.Center), s.Gap(Space2),
		).Children(func() {
			ui.Text(func() string {
				sc.Rev.Get()
				return sc.Err
			}).Style(
				s.FontSize(fontSize), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0),
			).Selectable()
			ui.ButtonBase().Label("关闭旁白错误提示").Tooltip("关闭错误提示").
				OnClick(func() {
					sc.Err = ""
					sc.Bump()
				}).
				Style(sideBannerCloseStyle, s.Width(closeSz), s.Height(closeSz)).Children(func() {
				ui.Icon(CloseIcon).Style(s.FontSize(IconSM), s.TextColor(s.Palette.Danger))
			})
		})
	})
}

func drawSideRetryBanner(sc *SideChat, fontSize float32) {
	ui.Show(func() bool {
		sc.Rev.Get()
		return sc.Err == "" && sc.Retry != ""
	}, func() {
		ui.Row().Style(
			BannerStyle(s.Palette.Warning, Space2), s.Align(s.Center), s.Gap(Space2),
		).Children(func() {
			loading.Ring(loading.Options{Size: IconSM, Color: s.Palette.Warning}).
				Style(s.NoShrink(true))
			ui.Text(func() string {
				sc.Rev.Get()
				return sc.Retry
			}).Style(
				s.FontSize(fontSize), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
			)
		})
	})
}

// SideActionOptions 配置旁白发送/停止按钮在不同端的尺寸与样式。
type SideActionOptions struct {
	StopKey     string
	SendKey     string
	StopTooltip string
	SendTooltip string
	StopStyle   s.Attr
	SendStyle   s.Attr
	DisStyle    s.Attr
	StopIconSz  float32
	SendIconSz  float32
	Disabled    func() bool
	OnStop      func()
	OnSend      func()
}

// SideChatActionButton 渲染旁白输入条右侧的发送/停止圆形按钮，自动适配禁用态图标对比度。
func SideChatActionButton(sc *SideChat, o SideActionOptions) {
	runningFn := func() bool { return sc.RunSig.Get().Running }
	ui.Show(runningFn, func() {
		btn := ui.ButtonBase().Key(o.StopKey).Label("停止旁白").
			Style(o.StopStyle).OnClick(o.OnStop)
		if o.StopTooltip != "" {
			btn.Tooltip(o.StopTooltip)
		}
		btn.Children(func() {
			ui.Icon(StopIcon).Style(s.FontSize(o.StopIconSz), s.TextColor(s.Palette.Danger))
		})
	}, func() {
		btn := ui.ButtonBase().Key(o.SendKey).Label("发送旁白").
			Disabled(o.Disabled).
			Style(s.Dynamic(func() s.Attr {
				if o.Disabled() {
					return o.DisStyle
				}
				return o.SendStyle
			})).
			OnClick(o.OnSend)
		if o.SendTooltip != "" {
			btn.Tooltip(o.SendTooltip)
		}
		btn.Children(func() {
			ui.Icon(SendIcon).Style(
				s.FontSize(o.SendIconSz),
				s.TextColor(func() s.Color {
					if o.Disabled() {
						return s.Palette.TextMuted
					}
					return s.Palette.AccentText
				}),
			)
		})
	})
}
