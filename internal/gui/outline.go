package gui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	outlineReplyRunes   = 240
	outlineFadeDuration = 150 * time.Millisecond
)

// outline 是一个会话的大纲：消息区左缘的圆点轨道，悬停或键盘浏览时在右侧浮出预览卡片。
type outline struct {
	older       []prompt       // 查到的、前面还没加载进对话的更早的提问，正序
	fetched     bool           // 已经去查过更早的提问
	open        bool           // 键盘导航预览模式是否展开，支持 ⌘⇧O 切换
	gen         int            // 重建对话后递增，用来丢弃在途的旧查询
	nav         listNav        // 键盘导航与指针仲裁状态
	needFocus   bool           // 打开键盘模式后，下一帧把焦点切到预览卡片
	lastCurrent int            // 上次跟踪的当前轮次索引+1，0 表示尚未记录
	scroll      ui.ScrollState // 圆点轨道滚动状态
	panel       ui.Handle      // 键盘预览卡片句柄
}

// prompt 是大纲里的一条提问：已加载进对话的有显示项 ID，从历史里查到的只有记录序号。
type prompt struct {
	id    int
	seq   int64
	text  string
	reply string
	at    time.Time
	row   int // 已加载的提问在消息列表里的行号；未加载的为 -1
}

// hasOutline 报告会话是否值得有大纲：至少两条提问，或前面还有没加载的记录。
func (ch *chat) hasOutline() bool {
	users := 0
	for _, it := range ch.items {
		if it.kind == itemUser {
			users++
		}
	}
	return users >= 2 || ch.oldest > 1
}

// toggleOutline 切换大纲的键盘浏览模式，打开时请求把焦点与滚动切到当前轮次。
func (ch *chat) toggleOutline() {
	if !ch.hasOutline() {
		ch.outline.open = false
		return
	}
	o := &ch.outline
	o.open = !o.open
	if o.open {
		o.nav = listNav{index: -1, moved: true, pointer: noPointer}
		o.needFocus = true
	}
}

// outlinePrompts 列出大纲里的提问：先是还没加载的更早的，再是对话里的。查到之后又加载进来的，
// 由对话里的那份取代，所以加载更早的记录不改变条数与顺序。
func (ch *chat) outlinePrompts(blocks []block) []prompt {
	var out []prompt
	for _, p := range ch.outline.older {
		if p.seq < ch.oldest {
			out = append(out, p)
		}
	}
	lastIdx := len(out) - 1
	for i, b := range blocks {
		if it := b.items[0]; it.kind == itemUser {
			out = append(out, prompt{
				id:   it.id,
				seq:  it.seq,
				text: promptLine(it.text, len(it.pictures) > 0),
				at:   it.at,
				row:  i,
			})
			lastIdx = len(out) - 1
			continue
		}
		if lastIdx >= 0 {
			if reply := blockReplyPreview(b); reply != "" {
				out[lastIdx].reply = reply
			}
		}
	}
	return out
}

func blockReplyPreview(b block) string {
	for i := len(b.items) - 1; i >= 0; i-- {
		it := b.items[i]
		if it.kind == itemAssistant && strings.TrimSpace(it.text) != "" {
			return replyPreview(it.text)
		}
	}
	return ""
}

// olderPrompts 把历史里查到的用户消息排成大纲里的条目。
func olderPrompts(entries []protocol.UserMessageSummary) []prompt {
	out := make([]prompt, 0, len(entries))
	for _, e := range entries {
		out = append(out, prompt{
			seq:   e.Seq,
			text:  promptLine(e.Text, e.Images),
			reply: replyPreview(e.Reply),
			at:    e.At,
			row:   -1,
		})
	}
	return out
}

// promptLine 是提问在大纲里的一行：文字的第一行；没有文字时，有图片是“[图片]”。
func promptLine(text string, pictures bool) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	switch {
	case line != "":
		return truncate(line, 80)
	case pictures:
		return "[图片]"
	}
	return "（无文字）"
}

var markdownInlineReplacer = strings.NewReplacer("`", "", "**", "", "__", "")

// replyPreview 将助手回复压平为单段可读摘要，去除代码块围栏与常见 Markdown 标记。
func replyPreview(text string) string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			continue
		}
		if clean := stripMarkdownLine(trimmed); clean != "" {
			lines = append(lines, clean)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return truncate(strings.Join(strings.Fields(strings.Join(lines, " ")), " "), outlineReplyRunes)
}

func stripMarkdownLine(line string) string {
	line = strings.TrimLeft(line, "#> \t")
	for _, prefix := range []string{"- ", "* ", "+ "} {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			line = rest
			break
		}
	}
	if i := 0; len(line) > 0 && line[0] >= '0' && line[0] <= '9' {
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i > 0 && i+1 < len(line) && (line[i] == '.' || line[i] == ')') && line[i+1] == ' ' {
			line = line[i+2:]
		}
	}
	return strings.TrimSpace(markdownInlineReplacer.Replace(line))
}

func outlineTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	local := at.Local()
	now := time.Now().Local()
	y1, m1, d1 := local.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return local.Format("15:04")
	case y1 == y2:
		return local.Format("01-02 15:04")
	default:
		return local.Format("2006-01-02")
	}
}

