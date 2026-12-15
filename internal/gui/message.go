package gui

import (
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// copiedFor 是点复制后，按钮显示“已复制”的时长。
const copiedFor = 1500 * time.Millisecond

var actionFadeIn = ui.Animation{Duration: 150 * time.Millisecond, NonMotion: true}

const (
	userTop       = space3 + 2
	userFolded    = 300
	userFoldLines = 8
	userBubblePad = space4
	userFade      = 28
)

var (
	hoverActionsStyle = s.Of(
		s.Height(barButton), s.Align(s.Center), s.Gap(space1/2),
		ui.Animate(&ui.Transition{Animation: actionFadeIn}),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
	)
	skillPillStyle = s.Of(
		s.Height(controlHeightSM), s.Padding(0, space1+2), s.Radius(radiusSM),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(space1),
		s.Hover(s.Background(tokenFillHover)),
	)
)

// blockView 构建一组显示项：用户消息（含其触发的技能）为靠右气泡，系统事件独立渲染，
// 其余是一次 run 的输出。
func (a *App) blockView(ch *chat, cb *chatBlock, hideActions func() bool) {
	items := cb.itemsSig.Peek()
	if len(items) == 0 {
		return
	}
	if items[0].kind == itemUser {
		a.userMessage(ch, cb)
		return
	}
	if !cb.isReply {
		a.part(ch, cb.itemsSig)
		return
	}
	a.reply(ch, cb, hideActions)
}

// replyGroup 是一次回复中连续步骤或单个正文项的稳定分组句柄；
// 追加新步骤时只更新组内 itemsSig，避免重建已展开的工具卡片。
type replyGroup struct {
	id       int
	itemsSig *ui.Signal[[]*item]
}

// reply 构建一次 run 的全部输出；当运行态尾项接管槽位时暂不画操作栏，
// 结束后悬停在回复上时显示时间与复制操作。
func (a *App) reply(ch *chat, cb *chatBlock, hideActions func() bool) {
	byID := map[int]*replyGroup{}
	var order []*replyGroup
	buildGroups := func(items []*item) ([]*replyGroup, bool) {
		raw := parts(items)
		next := make([]*replyGroup, len(raw))
		seen := make(map[int]bool, len(raw))
		for i, p := range raw {
			id := p[0].id
			seen[id] = true
			g := byID[id]
			if g == nil {
				g = &replyGroup{id: id, itemsSig: ui.NewSignalFunc(p, slices.Equal)}
				byID[id] = g
			} else {
				g.itemsSig.Set(p)
			}
			next[i] = g
		}
		for id := range byID {
			if !seen[id] {
				delete(byID, id)
			}
		}
		if slices.Equal(order, next) {
			return order, false
		}
		order = next
		return next, true
	}
	initial, _ := buildGroups(cb.itemsSig.Peek())
	groupList := ui.NewSignalFunc(initial, nil)
	ui.WatchFunc(cb.itemsSig.Get, func(items, _ []*item) {
		if next, changed := buildGroups(items); changed {
			groupList.Set(next)
		}
	}, nil)

	ui.Column().Group().Children(func() {
		ui.Column().Style(s.Gap(space2 + 2)).Children(func() {
			ui.For(groupList, func(g *replyGroup) int { return g.id }, func(g *replyGroup) {
				ui.Column().Key(g.id).Children(func() {
					a.part(ch, g.itemsSig)
				})
			})
		})
		ui.Show(func() bool { return !hideActions() }, func() {
			a.assistantActions(cb)
		})
	})
}

func (a *App) part(ch *chat, itemsSig *ui.Signal[[]*item]) {
	items := itemsSig.Peek()
	if len(items) == 0 {
		return
	}
	it := items[0]
	switch it.kind {
	case itemAssistant:
		a.showItemMarkdown(ch, it)
	case itemThinking, itemTool:
		a.stepGroup(ch, itemsSig)
	case itemNotice:
		ui.Text(it.textSig).Style(s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted)).Selectable()
	case itemCompaction:
		a.compaction(ch, it)
	case itemSkill:
		a.skillRow(ch, it)
	}
}

