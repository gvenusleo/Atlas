package kit

import (
	"maps"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	userTop           = Space3 + 2
	userFolded        = 300
	userFoldLines     = 8
	userBubblePad     = Space4
	userFade          = 28
	actionBarH        = ControlHeightSM + Space1 // 28 DIP
	actionBtnSize     = ControlHeightSM          // 24 DIP
	touchActionSize   = 32
	touchTriggerMinH  = 36
	touchBodySize     = 15
	touchUISize       = 15
	touchCaptionSize  = 13
	deletedRowMinH    = 18
	deletedLineNumW   = 32
	bodyRunes         = 4000
	outputRunes       = 20000
	stepPanelHeight   = 280
	stepRunEnterDelay = 80 * time.Millisecond
	stepRunExitHold   = 180 * time.Millisecond
)

// ActionFadeIn 是消息操作栏与运行态尾项共享的淡入淡出动画。
var ActionFadeIn = ui.Animation{Duration: 150 * time.Millisecond, NonMotion: true}

var (
	hoverActionsStyle = s.Of(
		s.Height(actionBarH), s.Align(s.Center), s.Gap(Space1/2),
		ui.Animate(&ui.Transition{Animation: ActionFadeIn}),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
	)
	touchActionsStyle = s.Of(
		s.MinHeight(actionBarH), s.Align(s.Center), s.Gap(Space2),
	)
	skillPillStyle = s.Of(
		s.Height(ControlHeightSM), s.Padding(0, Space1+2), s.Radius(RadiusSM),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(Space1),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
	skillPillTouchStyle = s.Of(
		skillPillStyle,
		s.Height(touchActionSize), s.Padding(0, Space2),
	)
	expandCardTriggerStyle = s.Of(
		s.Align(s.Center), s.Gap(Space1+2), s.Padding(Space2, Space3),
		s.Hover(s.Background(TokenFillSubtle)),
	)
	expandCardTouchTriggerStyle = s.Of(
		expandCardTriggerStyle,
		s.MinHeight(touchTriggerMinH),
	)
	expandFlatTriggerStyle = s.Of(
		s.Align(s.Center), s.Gap(Space1+2), s.AlignSelf(s.Start),
		s.MinHeight(ControlHeightSM), s.Padding(Space1/2, 0),
	)
	expandFlatTouchTriggerStyle = s.Of(
		expandFlatTriggerStyle,
		s.MinHeight(touchTriggerMinH), s.Padding(Space1, 0),
	)
	stepHeaderAnim  = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
	stepMorph       = ui.ContentTransition{Morph: true, Animation: stepHeaderAnim}
	stepChevronAttr = ui.Animate(&ui.Transition{
		Animation: stepHeaderAnim,
		Pose:      true,
		Position:  true,
	})
	stepPillAttr = s.Of(
		ui.Animate(&ui.Transition{
			Animation: stepHeaderAnim,
			Opacity:   true,
			Position:  true,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	toolPathBtnStyle = s.Of(
		s.AlignSelf(s.Start), s.Padding(1, Space1), s.Radius(RadiusXS),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(TokenFillHover)),
	)
)

// StreamViewOptions 配置共享对话流渲染器在桌面端与移动端之间的少量交互差异。
type StreamViewOptions struct {
	TouchMode      bool // true：移动端常显紧凑操作栏；false：桌面端悬停淡入
	Cwd            string
	RunSig         *ui.Signal[protocol.RunStateUpdate]
	ClockTick      *ui.Signal[int]
	Visible        func() bool
	HoldPlace      func()
	CodeTheme      func() *editor.Theme
	CodeFont       func() editor.Font
	CodeFontFamily func() string // 可选响应式等宽字体族，设置页改代码字体时即时刷新已展开步骤
	RenderMarkdown func(it *Item)
	RenderPictures func(pics []*Picture, user bool)
	OnOpenFile     func(path string, line int)
	OnRefillInput  func(text string)
	OnRefillReply  func(text string)
	SubagentsSig   *ui.Signal[protocol.SubagentState]
	OnOpenSubagent func(sessionID string)
}

func (o *StreamViewOptions) holdPlace() {
	if o.HoldPlace != nil {
		o.HoldPlace()
	}
}

func (o *StreamViewOptions) isVisible() bool {
	return o.Visible == nil || o.Visible()
}

func (o *StreamViewOptions) codeFont() editor.Font {
	if o.CodeFont != nil {
		return o.CodeFont()
	}
	return editor.Font{Family: MonoFamily, Size: CodeSize}
}

func (o *StreamViewOptions) codeFontFamily() func() string {
	if o.CodeFontFamily != nil {
		return o.CodeFontFamily
	}
	return func() string { return o.codeFont().Family }
}

func (o *StreamViewOptions) codeTheme() *editor.Theme {
	if o.CodeTheme != nil {
		return o.CodeTheme()
	}
	return CodeTheme(SchemeByID(DefaultScheme))
}

func (o *StreamViewOptions) bubbleWidthAttr() s.Attr {
	if o.TouchMode {
		return s.MaxWidth(s.Percent(88))
	}
	return s.MaxWidth(680)
}

func (o *StreamViewOptions) bodySize() float32 {
	if o.TouchMode {
		return touchBodySize
	}
	return BodySize
}

func (o *StreamViewOptions) uiSize() float32 {
	if o.TouchMode {
		return touchUISize
	}
	return UISize
}

func (o *StreamViewOptions) captionSize() float32 {
	if o.TouchMode {
		return touchCaptionSize
	}
	return CaptionSize
}

func (o *StreamViewOptions) actionSize() float32 {
	if o.TouchMode {
		return touchActionSize
	}
	return actionBtnSize
}

// OlderStatusView 渲染对话流顶部的「加载更早记录」轻状态行：加载中展示旋转环，失败时提供点击重试。
func OlderStatusView(
	paging func() bool, errText func() string, onRetry func(), fontSize float32,
) {
	ui.Row().Style(
		s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center),
		s.Padding(Space2, Space3), s.Gap(Space2),
	).Children(func() {
		ui.Dynamic(func() {
			if paging != nil && paging() {
				loading.Ring(loading.Options{Size: IconSM, Color: s.Palette.TextMuted}).
					Style(s.NoShrink(true))
				ui.Text("正在加载更早记录…").Style(
					s.FontSize(fontSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
				return
			}
			msg := ""
			if errText != nil {
				msg = errText()
			}
			if msg == "" {
				return
			}
			ui.ButtonBase().Label("重试加载更早记录").OnClick(onRetry).Style(
				s.MinHeight(ControlHeightMD), s.Padding(Space1, Space3), s.Radius(RadiusMD),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(Space1+2),
				s.Background(TokenFillSubtle),
				s.Hover(s.Background(TokenFillHover)),
				s.Pressed(s.Background(TokenFillPressed)),
			).Children(func() {
				ui.Icon(RotateCCWIcon).Style(s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted))
				ui.Text("加载更早记录失败，点击重试").Style(
					s.FontSize(fontSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
		})
	})
}

// RenderBlock 构建对话列表的一行：用户消息气泡、系统事件、助手回复段落或回复操作栏。
func RenderBlock(cb *ChatBlock, opts *StreamViewOptions) {
	switch cb.Kind {
	case BlockUser:
		renderUserMessage(cb, opts)
	case BlockReplyActions:
		renderAssistantActions(cb.Reply, opts)
	default:
		if cb.ItemsSig != nil {
			renderPart(cb.ItemsSig, opts)
		}
	}
}

func renderPart(itemsSig *ui.Signal[[]*Item], opts *StreamViewOptions) {
	items := itemsSig.Peek()
	if len(items) == 0 {
		return
	}
	it := items[0]
	switch it.Kind {
	case ItemAssistant:
		ui.DynamicOn(func() *Item {
			if cur := itemsSig.Get(); len(cur) > 0 {
				return cur[0]
			}
			return nil
		}, func(cur *Item) {
			if cur != nil && opts.RenderMarkdown != nil {
				opts.RenderMarkdown(cur)
			}
		})
	case ItemThinking, ItemTool:
		renderStepGroup(itemsSig, opts)
	case ItemNotice:
		ui.Text(it.TextSig).Style(
			s.FontSize(opts.uiSize()), s.TextColor(s.Palette.TextMuted),
		).Selectable()
	case ItemCompaction:
		renderCompaction(it, opts)
	case ItemSkill:
		renderSkillRow(it, opts)
	}
}

func renderCompaction(it *Item, opts *StreamViewOptions) {
	capSize := opts.captionSize()
	ui.Show(func() bool { return !it.DoneSig.Get() }, func() {
		ui.Row().Style(
			s.Justify(s.Center), s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, 0),
		).Children(func() {
			loading.Slide(loading.Options{Size: IconSM, Color: s.Palette.TextMuted}).
				Style(s.NoShrink(true))
			ui.Text("正在压缩上下文").Style(
				s.FontSize(capSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
	ui.Show(it.DoneSig, func() {
		p := ui.CollapsibleBase(it.OpenSig)
		trigStyle := s.Of(
			s.Justify(s.Center), s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, 0),
		)
		if opts.TouchMode {
			trigStyle = s.Of(trigStyle, s.MinHeight(touchTriggerMinH))
		}
		p.Trigger.Style(trigStyle).Label("已压缩较早的对话").OnChange(opts.holdPlace).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(TokenBorderSubtle))
			ui.Text("已压缩较早的对话").Style(
				s.FontSize(capSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
			ui.Icon(ChevronIcon).Style(
				s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted), ChevronAnimAttr,
				s.Rotate(func() float32 {
					if it.OpenSig.Get() {
						return 90
					}
					return 0
				}),
			)
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(TokenBorderSubtle))
		})
		p.Panel(func(panel ui.Element) {
			panel.Style(CollapsiblePanelAttr)
			scrolledPanelBody(false, func() {
				if opts.RenderMarkdown != nil {
					opts.RenderMarkdown(it)
				}
			})
		})
	})
}

func renderSkillRow(it *Item, opts *StreamViewOptions) {
	uiFont := opts.uiSize()
	expandable(opts.holdPlace, it.OpenSig, "已载入技能 "+it.Skill, false, opts.TouchMode, func() {
		ui.Text("已载入技能").Style(
			s.FontSize(uiFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Text(it.Skill).Style(s.FontSize(uiFont), s.SingleLine(true))
	}, func() {
		scrolledPanelBody(false, func() {
			if opts.RenderMarkdown != nil {
				opts.RenderMarkdown(it)
			}
		})
	})
}

func renderUserMessage(cb *ChatBlock, opts *StreamViewOptions) {
	items := cb.ItemsSig.Peek()
	it := items[0]
	skills := ui.NewMemoFunc(func() []*Item {
		all := cb.ItemsSig.Get()
		if len(all) <= 1 {
			return nil
		}
		return all[1:]
	}, nil)
	maxW := opts.bubbleWidthAttr()
	ui.Column().Style(s.Padding(userTop, 0, 0, 0)).Children(func() {
		ui.Column().Group().Style(s.Align(s.End), s.Gap(Space1+2)).Children(func() {
			ui.Show(func() bool {
				it.Rev.Get()
				return len(it.Pictures) > 0
			}, func() {
				ui.Row().Style(
					s.Wrap(true), s.Gap(Space2), s.Justify(s.End), maxW,
				).Children(func() {
					ui.Dynamic(func() {
						it.Rev.Get()
						if opts.RenderPictures != nil {
							opts.RenderPictures(it.Pictures, true)
						}
					})
				})
			})
			ui.Show(func() bool { return it.TextSig.Get() != "" }, func() {
				renderUserBubble(it, maxW, opts)
			})
			ui.Show(func() bool { return len(skills.Get()) > 0 }, func() {
				ui.Row().Style(
					s.Wrap(true), s.Gap(Space1), s.Justify(s.End), maxW,
				).Children(func() {
					ui.For(skills, func(sk *Item) int { return sk.ID }, func(sk *Item) {
						renderSkillPillTrigger(sk, opts)
					})
				})
				ui.For(skills, func(sk *Item) int { return sk.ID }, func(sk *Item) {
					ui.Show(sk.OpenSig, func() {
						ui.Column().Key(sk.ID).Style(
							maxW, s.NoShrink(true), CollapsiblePanelAttr,
						).Children(func() {
							scrolledPanelBody(false, func() {
								if opts.RenderMarkdown != nil {
									opts.RenderMarkdown(sk)
								}
							})
						})
					})
				})
			})
			renderUserActions(it, opts)
		})
	})
}

func renderSkillPillTrigger(sk *Item, opts *StreamViewOptions) {
	pillStyle := skillPillStyle
	if opts.TouchMode {
		pillStyle = skillPillTouchStyle
	}
	ui.ButtonBase().Key(sk.ID).Style(pillStyle, s.When(sk.OpenSig, s.Background(TokenFillSubtle))).
		Label("已载入技能 /" + sk.Skill).Tooltip("查看已载入的技能内容").
		OnClick(func() {
			opts.holdPlace()
			sk.OpenSig.Set(!sk.OpenSig.Peek())
		}).Children(func() {
		ui.Text("已载入技能 /"+sk.Skill).Style(
			s.FontSize(opts.captionSize()), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Icon(ChevronIcon).Style(
			s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted), ChevronAnimAttr,
			s.Rotate(func() float32 {
				if sk.OpenSig.Get() {
					return 90
				}
				return 0
			}),
		)
	})
}

func renderUserBubble(it *Item, maxW s.Attr, opts *StreamViewOptions) {
	c := ui.Current()
	bodySize := opts.bodySize()
	bubbleFill := func() s.Color {
		t := c.Theme()
		return t.Resolve(TokenFillSubtle).Over(t.Background)
	}
	tooLong := func() bool {
		txt := it.TextSig.Get()
		return utf8.RuneCountInString(txt) > userFolded || LineCount(txt) > userFoldLines
	}
	ui.Column().Style(
		s.Gap(Space1+2), s.Padding(Space2+2, userBubblePad),
		s.Radius(RadiusLG), s.Background(bubbleFill), maxW,
	).Children(func() {
		ui.Show(tooLong, func() {
			renderFoldedUserText(it, bubbleFill, opts)
		}, func() {
			ui.Text(it.TextSig).Selectable().Style(s.FontSize(bodySize))
		})
	})
}

func renderFoldedUserText(it *Item, bubbleFill func() s.Color, opts *StreamViewOptions) {
	bodySize := opts.bodySize()
	toggleH := opts.actionSize()
	capSize := opts.captionSize()
	display := func() string {
		txt := it.TextSig.Get()
		if it.OpenSig.Get() {
			return txt
		}
		return FoldText(txt, userFolded, userFoldLines)
	}
	label := func() string {
		if it.OpenSig.Get() {
			return "收起"
		}
		return "显示更多"
	}
	ui.Column().Children(func() {
		ui.Text(display).Selectable().Style(s.FontSize(bodySize))
		ui.Show(func() bool { return !it.OpenSig.Get() }, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(-userBubblePad), s.Right(-userBubblePad),
				s.Bottom(0), s.Height(userFade),
				s.Dynamic(func() s.Attr {
					fill := bubbleFill()
					return ui.GradientFill(ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: fill.Alpha(0), At: 0},
							{Color: fill, At: 1},
						},
					})
				}),
			).PassThrough(true)
		})
	})
	ui.ButtonBase().Label(label).OnClick(func() {
		opts.holdPlace()
		it.OpenSig.Set(!it.OpenSig.Peek())
	}).Style(
		s.AlignSelf(s.Start), s.Height(toggleH), s.Padding(0, Space1+2),
		s.Radius(RadiusSM), s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(capSize), s.TextColor(s.Palette.TextMuted))
	})
}

func renderUserActions(it *Item, opts *StreamViewOptions) {
	rowStyle := hoverActionsStyle
	if opts.TouchMode {
		rowStyle = touchActionsStyle
	}
	btnSize := opts.actionSize()
	capSize := opts.captionSize()
	ui.Row().Style(rowStyle).Children(func() {
		ui.Show(it.DoneSig, func() {
			if !it.At.IsZero() {
				ui.Text(func() string {
					if opts.ClockTick != nil {
						opts.ClockTick.Get()
					}
					return Ago(it.At)
				}).Style(
					s.FontSize(capSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.Padding(0, Space1, 0, 0),
				).Tooltip(it.At.Local().Format("2006-01-02 15:04:05"))
			}
			ui.Show(func() bool { return it.TextSig.Get() != "" }, func() {
				CopyActionButton(func() string { return it.TextSig.Peek() }, btnSize)
				if opts.OnRefillInput != nil {
					refillActionButton("填入输入框", func() string { return it.TextSig.Peek() },
						btnSize, opts.OnRefillInput)
				}
			})
		})
	})
}

func renderAssistantActions(rg *ReplyGroup, opts *StreamViewOptions) {
	rowStyle := s.Of(hoverActionsStyle, s.When(rg.ActiveSig, s.Opacity(1)))
	if opts.TouchMode {
		rowStyle = touchActionsStyle
	}
	btnSize := opts.actionSize()
	capSize := opts.captionSize()
	ui.Row().Key("assistant-actions").Group().Style(rowStyle).Children(func() {
		info := ui.NewMemo(func() struct {
			hasText bool
			at      time.Time
		} {
			items := rg.ItemsSig.Get()
			for _, it := range items {
				if it.Kind == ItemAssistant {
					it.TextSig.Get()
					it.Rev.Get()
				}
			}
			hasText, at := ReplySummary(items)
			return struct {
				hasText bool
				at      time.Time
			}{hasText, at}
		})
		ui.Show(func() bool { return !info.Get().at.IsZero() }, func() {
			ui.Text(func() string {
				if opts.ClockTick != nil {
					opts.ClockTick.Get()
				}
				return Ago(info.Get().at)
			}).Style(
				s.FontSize(capSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Padding(0, Space1, 0, 0),
			).Tooltip(func() string { return info.Get().at.Local().Format("2006-01-02 15:04:05") })
		})
		ui.Show(func() bool { return info.Get().hasText }, func() {
			getText := func() string {
				text, _ := ReplyText(rg.ItemsSig.Peek())
				return text
			}
			CopyActionButton(getText, btnSize)
			if opts.OnRefillReply != nil {
				refillActionButton("填入主输入框", getText, btnSize, opts.OnRefillReply)
			}
		})
	})
}

func refillActionButton(
	label string, getText func() string, btnSize float32, onRefill func(string),
) {
	ui.ButtonBase().Key("refill-input").Label(label).Tooltip(label).
		OnClick(func() {
			if text := getText(); text != "" {
				onRefill(text)
			}
		}).
		Style(
			s.Width(btnSize), s.Height(btnSize), s.Radius(RadiusSM),
			s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.Background(TokenFillHover)),
			s.Pressed(s.Background(TokenFillPressed)),
		).Children(func() {
		ui.Icon(PencilIcon).Style(s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted))
	})
}

// RunStatusView 作为列表统一尾项渲染加载动画（loading.Eclipse）与实时运行时长。
func RunStatusView(
	runSig *ui.Signal[protocol.RunStateUpdate],
	lastRunText *string,
	visible func() bool,
	alpha *ui.Animated,
) {
	c := ui.Current()
	initText := *lastRunText
	if cur := runSig.Peek(); cur.Running {
		if cur.Since.IsZero() {
			initText = ""
		} else {
			initText = RunTime(max(time.Since(cur.Since), 0))
		}
		*lastRunText = initText
	}
	elapsedText := ui.NewSignal(initText)
	isVisible := func() bool { return visible == nil || visible() }
	type runWatch struct {
		run     protocol.RunStateUpdate
		visible bool
	}
	ui.Watch(func() runWatch {
		return runWatch{run: runSig.Get(), visible: isVisible()}
	}, func(st, _ runWatch) {
		if !st.run.Running {
			return
		}
		if st.run.Since.IsZero() {
			*lastRunText = ""
			elapsedText.Set("")
		} else if st.visible {
			*lastRunText = RunTime(max(time.Since(st.run.Since), 0))
			elapsedText.Set(*lastRunText)
		}
	})
	ui.Effect(func() {
		r := runSig.Get()
		if !r.Running || r.Since.IsZero() || !isVisible() {
			return
		}
		var cancel func()
		var tick func()
		tick = func() {
			d := max(time.Since(r.Since), 0)
			*lastRunText = RunTime(d)
			elapsedText.Set(*lastRunText)
			cancel = c.After(time.Second-d%time.Second, tick)
		}
		d := max(time.Since(r.Since), 0)
		cancel = c.After(time.Second-d%time.Second, tick)
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	})

	rowStyle := s.Of(s.Height(actionBarH), s.Align(s.Center), s.Gap(Space2))
	if alpha != nil {
		rowStyle = s.Of(rowStyle, ui.LiveOpacity(alpha))
	}
	ui.Row().Key("run-status").Style(rowStyle).
		IgnoreInput(func() bool { return !runSig.Get().Running }).Children(func() {
		loading.Eclipse(loading.Options{Size: IconXS, Color: s.Palette.TextMuted}).Label(
			func() string {
				if runSig.Get().Running {
					return "运行中"
				}
				return ""
			},
		)
		ui.Show(func() bool { return elapsedText.Get() != "" }, func() {
			ui.Text(elapsedText).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
				s.FontSize(CaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
}

// ---- 步骤组、思考与工具卡片 ----

type stepGroupSummary struct {
	label          string
	added, removed int
}

func renderStepGroup(itemsSig *ui.Signal[[]*Item], opts *StreamViewOptions) {
	c := ui.Current()
	ui.Show(func() bool { return len(itemsSig.Get()) > 1 }, func() {
		renderMultiStepGroup(c, itemsSig, opts)
	}, func() {
		ui.DynamicOn(func() *Item {
			if items := itemsSig.Get(); len(items) == 1 {
				return items[0]
			}
			return nil
		}, func(it *Item) {
			if it != nil {
				renderStepRow(it, false, opts)
			}
		})
	})
}

func renderMultiStepGroup(
	c *ui.Context, itemsSig *ui.Signal[[]*Item], opts *StreamViewOptions,
) {
	items := itemsSig.Peek()
	if len(items) == 0 {
		return
	}
	first := items[0]
	runningSig := stepRunState(c, opts.RunSig, itemsSig)
	summary := ui.NewMemo(func() stepGroupSummary {
		cur := itemsSig.Get()
		for _, it := range cur {
			it.Rev.Get()
		}
		l, ad, rm := GroupSummary(cur, runningSig.Get())
		return stepGroupSummary{label: l, added: ad, removed: rm}
	})
	uiFont := opts.uiSize()
	expandable(
		opts.holdPlace, first.ShownSig, func() string { return summary.Get().label },
		false, opts.TouchMode, func() {
			ui.Text(func() string { return summary.Get().label }).
				ContentTransition(stepMorph).Style(
				s.FontSize(uiFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
			ui.Show(func() bool {
				st := summary.Get()
				return st.added+st.removed > 0
			}, func() {
				DiffPill(func() (int, int) {
					st := summary.Get()
					return st.added, st.removed
				}).Style(stepPillAttr)
			})
		}, func() {
			ui.Column().Style(
				s.Margin(Space1, 0, 0, 0), s.Radius(RadiusMD),
				s.BorderWidth(1), s.BorderColor(TokenBorderSubtle), s.Overflow(s.Clip),
			).Children(func() {
				ui.For(itemsSig, func(it *Item) int { return it.ID }, func(it *Item) {
					row := ui.Column().Key(it.ID).Style(s.When(func() bool {
						cur := itemsSig.Get()
						return len(cur) > 0 && cur[0] != it
					}, TopSubtleBorderStyle))
					row.Children(func() { renderStepRow(it, true, opts) })
				})
			})
		})
}

func renderStepRow(it *Item, card bool, opts *StreamViewOptions) {
	if it.Kind == ItemThinking {
		renderThinkStep(it, card, opts)
		return
	}
	renderToolStep(it, card, opts)
}

func renderThinkStep(it *Item, card bool, opts *StreamViewOptions) {
	c := ui.Current()
	tick := ui.NewSignal(0)
	ui.Effect(func() {
		if it.DoneSig.Get() || it.StartedAt.IsZero() || !opts.isVisible() {
			return
		}
		var cancel func()
		var next func()
		next = func() {
			d := time.Since(it.StartedAt)
			tick.Set(tick.Peek() + 1)
			cancel = c.After(time.Second-d%time.Second, next)
		}
		d := time.Since(it.StartedAt)
		cancel = c.After(time.Second-d%time.Second, next)
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	})
	label := func() string {
		if !it.DoneSig.Get() {
			tick.Get()
			_ = opts.isVisible()
		}
		return ThinkingLabel(it)
	}
	uiFont := opts.uiSize()
	expandable(opts.holdPlace, it.OpenSig, label, card, opts.TouchMode, func() {
		ui.Text(label).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
			s.FontSize(uiFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
	}, func() {
		scrolledPanelBody(card, func() {
			if opts.RenderMarkdown != nil {
				opts.RenderMarkdown(it)
			}
		})
	})
}

func renderToolStep(it *Item, card bool, opts *StreamViewOptions) {
	if !it.External && it.Tool == "subagent" && opts.OnOpenSubagent != nil {
		ui.DynamicOn(func() bool {
			it.Rev.Get()
			d, ok := SubagentDetailsOf(it)
			return ok && !it.Failed && d.SessionID != ""
		}, func(asCard bool) {
			if asCard {
				RenderSubagentToolCard(it, card, opts)
				return
			}
			renderStandardToolStep(it, card, opts)
		})
		return
	}
	renderStandardToolStep(it, card, opts)
}

func renderStandardToolStep(it *Item, card bool, opts *StreamViewOptions) {
	info := ui.NewMemo(func() struct {
		verb, subject, tip string
		added, removed     int
		failed             bool
	} {
		it.Rev.Get()
		v, sub, tip := it.ToolTitle()
		ad, rm := it.Stats()
		return struct {
			verb, subject, tip string
			added, removed     int
			failed             bool
		}{v, sub, tip, ad, rm, it.Failed}
	})
	label := func() string {
		st := info.Get()
		return strings.TrimSpace(st.verb + " " + st.subject)
	}
	uiFont := opts.uiSize()
	expandable(opts.holdPlace, it.OpenSig, label, card, opts.TouchMode, func() {
		ui.Text(func() string { return info.Get().verb }).ContentTransition(stepMorph).Style(
			s.FontSize(uiFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Show(func() bool { return info.Get().subject != "" }, func() {
			ui.Text(func() string { return info.Get().subject }).Style(
				s.FontSize(uiFont), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			).Tooltip(func() string { return info.Get().tip })
		})
		ui.Show(func() bool {
			st := info.Get()
			return st.added+st.removed > 0
		}, func() {
			DiffPill(func() (int, int) {
				st := info.Get()
				return st.added, st.removed
			}).Style(stepPillAttr)
		})
		ui.Show(func() bool { return info.Get().failed }, func() {
			ui.Text("失败").Style(
				s.FontSize(uiFont), s.TextColor(s.Palette.Danger), s.SingleLine(true),
			)
		})
	}, func() {
		panelBody(card, func() {
			ui.Dynamic(func() {
				it.Rev.Get()
				renderToolDetail(it, opts)
			})
		})
	})
}

func panelBody(card bool, fn func()) {
	if card {
		ui.Column().Style(s.Padding(0, Space3, Space3, Space3)).Children(fn)
		return
	}
	ui.Column().Style(
		s.Margin(Space1, 0, 0, 0), s.Padding(Space3), s.Radius(RadiusMD),
		s.BorderWidth(1), s.BorderColor(TokenBorderSubtle), s.Overflow(s.Clip),
	).Children(fn)
}

func scrolledPanelBody(card bool, fn func()) {
	inner := func() {
		padTop := float32(Space3)
		if card {
			padTop = 0
		}
		ui.Column().Style(s.Padding(padTop, Space4, Space3, Space3)).Children(fn)
	}
	if card {
		scrolledStep(inner)
		return
	}
	ui.Column().Style(
		s.Margin(Space1, 0, 0, 0), s.Radius(RadiusMD),
		s.BorderWidth(1), s.BorderColor(TokenBorderSubtle), s.Overflow(s.Clip),
	).Children(func() { scrolledStep(inner) })
}

func scrolledStep(fn func()) {
	ui.ScrollView().Style(s.MaxHeight(stepPanelHeight)).Children(fn)
}

func expandable[L ui.StringValue](
	holdPlace func(), open *ui.Signal[bool], label L, card, touchMode bool, head, body func(),
) {
	p := ui.CollapsibleBase(open)
	trigStyle := expandFlatTriggerStyle
	if touchMode {
		trigStyle = expandFlatTouchTriggerStyle
	}
	if card {
		trigStyle = expandCardTriggerStyle
		if touchMode {
			trigStyle = expandCardTouchTriggerStyle
		}
	}
	p.Trigger.Style(trigStyle).Label(label).OnChange(holdPlace).Children(func() {
		head()
		ui.Icon(ChevronIcon).Style(
			s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted), stepChevronAttr,
			s.Rotate(func() float32 {
				if open.Get() {
					return 90
				}
				return 0
			}),
		)
	})
	p.Panel(func(panel ui.Element) {
		panel.Style(CollapsiblePanelAttr)
		body()
	})
}

func stepRunState(
	c *ui.Context, runSig *ui.Signal[protocol.RunStateUpdate], itemsSig *ui.Signal[[]*Item],
) *ui.Signal[map[string]bool] {
	type pending struct {
		target bool
		cancel func()
	}
	type rawState struct {
		chatRunning bool
		running     map[string]bool
	}
	shown := ui.NewSignalFunc(stepRunningMap(itemsSig.Peek(), false), maps.Equal)
	timers := make(map[string]pending)
	cancelAll := func() {
		for _, p := range timers {
			p.cancel()
		}
		clear(timers)
	}
	ui.OnCleanup(cancelAll)

	schedule := func(key string, want bool, delay time.Duration) {
		if _, ok := timers[key]; ok {
			return
		}
		timers[key] = pending{
			target: want,
			cancel: c.After(delay, func() {
				delete(timers, key)
				next := maps.Clone(shown.Peek())
				if want {
					next[key] = true
				} else {
					delete(next, key)
				}
				shown.Set(next)
			}),
		}
	}

	ui.WatchFunc(func() rawState {
		chatRunning := runSig == nil || runSig.Get().Running
		return rawState{chatRunning: chatRunning, running: stepRunningMap(itemsSig.Get(), true)}
	}, func(st, _ rawState) {
		if !st.chatRunning {
			cancelAll()
			shown.Set(maps.Clone(st.running))
			return
		}
		cur := shown.Peek()
		for k, p := range timers {
			if st.running[k] == cur[k] || p.target != st.running[k] {
				p.cancel()
				delete(timers, k)
			}
		}
		for k := range st.running {
			if !cur[k] {
				schedule(k, true, stepRunEnterDelay)
			}
		}
		for k := range cur {
			if !st.running[k] {
				schedule(k, false, stepRunExitHold)
			}
		}
	}, func(a, b rawState) bool {
		return a.chatRunning == b.chatRunning && maps.Equal(a.running, b.running)
	})
	return shown
}

func stepRunningMap(items []*Item, track bool) map[string]bool {
	m := make(map[string]bool)
	for _, it := range items {
		if track {
			it.Rev.Get()
		}
		if !it.Done {
			m[stepGroupKey(it)] = true
		}
	}
	return m
}

func renderToolDetail(it *Item, opts *StreamViewOptions) {
	v := it.View()
	font := opts.codeFont()
	ui.Column().Style(s.Gap(Space2)).Children(func() {
		builtin := it.IsBuiltinTool()
		showDiffs := !builtin && !it.Failed && len(it.Pictures) == 0 && len(it.ToolDiffs) > 0
		if showDiffs {
			v.EnsureToolDiffs(it, font)
		}
		diffLines := renderToolLocationHeader(it, v, builtin, showDiffs, opts)
		switch {
		case it.Failed && (!builtin || it.Tool != "shell"):
		case builtin && it.Tool == "shell":
			renderShellCommand(v, opts)
		case len(it.Pictures) > 0 && (!builtin || it.Tool == "read"):
			if opts.RenderPictures != nil {
				opts.RenderPictures(it.Pictures, false)
			}
		case builtin && it.Tool == "read":
			renderToolFileContent(it, v, opts)
		case builtin && it.VerbKey() == "overwrite":
			renderOverwritten(v, opts)
		case builtin && (it.Tool == "write" || it.Tool == "edit"):
			renderDiffBody(it, v, opts)
		case showDiffs:
			renderToolDiffsBody(it, v, diffLines, opts)
		case builtin && it.Tool == "subagent":
		default:
			if it.Args != "" {
				ui.Text(Truncate(it.Args, bodyRunes)).Selectable().
					Style(s.FontSize(CaptionSize), s.TextColor(s.Palette.TextMuted))
			}
		}
		if it.Result != "" &&
			(it.Failed || (builtin && (it.Tool == "shell" || it.Tool == "subagent")) || !builtin) {
			color := s.Palette.Text
			if it.Failed && (!builtin || it.Tool != "shell") {
				color = s.Palette.Danger
			}
			renderShellOutput(Truncate(it.Result, outputRunes), color, opts)
		}
	})
}

func renderToolLocationHeader(
	it *Item, v *CallView, builtin, showDiffs bool, opts *StreamViewOptions,
) map[string]int {
	cwd := opts.Cwd
	if builtin && v.Args.Path != "" {
		path := ToolLocationLabel(cwd, it.Tool, v)
		line := 0
		if it.Tool == "read" && v.Window.Start >= 1 {
			line = v.Window.Start
		}
		renderToolPath(path, ResolveToolPath(cwd, v.Args.Path), line, opts)
		return nil
	}
	if len(it.Locations) == 0 {
		return nil
	}
	var diffPaths map[string]bool
	var diffLines map[string]int
	if showDiffs {
		diffPaths = make(map[string]bool, len(it.ToolDiffs))
		for i := range min(len(v.Diffs), len(it.ToolDiffs)) {
			if p := it.ToolDiffs[i].Path; p != "" {
				diffPaths[ResolveToolPath(cwd, p)] = true
			}
		}
	}
	var locs []protocol.ToolLocation
	for _, loc := range it.Locations {
		target := ResolveToolPath(cwd, loc.Path)
		if diffPaths[target] {
			if loc.Line == 0 || diffLines[target] == loc.Line {
				continue
			}
			if diffLines[target] == 0 {
				if diffLines == nil {
					diffLines = make(map[string]int)
				}
				diffLines[target] = loc.Line
				continue
			}
		}
		locs = append(locs, loc)
	}
	if len(locs) == 0 {
		return diffLines
	}
	ui.Row().Style(s.Wrap(true), s.Gap(Space1)).Children(func() {
		for _, loc := range locs {
			renderToolPath(
				ToolPathLabel(cwd, loc.Path, loc.Line),
				ResolveToolPath(cwd, loc.Path), loc.Line, opts,
			)
		}
	})
	return diffLines
}

func renderToolDiffsBody(
	it *Item, v *CallView, diffLines map[string]int, opts *StreamViewOptions,
) {
	cwd := opts.Cwd
	for i, d := range v.Diffs {
		if i < len(it.ToolDiffs) && it.ToolDiffs[i].Path != "" {
			target := ResolveToolPath(cwd, it.ToolDiffs[i].Path)
			line := diffLines[target]
			renderToolPath(ToolPathLabel(cwd, it.ToolDiffs[i].Path, line), target, line, opts)
		}
		renderDiffBox([]*editor.DiffState{d}, opts)
	}
}

func renderToolPath(label, target string, line int, opts *StreamViewOptions) {
	if opts.OnOpenFile == nil {
		ui.Text(label).Style(s.FontSize(CaptionSize), s.TextColor(s.Palette.TextMuted))
		return
	}
	ui.ButtonBase().Style(toolPathBtnStyle).Label(label).Tooltip("在文件面板中打开").
		OnClick(func() { opts.OnOpenFile(target, line) }).
		Children(func() {
			ui.Text(label).Style(s.FontSize(CaptionSize), s.TextColor(s.Palette.Accent))
		})
}

func renderDiffBody(it *Item, v *CallView, opts *StreamViewOptions) {
	edit := it.Tool == "edit"
	if edit {
		v.EnsureEdits()
		if !it.Done || len(v.Starts) != len(v.Edits) {
			return
		}
		if DeleteOnly(v.Edits) {
			renderDeletedRows(v.Args, v.Starts, opts)
			return
		}
	}
	if v.Diffs == nil {
		v.Diffs = buildToolDiffs(it.Tool, v, opts.codeFont())
	}
	if len(v.Diffs) == 0 {
		return
	}
	renderDiffBox(v.Diffs, opts)
	if msg := TruncatedNote(v.Args.Content); !edit && msg != "" {
		ui.Text(msg).Style(s.FontSize(CaptionSize), s.TextColor(s.Palette.TextMuted))
	}
}

func buildToolDiffs(tool string, v *CallView, font editor.Font) []*editor.DiffState {
	if tool == "edit" {
		return []*editor.DiffState{EditPatch(v.Args.Path, v.Edits, v.Starts, font)}
	}
	if v.Args.Content == "" {
		return nil
	}
	return []*editor.DiffState{FileDiff(v.Args.Path, "", HeadLines(v.Args.Content, DiffLines), font)}
}

func renderDiffBox(ds []*editor.DiffState, opts *StreamViewOptions) {
	ct, cf := opts.codeTheme(), opts.codeFont()
	for _, d := range ds {
		d.Theme, d.Font = ct, cf
	}
	boxedCode(func() {
		for _, d := range ds {
			editor.DiffView(d).Style(s.Width(s.Fill))
		}
	})
}

func renderCodeBox(st *editor.State, opts *StreamViewOptions) {
	st.Theme, st.Font = opts.codeTheme(), opts.codeFont()
	boxedCode(func() {
		ui.Column().Style(s.Padding(Space2, Space3)).Children(func() {
			editor.View(st).Style(s.Width(s.Fill))
		})
	})
}

func boxedCode(body func()) {
	ui.Column().Style(
		s.Background(TokenSurfaceCode), s.Radius(RadiusMD), s.Overflow(s.Clip),
	).Children(func() {
		scrolledStep(body)
	})
}

func renderToolFileContent(it *Item, v *CallView, opts *StreamViewOptions) {
	w := v.Window
	if w.Start < 1 || w.End < w.Start {
		if it.Result != "" {
			ui.Text(it.Result).Selectable().Style(
				s.FontSize(CaptionSize), s.TextColor(s.Palette.TextMuted),
			)
		}
		return
	}
	if v.Code == nil {
		text := strings.TrimSuffix(HeadLines(it.Result, w.End-w.Start+1), "\n")
		v.Code = ReadOnlyCode(text, editor.LanguageFor(v.Args.Path), opts.codeFont(), "文件内容")
	}
	renderCodeBox(v.Code, opts)
}

func renderOverwritten(v *CallView, opts *StreamViewOptions) {
	font := opts.codeFont()
	if v.Old != nil {
		if v.Diffs == nil {
			v.Diffs = []*editor.DiffState{FileDiff(v.Args.Path, *v.Old, v.Args.Content, font)}
		}
		renderDiffBox(v.Diffs, opts)
		return
	}
	if v.Code == nil {
		head := strings.TrimSuffix(HeadLines(v.Args.Content, DiffLines), "\n")
		v.Code = ReadOnlyCode(head, editor.LanguageFor(v.Args.Path), font, "写入的内容")
	}
	renderCodeBox(v.Code, opts)
	if msg := TruncatedNote(v.Args.Content); msg != "" {
		ui.Text(msg).Style(s.FontSize(CaptionSize), s.TextColor(s.Palette.TextMuted))
	}
}

func renderShellCommand(v *CallView, opts *StreamViewOptions) {
	font := opts.codeFont()
	if v.Code == nil {
		v.Code = ReadOnlyCode(v.Args.Command, editor.LanguageNamed("bash"), font, "命令")
	}
	v.Code.Theme, v.Code.Font = opts.codeTheme(), font
	ui.Row().Style(
		s.Align(s.Start), s.Padding(Space2, Space3),
		s.Background(TokenSurfaceCode), s.Radius(RadiusMD),
	).Children(func() {
		ui.Text("$").Style(
			s.Font(opts.codeFontFamily()), s.FontSize(font.Size), s.TextColor(s.Palette.TextMuted),
		)
		editor.View(v.Code).Style(s.Grow(1), s.MinWidth(0))
	})
}

func renderShellOutput(text string, color s.Color, opts *StreamViewOptions) {
	font := opts.codeFont()
	scrolledStep(func() {
		ui.Text(strings.TrimRight(text, "\n")).Selectable().Style(
			s.Font(opts.codeFontFamily()), s.FontSize(font.Size), s.TextColor(color),
			s.Padding(0, Space3, 0, 0),
		)
	})
}

func renderDeletedRows(args ToolArgs, starts []int, opts *StreamViewOptions) {
	font := opts.codeFont()
	fontFamily := opts.codeFontFamily()
	mono := func(text string, extra ...s.Attr) ui.Element {
		return ui.Text(text).Style(
			s.Font(fontFamily), s.FontSize(font.Size), s.Of(extra...),
		)
	}
	ui.Column().Style(s.Radius(RadiusMD), s.Overflow(s.Clip)).Children(func() {
		scrolledStep(func() {
			for _, i := range InFileOrder(starts) {
				for j, line := range TextLines(args.Edits[i].OldText) {
					ui.Row().Style(
						s.MinHeight(deletedRowMinH), s.Gap(Space2), s.Padding(0, Space2),
						s.Background(BannerBg(s.Palette.Danger)),
					).Children(func() {
						mono(
							strconv.Itoa(starts[i]+j),
							s.TextColor(s.Palette.Danger),
							s.Width(deletedLineNumW),
							s.TextAlign(s.End),
						)
						mono("-", s.TextColor(s.Palette.Danger))
						mono(line, s.Grow(1), s.MinWidth(0)).Selectable()
					})
				}
			}
		})
	})
}