// currentPrompt 是视野顶端所在的提问：行号不超过列表第一个可见行的最后一条，没有时为 -1。
func currentPrompt(prompts []prompt, first int) int {
	current := -1
	for i, p := range prompts {
		if p.row >= 0 && p.row <= first {
			current = i
		}
	}
	return current
}

// fetchOlder 在后台查出更早的提问，每次重建对话后只查一次：更早的记录不会再变，
// 向上翻页时由 outlinePrompts 滤掉已加载的部分。
func (a *App) fetchOlder(ch *chat) {
	o := &ch.outline
	if o.fetched || ch.id == "" || ch.oldest <= 1 {
		return
	}
	o.fetched = true
	id, before, gen := ch.id, ch.oldest, o.gen
	go func() {
		resp, err := a.service.ListUserMessages(context.Background(),
			protocol.ListUserMessagesRequest{SessionID: id, Before: before})
		a.win.Update(func() {
			if o.gen != gen {
				return
			}
			if err != nil {
				ch.err = err.Error()
				return
			}
			o.older = olderPrompts(resp.Messages)
		})
	}()
}

// outlineRail 在消息区左缘设隐形感应带，悬停或开启键盘浏览时淡入圆点轨道并浮出预览卡片。
func (a *App) outlineRail(c *ui.Context, t *ui.Theme, ch *chat, blocks []block) {
	if !ch.hasOutline() {
		ch.outline.open = false
		return
	}
	a.fetchOlder(ch)
	o := &ch.outline
	rail := ui.Column(c.Key("outline-rail")).Absolute().
		Left(0).Top(0).Bottom(0).Width(outlineRailWidth).
		Padding(outlineRailInset, 0).Justify(ui.Center).AlignItems(ui.Center)
	wantVisible := rail.Hovered() || o.open
	target := float32(0)
	if wantVisible {
		target = 1
	}
	shown := rail.AnimateTo("shown", target, ui.Animation{Duration: outlineFadeDuration})
	if !wantVisible && shown <= 0 {
		o.lastCurrent = 0
		return
	}
	prompts := ch.outlinePrompts(blocks)
	if len(prompts) == 0 {
		ch.outline.open = false
		return
	}

	current, prevIdx := syncOutlineCursor(ch, o, prompts)
	hoveredIdx, anchor, currentBtn := a.drawOutlineDots(
		c, t, ch, rail, prompts, current, shown, !wantVisible,
	)
	if o.open && o.nav.index != prevIdx {
		c.After(0)
	}
	o.nav.moved = false
	followCurrentDot(o, current, hoveredIdx, currentBtn)

	if !wantVisible {
		return
	}
	previewIdx := hoveredIdx
	if o.open {
		previewIdx = o.nav.row(len(prompts))
	}
	if previewIdx >= 0 && anchor != (ui.Element{}) {
		a.outlinePreview(c, t, ch, anchor, prompts, previewIdx)
	}
}

func syncOutlineCursor(ch *chat, o *outline, prompts []prompt) (current, prevIdx int) {
	top, bottom := ch.list.Visible()
	if ch.list.AtEnd() {
		top = bottom
	}
	current = currentPrompt(prompts, top)
	prevIdx = -1
	if o.open {
		if o.nav.index < 0 {
			o.nav.index = max(current, 0)
			if current < 0 {
				o.nav.index = len(prompts) - 1
			}
		}
		o.nav.index = min(max(o.nav.index, 0), len(prompts)-1)
		prevIdx = o.nav.index
	}
	return current, prevIdx
}

func followCurrentDot(o *outline, current, hoveredIdx int, currentBtn ui.Element) {
	if o.open || hoveredIdx >= 0 || current < 0 || currentBtn == (ui.Element{}) {
		return
	}
	if o.lastCurrent == current+1 {
		return
	}
	align := ui.ScrollNearest
	if o.lastCurrent == 0 {
		align = ui.ScrollCenter
	}
	currentBtn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: align})
	o.lastCurrent = current + 1
}

func (a *App) drawOutlineDots(
	c *ui.Context, t *ui.Theme, ch *chat, rail ui.Element, prompts []prompt,
	current int, shown float32, fading bool,
) (hoveredIdx int, anchor, currentBtn ui.Element) {
	o := &ch.outline
	hoveredIdx = -1
	rail.Children(func() {
		scroll := ui.Scroll(c.Key("outline-scroll")).TrackScroll(&o.scroll).
			Scrollbars(false).Width(outlineRailWidth).MaxHeightPercent(100).Opacity(shown)
		if fading {
			scroll.IgnoreInput(true)
		}
		scroll.Children(func() {
			ui.Column(c).AlignItems(ui.Center).Gap(0).Children(func() {
				for i, p := range prompts {
					btn := outlineDot(c, t, p, i, len(prompts), o, i == current,
						&hoveredIdx, &anchor)
					if i == current {
						currentBtn = btn
					}
					if o.open && o.nav.moved && i == o.nav.row(len(prompts)) {
						btn.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
					}
					btn.OnClick(func() {
						o.open = false
						ch.jump(p)
					})
				}
			})
		})
	})
	return hoveredIdx, anchor, currentBtn
}