func (a *App) showItemMarkdown(ch *chat, it *item) {
	base := &a.mdNote
	if it.kind == itemAssistant {
		base = &a.md
	}
	var view *markdown.ViewElement
	opts := a.makeMarkdownOptions(base, &ch.mdImages, it.anchorSig, ch.cwd, &it.mermaid, nil, nil,
		func() *markdown.ViewElement { return view })
	if it.kind == itemAssistant && !it.doneSig.Peek() {
		if it.streamRendered {
			opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
		}
		it.streamRendered = true
	}
	view = markdown.Stream(it.textSig, it.doneSig, opts)
}

// compaction 画上下文压缩：进行中是滑动加载指示器，完成后是居中分割线（可展开摘要）。
func (a *App) compaction(ch *chat, it *item) {
	ui.Show(func() bool { return !it.doneSig.Get() }, func() {
		ui.Row().Style(
			s.Justify(s.Center), s.Align(s.Center), s.Gap(space2), s.Padding(space2, 0),
		).Children(func() {
			loading.Slide(loading.Options{Size: iconSM, Color: s.Palette.TextMuted}).
				Style(s.NoShrink(true))
			ui.Text("正在压缩上下文").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
	ui.Show(it.doneSig, func() {
		p := ui.CollapsibleBase(it.openSig)
		p.Trigger.Style(
			s.Justify(s.Center), s.Align(s.Center), s.Gap(space2), s.Padding(space2, 0),
		).Label("已压缩较早的对话").OnChange(func() {
			if ch.listEl != nil {
				ch.listEl.HoldPlace()
			}
		}).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(tokenBorderSubtle))
			ui.Text("已压缩较早的对话").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
			ui.Icon(chevronIcon).Style(
				s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), chevronAnimAttr,
				s.Rotate(func() float32 {
					if it.openSig.Get() {
						return 90
					}
					return 0
				}),
			)
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(tokenBorderSubtle))
		})
		p.Panel(func(panel ui.Element) {
			panel.Style(collapsiblePanelAttr)
			scrolledPanelBody(false, func() { a.showItemMarkdown(ch, it) })
		})
	})
}

func (a *App) skillRow(ch *chat, it *item) {
	expandable(ch, it.openSig, "已载入技能 "+it.skill, false, func() {
		ui.Text("已载入技能").Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Text(it.skill).Style(s.FontSize(uiSize), s.SingleLine(true))
	}, func() {
		scrolledPanelBody(false, func() { a.showItemMarkdown(ch, it) })
	})
}

func (a *App) userMessage(ch *chat, cb *chatBlock) {
	items := cb.itemsSig.Peek()
	it := items[0]
	skills := ui.NewMemoFunc(func() []*item {
		all := cb.itemsSig.Get()
		if len(all) <= 1 {
			return nil
		}
		return all[1:]
	}, nil)
	ui.Column().Style(s.Padding(userTop, 0, 0, 0)).Children(func() {
		ui.Column().Group().Style(s.Align(s.End), s.Gap(space1+2)).Children(func() {
			ui.Show(func() bool {
				it.rev.Get()
				return len(it.pictures) > 0
			}, func() {
				ui.Row().Style(
					s.Wrap(true), s.Gap(space2), s.Justify(s.End), s.MaxWidth(bubbleWidth),
				).Children(func() {
					ui.Dynamic(func() {
						it.rev.Get()
						for _, p := range it.pictures {
							a.userPicture(p)
						}
					})
				})
			})
			ui.Show(func() bool { return it.textSig.Get() != "" }, func() {
				userBubble(ch, it)
			})
			ui.Show(func() bool { return len(skills.Get()) > 0 }, func() {
				ui.Row().Style(
					s.Wrap(true), s.Gap(space1), s.Justify(s.End), s.MaxWidth(bubbleWidth),
				).Children(func() {
					ui.For(skills, func(sk *item) int { return sk.id }, func(sk *item) {
						a.skillPillTrigger(ch, sk)
					})
				})
				ui.For(skills, func(sk *item) int { return sk.id }, func(sk *item) {
					ui.Show(sk.openSig, func() {
						ui.Column().Key(sk.id).Style(
							s.MaxWidth(bubbleWidth), s.NoShrink(true), collapsiblePanelAttr,
						).Children(func() {
							scrolledPanelBody(false, func() { a.showItemMarkdown(ch, sk) })
						})
					})
				})
			})
			a.userActions(ch, it)
		})
	})
}

