package gui

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// copiedFor 是点复制后，按钮显示“已复制”的时长。
const copiedFor = 1500 * time.Millisecond

const (
	userTop       = space3 + 2
	userFolded    = 300
	userFoldLines = 8
	userBubblePad = space4
	userFade      = 28
)

// block 构建一组显示项：用户消息（含其触发的技能）为靠右气泡，其余是一次 run 的输出。
func (a *App) block(c *ui.Context, t *ui.Theme, b block, final bool) {
	if it := b.items[0]; it.kind == itemUser {
		a.userMessage(c, t, it, b.items[1:])
		return
	}
	a.reply(c, t, b.items, final)
}

// reply 构建一次 run 的全部输出，悬停在已完成回复上时在末尾显示时间与复制操作。
func (a *App) reply(c *ui.Context, t *ui.Theme, items []*item, final bool) {
	col := ui.Column(c)
	shown := col.Hovered() && final
	var text string
	var at time.Time
	if shown {
		text, at = replyText(items)
	}
	col.Children(func() {
		ui.Column(c).Gap(space2 + 2).Children(func() {
			for _, p := range parts(items) {
				ui.Column(c.Key(p[0].id)).Children(func() { a.part(c, t, p) })
			}
		})
		a.assistantActions(c, t, items[0], at, text, shown)
	})
}

func (a *App) part(c *ui.Context, t *ui.Theme, items []*item) {
	it := items[0]
	switch it.kind {
	case itemAssistant:
		a.showItemMarkdown(c, it)
	case itemThinking, itemTool:
		a.stepGroup(c, t, items)
	case itemNotice:
		ui.Text(c, it.text).FontSize(uiSize).TextColor(t.TextMuted).Selectable()
	case itemCompaction:
		a.compaction(c, t, it)
	case itemSkill:
		a.skillRow(c, t, it)
	}
}

func (a *App) showItemMarkdown(c *ui.Context, it *item) {
	ch := a.current
	o := &a.mdNote
	if it.kind == itemAssistant {
		o = &a.md
	}
	a.useMarkdown(o, &ch.mdImages, &it.anchor, ch.cwd, &it.mermaid, nil)
	if it.done {
		markdown.View(c, it.text, o)
	} else {
		markdown.Stream(c, it.text, o)
	}
}

// compaction 画上下文压缩：进行中是转动的指示器，完成后是居中分割线（可展开摘要）。
func (a *App) compaction(c *ui.Context, t *ui.Theme, it *item) {
	if !it.done {
		ui.Row(c).Justify(ui.Center).AlignItems(ui.Center).Gap(space2).Padding(space2, 0).
			Children(func() {
				loading.Ring(c, loading.Options{Size: iconSM, Color: t.TextMuted}).Shrink(0)
				ui.Text(c, "正在压缩上下文").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
			})
		return
	}
	p := ui.CollapsibleBase(c, &it.open)
	p.Trigger.Justify(ui.Center).AlignItems(ui.Center).Gap(space2).Padding(space2, 0).
		Label("已压缩较早的对话").Children(func() {
		ui.Box(c).Grow(1).Height(1).Background(borderSubtle(t))
		ui.Text(c, "已压缩较早的对话").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Rotate(90 * p.Progress())
		ui.Box(c).Grow(1).Height(1).Background(borderSubtle(t))
	})
	p.Panel(func() {
		scrolledPanelBody(c, t, false, func() { a.showItemMarkdown(c, it) })
	})
}

func (a *App) skillRow(c *ui.Context, t *ui.Theme, it *item) {
	expandable(c, t, &it.open, "已载入技能 "+it.skill, false, func() {
		ui.Text(c, "已载入技能").FontSize(uiSize).TextColor(t.TextMuted).SingleLine()
		ui.Text(c, it.skill).FontSize(uiSize).SingleLine()
	}, func() {
		scrolledPanelBody(c, t, false, func() { a.showItemMarkdown(c, it) })
	})
}

func (a *App) userMessage(c *ui.Context, t *ui.Theme, it *item, skills []*item) {
	ui.Column(c).Padding(userTop, 0, 0).Children(func() {
		col := ui.Column(c).AlignItems(ui.End).Gap(space1 + 2)
		hovered := col.Hovered()
		col.Children(func() {
			if len(it.pictures) > 0 {
				ui.Row(c).Wrap().Gap(space2).Justify(ui.End).MaxWidth(bubbleWidth).Children(func() {
					for _, p := range it.pictures {
						a.userPicture(c, t, p)
					}
				})
			}
			if it.text != "" {
				userBubble(c, t, it)
			}
			if len(skills) > 0 {
				panels := make([]ui.CollapsibleParts, len(skills))
				ui.Row(c).Wrap().Gap(space1).Justify(ui.End).MaxWidth(bubbleWidth).Children(func() {
					for i, sk := range skills {
						panels[i] = a.skillPill(c, t, sk)
					}
				})
				for i, sk := range skills {
					p := panels[i]
					if sk.open || p.Progress() > 0 {
						ui.Column(c.Key(sk.id)).MaxWidth(bubbleWidth).Children(func() {
							p.Panel(func() {
								scrolledPanelBody(c, t, false, func() { a.showItemMarkdown(c, sk) })
							})
						})
					}
				}
			}
			a.userActions(c, t, it, hovered && it.done)
		})
	})
}