func outlineDot(
	c *ui.Context, t *ui.Theme, p prompt, idx, total int, o *outline, current bool,
	hoveredIdx *int, anchor *ui.Element,
) ui.Element {
	key := "id-" + strconv.Itoa(p.id)
	if p.seq != 0 {
		key = "seq-" + strconv.FormatInt(p.seq, 10)
	}
	btn := ui.ButtonBase(c.Key(key)).Size(outlineRailWidth, outlineDotSlot).
		Justify(ui.Center).AlignItems(ui.Center).FocusRing(false).
		Label(fmt.Sprintf("第 %d 轮：%s", idx+1, p.text))
	var active bool
	if o.open {
		if x, y, over := btn.PointerPosition(); over {
			b := btn.Bounds()
			o.nav.pointerTo([2]float32{b.X + x, b.Y + y}, idx)
		}
		active = idx == o.nav.row(total)
		if active {
			*anchor = btn
		}
	} else if btn.Hovered() {
		active = true
		*hoveredIdx = idx
		*anchor = btn
	}
	color := outlineDotColor(t)
	switch {
	case active:
		color = t.Text
	case current:
		color = accentFg(t)
	}
	btn.Children(func() {
		ui.Box(c).Size(outlineDotSize, outlineDotSize).Radius(outlineDotSize / 2).
			Background(color)
	})
	return btn
}

func (a *App) outlinePreview(
	c *ui.Context, t *ui.Theme, ch *chat, anchor ui.Element, prompts []prompt, idx int,
) {
	o := &ch.outline
	p := prompts[idx]
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("outline-preview")).Bind(&o.panel).
			AttachTo(anchor, ui.AnchorRight, ui.AnchorLeft)
		overlayPanel(panel, t).Width(outlineCardWidth).Margin(0, 0, 0, space2).
			Padding(space3, space4).Gap(space2).Transition(submenuTransition)
		if !o.open {
			panel.IgnoreInput(true)
		} else {
			panel.Focusable().FocusRing(false)
			if o.needFocus {
				o.panel.Focus(c)
				o.needFocus = false
			}
			bindOutlineKeys(c, ch, panel, prompts)
			if panel.PressedOutside() {
				o.open = false
			}
		}
		panel.Children(func() {
			ui.Text(c, p.text).FontSize(bodySize).Bold().TextColor(t.Text).MaxLines(2)
			if p.reply != "" {
				ui.Text(c, p.reply).FontSize(uiSize).TextColor(t.TextMuted).MaxLines(3)
			}
			ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
				ui.Text(c, fmt.Sprintf("%d / %d", idx+1, len(prompts))).
					FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
				ui.Box(c).Grow(1)
				if when := outlineTime(p.at); when != "" {
					ui.Text(c, when).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
				}
			})
		})
	})
}

func bindOutlineKeys(c *ui.Context, ch *chat, panel ui.Element, prompts []prompt) {
	o := &ch.outline
	move := func(delta int) {
		o.nav.index = min(max(o.nav.row(len(prompts))+delta, 0), len(prompts)-1)
		o.nav.moved = true
	}
	o.panel.OnShortcut(c, 0, ui.KeyUp, func() { move(-1) })
	o.panel.OnShortcut(c, ui.Ctrl, ui.KeyP, func() { move(-1) })
	o.panel.OnShortcut(c, 0, ui.KeyDown, func() { move(1) })
	o.panel.OnShortcut(c, ui.Ctrl, ui.KeyN, func() { move(1) })
	o.panel.OnShortcut(c, 0, ui.KeyEnter, func() {
		p := prompts[o.nav.row(len(prompts))]
		o.open = false
		ch.jump(p)
	})
	o.panel.OnShortcut(c, 0, ui.KeyEscape, func() { o.open = false })
	if panel.OverlayShortcut(0, ui.KeyEscape) {
		o.open = false
	}
}

// jump 滚到大纲里的一条提问，让它排在视野顶端。它还没加载进对话时，记下要跳到它，
// 由 loadOlder 一路加载过来，到了再由 seek 滚过去。
func (ch *chat) jump(p prompt) {
	if row := rowOf(ch.blocks(), p); row >= 0 {
		ch.list.ScrollTo(row, ui.Start)
		return
	}
	ch.seekSeq = p.seq
}

// seek 在要跳到的提问加载进来之后滚到它。
func (ch *chat) seek(blocks []block) {
	if ch.seekSeq == 0 {
		return
	}
	if row := rowOf(blocks, prompt{seq: ch.seekSeq}); row >= 0 {
		ch.list.ScrollTo(row, ui.Start)
		ch.seekSeq = 0
	}
}

// rowOf 返回大纲里的提问所在的行；还没加载进对话时为 -1。
func rowOf(blocks []block, p prompt) int {
	return slices.IndexFunc(blocks, func(b block) bool {
		it := b.items[0]
		return it.kind == itemUser && (it.id == p.id || p.seq != 0 && it.seq == p.seq)
	})
}