func (a *App) skillPillTrigger(ch *chat, sk *item) {
	ui.ButtonBase().Key(sk.id).Style(skillPillStyle, s.When(sk.openSig, s.Background(tokenFillSubtle))).
		Label("已载入技能 /" + sk.skill).Tooltip("查看已载入的技能内容").
		OnClick(func() {
			if ch.listEl != nil {
				ch.listEl.HoldPlace()
			}
			sk.openSig.Set(!sk.openSig.Peek())
		}).Children(func() {
		ui.Text("已载入技能 /"+sk.skill).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Icon(chevronIcon).Style(
			s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), chevronAnimAttr,
			s.Rotate(func() float32 {
				if sk.openSig.Get() {
					return 90
				}
				return 0
			}),
		)
	})
}

// userBubble 画用户消息的文字气泡：超过 userFolded 字或 userFoldLines 行时折叠并底部渐隐。
func userBubble(ch *chat, it *item) {
	c := ui.Current()
	bubbleFill := func() s.Color {
		t := c.Theme()
		return fillSubtle(t).Over(surfaceCanvas(t))
	}
	tooLong := func() bool {
		txt := it.textSig.Get()
		return utf8.RuneCountInString(txt) > userFolded || lineCount(txt) > userFoldLines
	}
	ui.Column().Style(
		s.Gap(space1+2), s.Padding(space2+2, userBubblePad),
		s.Radius(radiusLG), s.Background(bubbleFill), s.MaxWidth(bubbleWidth),
	).Children(func() {
		ui.Show(tooLong, func() {
			display := func() string {
				txt := it.textSig.Get()
				if it.openSig.Get() {
					return txt
				}
				return foldText(txt, userFolded, userFoldLines)
			}
			label := func() string {
				if it.openSig.Get() {
					return "收起"
				}
				return "显示更多"
			}
			tip := func() string {
				if it.openSig.Get() {
					return "收起这条消息"
				}
				return "展开这条消息"
			}
			ui.Column().Children(func() {
				ui.Text(display).Selectable().Style(s.FontSize(bodySize))
				ui.Show(func() bool { return !it.openSig.Get() }, func() {
					ui.Box().Style(
						s.Position(s.Absolute), s.Left(-userBubblePad), s.Right(-userBubblePad),
						s.Bottom(0), s.Height(userFade),
						s.Dynamic(func() s.Attr {
							fill := bubbleFill()
							return ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
								{Color: fill.Alpha(0), At: 0},
								{Color: fill, At: 1},
							}})
						}),
					).PassThrough(true)
				})
			})
			textButton(label, tip, func() {
				if ch.listEl != nil {
					ch.listEl.HoldPlace()
				}
				it.openSig.Set(!it.openSig.Peek())
			}).Style(s.AlignSelf(s.Start))
		}, func() {
			ui.Text(it.textSig).Selectable().Style(s.FontSize(bodySize))
		})
	})
}

func foldText(str string, maxRunes, maxLines int) string {
	lines := stringsLimitLines(str, maxLines)
	return truncate(lines, maxRunes)
}

func stringsLimitLines(str string, maxLines int) string {
	out := str
	count := 0
	for i := range str {
		if str[i] == '\n' {
			count++
			if count >= maxLines {
				return str[:i] + "…"
			}
		}
	}
	return out
}

func (a *App) userActions(ch *chat, it *item) {
	ui.Row().Style(hoverActionsStyle).Children(func() {
		ui.Show(it.doneSig, func() {
			if !it.at.IsZero() {
				ui.Text(func() string {
					a.clockTick.Get()
					return since(it.at)
				}).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.Padding(0, space1, 0, 0),
				).Tooltip(it.at.Local().Format("2006-01-02 15:04:05"))
			}
			ui.Show(func() bool { return it.textSig.Get() != "" }, func() {
				copyActionButton(func() string { return it.textSig.Peek() })
				iconButton(pencilIcon, "填入输入框", actionButton, func() {
					ch.setInput(it.textSig.Peek())
					ch.focusComposerNow()
				}).Key("refill-input")
			})
		})
	})
}