func (a *App) skillPill(c *ui.Context, t *ui.Theme, sk *item) ui.CollapsibleParts {
	p := ui.CollapsibleBase(c.Key(sk.id), &sk.open)
	trigger := p.Trigger.Height(controlHeightSM).
		Padding(0, space1+2).Radius(radiusSM).
		Center().Gap(space1).
		Label("已载入技能 /" + sk.skill).Tooltip("查看已载入的技能内容")
	switch {
	case sk.open:
		trigger.Background(fillSubtle(t))
	case trigger.Hovered():
		trigger.Background(fillHover(t))
	}
	trigger.Children(func() {
		ui.Text(c, "已载入技能 /"+sk.skill).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Rotate(90 * p.Progress())
	})
	return p
}

// userBubble 画用户消息的文字气泡：超过 userFolded 字或 userFoldLines 行时折叠并底部渐隐。
func userBubble(c *ui.Context, t *ui.Theme, it *item) {
	fill := fillSubtle(t).Over(surfaceCanvas(t))
	bubble := ui.Column(c).Gap(space1+2).Padding(space2+2, userBubblePad).
		Radius(radiusLG).Background(fill).MaxWidth(bubbleWidth)
	bubble.Children(func() {
		tooLong := len([]rune(it.text)) > userFolded || lineCount(it.text) > userFoldLines
		if !tooLong {
			ui.Text(c, it.text).Selectable().FontSize(bodySize)
			return
		}
		text, label, tip := it.text, "收起", "收起这条消息"
		if !it.open {
			text, label, tip = foldText(it.text, userFolded, userFoldLines), "显示更多", "展开这条消息"
		}
		textBox := ui.Column(c)
		textBox.Children(func() {
			ui.Text(c, text).Selectable().FontSize(bodySize)
			if !it.open {
				fade := ui.Box(c).Absolute().Left(-userBubblePad).Right(-userBubblePad).
					Bottom(0).Height(userFade).PassThrough()
				fade.LinearGradient(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
					{Color: transparentOf(fill), At: 0},
					{Color: fill, At: 1},
				}})
			}
		})
		textButton(c, t, label, tip, func() { it.open = !it.open }).
			AlignSelf(ui.Start).Padding(0, 0)
	})
}

func foldText(s string, maxRunes, maxLines int) string {
	lines := stringsLimitLines(s, maxLines)
	return truncate(lines, maxRunes)
}

func stringsLimitLines(s string, maxLines int) string {
	out := s
	count := 0
	for i := range s {
		if s[i] == '\n' {
			count++
			if count >= maxLines {
				return s[:i] + "…"
			}
		}
	}
	return out
}

func (a *App) userActions(c *ui.Context, t *ui.Theme, it *item, shown bool) {
	ui.Row(c).Height(barButton).AlignItems(ui.Center).Gap(space1 / 2).Children(func() {
		if !shown {
			return
		}
		if !it.at.IsZero() {
			ui.Text(c, since(it.at)).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().
				Padding(0, space1, 0, 0).Tooltip(it.at.Local().Format("2006-01-02 15:04:05"))
		}
		if it.text == "" {
			return
		}
		copyActionButton(c, t, it, it.text)
		iconButton(c.Key("reuse"), t, pencilIcon, "填入输入框", actionButton, func() {
			a.current.input = it.text
			a.current.focusInput = true
		})
	})
}

func (a *App) assistantActions(
	c *ui.Context, t *ui.Theme, first *item, at time.Time, text string, shown bool,
) {
	ui.Row(c).Height(barButton).AlignItems(ui.Center).Gap(space1 / 2).Children(func() {
		if !shown {
			return
		}
		if !at.IsZero() {
			ui.Text(c, since(at)).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().
				Padding(0, space1, 0, 0).Tooltip(at.Local().Format("2006-01-02 15:04:05"))
		}
		if text != "" {
			copyActionButton(c, t, first, text)
		}
	})
}

func copyActionButton(c *ui.Context, t *ui.Theme, it *item, text string) {
	glyph, label := copyIcon, "复制"
	if left := copiedFor - time.Since(it.copiedAt); left > 0 {
		glyph, label = checkIcon, "已复制"
		c.After(left)
	}
	iconButton(c.Key("copy"), t, glyph, label, actionButton, func() {
		mygo.Clipboard.WriteText(text)
		it.copiedAt = time.Now()
	})
}

func since(at time.Time) string {
	s := ago(at)
	if s == "刚刚" {
		return s
	}
	return s + "前"
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}