func (a *App) assistantActions(cb *chatBlock) {
	ui.Row().Key("assistant-actions").Style(hoverActionsStyle).Children(func() {
		info := ui.NewMemo(func() struct {
			hasText bool
			at      time.Time
		} {
			items := cb.itemsSig.Get()
			for _, it := range items {
				if it.kind == itemAssistant {
					it.textSig.Get()
					it.rev.Get()
				}
			}
			hasText, at := replySummary(items)
			return struct {
				hasText bool
				at      time.Time
			}{hasText, at}
		})
		ui.Show(func() bool { return !info.Get().at.IsZero() }, func() {
			ui.Text(func() string {
				a.clockTick.Get()
				return since(info.Get().at)
			}).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Padding(0, space1, 0, 0),
			).Tooltip(func() string { return info.Get().at.Local().Format("2006-01-02 15:04:05") })
		})
		ui.Show(func() bool { return info.Get().hasText }, func() {
			copyActionButton(func() string {
				text, _ := replyText(cb.itemsSig.Peek())
				return text
			})
		})
	})
}

// runStatus 作为列表统一尾项渲染加载动画与运行时长，与回复操作栏同高以便淡出后无缝交接。
// 运行中每秒更新一次时长（配合数字滚动过渡），淡出期间保留最后一次时长文案。
func (a *App) runStatus(ch *chat, alpha *ui.Animated) {
	c := ui.Current()
	elapsedText := ui.NewSignal(ch.lastRunText)
	visible := func() bool { return a.currentSig.Get() == ch && !a.showTasksSig.Get() }
	type runWatch struct {
		run     protocol.RunStateUpdate
		visible bool
	}
	ui.Watch(func() runWatch {
		return runWatch{run: ch.runSig.Get(), visible: visible()}
	}, func(st, _ runWatch) {
		if !st.run.Running {
			return
		}
		if st.run.Since.IsZero() {
			ch.lastRunText = ""
			elapsedText.Set("")
		} else if st.visible {
			ch.lastRunText = runTime(max(time.Since(st.run.Since), 0))
			elapsedText.Set(ch.lastRunText)
		}
	})
	ui.Effect(func() {
		r := ch.runSig.Get()
		if !r.Running || r.Since.IsZero() || !visible() {
			return
		}
		var cancel func()
		var tick func()
		tick = func() {
			d := max(time.Since(r.Since), 0)
			ch.lastRunText = runTime(d)
			elapsedText.Set(ch.lastRunText)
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

	ui.Row().Key("run-status").Style(
		s.Height(barButton), s.Align(s.Center), s.Gap(space2), ui.LiveOpacity(alpha),
	).IgnoreInput(func() bool { return !ch.runSig.Get().Running }).Children(func() {
		loading.Eclipse(loading.Options{Size: iconXS, Color: s.Palette.TextMuted}).Label(
			func() string {
				if ch.runSig.Get().Running {
					return "运行中"
				}
				return ""
			},
		)
		ui.Show(func() bool { return elapsedText.Get() != "" }, func() {
			ui.Text(elapsedText).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
}

func runTime(d time.Duration) string {
	switch sec := int(d.Seconds()); {
	case sec < 60:
		return fmt.Sprintf("%d 秒", sec)
	case sec < 3600:
		return fmt.Sprintf("%d 分 %02d 秒", sec/60, sec%60)
	default:
		return fmt.Sprintf("%d 小时 %02d 分", sec/3600, sec%3600/60)
	}
}

func copyActionButton(getText func() string) {
	c := ui.Current()
	copied := ui.NewSignal(false)
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	glyph := func() *ui.SVG {
		if copied.Get() {
			return checkIcon
		}
		return copyIcon
	}
	label := func() string {
		if copied.Get() {
			return "已复制"
		}
		return "复制"
	}
	iconButton(glyph, label, actionButton, func() {
		mygo.Clipboard.WriteText(getText())
		copied.Set(true)
		if cancel != nil {
			cancel()
		}
		cancel = c.After(copiedFor, func() { copied.Set(false) })
	}).Key("copy-action")
}

func since(at time.Time) string {
	str := ago(at)
	if str == "刚刚" {
		return str
	}
	return str + "前"
}

// replySummary 仅判断回复是否含非空正文并取最后一段非空正文的时间戳，与 replyText 口径一致。
func replySummary(items []*item) (hasText bool, at time.Time) {
	for _, it := range items {
		if it.kind == itemAssistant && it.text != "" {
			hasText = true
			at = it.at
		}
	}
	return hasText, at
}

func truncate(str string, n int) string {
	if len(str) <= n {
		return str
	}
	count := 0
	for i := range str {
		if count == n {
			return str[:i] + "…"
		}
		count++
	}
	return str
}
