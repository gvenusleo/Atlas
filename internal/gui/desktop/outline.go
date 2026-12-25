package desktop

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	outlineReplyRunes   = 240
	outlineFadeDuration = 150 * time.Millisecond
)

// outline 是一个会话的大纲：消息区左缘的圆点轨道，悬停或键盘浏览时在右侧浮出预览卡片。
type outline struct {
	older       []prompt // 查到的、前面还没加载进对话的更早的提问，正序
	fetched     bool     // 已经去查过更早的提问
	openSig     *ui.Signal[bool]
	gen         int // 重建对话后递增，用来丢弃在途的旧查询
	nav         listNav
	navIdx      *ui.Signal[int]
	lastCurrent int // 上次跟踪的当前轮次索引+1，0 表示尚未记录
	scroll      *ui.ScrollState
	panel       ui.Element // 键盘预览卡片元素
	rev         *ui.Signal[int]
}

func newOutline() outline {
	return outline{
		openSig: ui.NewSignal(false),
		navIdx:  ui.NewSignal(-1),
		scroll:  ui.NewScrollState(),
		rev:     ui.NewSignal(0),
	}
}

func (o *outline) reset(gen int) {
	o.older = nil
	o.fetched = false
	o.gen = gen
	o.lastCurrent = 0
	setSig(o.openSig, false)
	bump(o.rev)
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
	for _, it := range ch.stream.Items {
		if it.Kind == kit.ItemUser {
			users++
		}
	}
	return users >= 2 || ch.stream.Oldest > 1
}

// toggleOutline 切换大纲的键盘浏览模式，打开时请求把焦点与滚动切到当前轮次。
func (ch *chat) toggleOutline() {
	o := &ch.outline
	if !ch.hasOutline() {
		setSig(o.openSig, false)
		return
	}
	next := !peekSig(o.openSig)
	if next {
		o.nav = listNav{index: -1, moved: true, pointer: noPointer}
		setSig(o.navIdx, -1)
	}
	setSig(o.openSig, next)
	if next {
		ui.Flush()
		if o.panel != (ui.Element{}) {
			o.panel.Focus()
		}
	}
}

// outlinePrompts 列出大纲里的提问：先是还没加载的更早的，再是对话里的。查到之后又加载进来的，
// 由对话里的那份取代，所以加载更早的记录不改变条数与顺序。
// 不在这里读取助手回复的流式 textSig，改在浮出预览卡片时按需读取，避免流式输出逐字重建大纲。
func (ch *chat) outlinePrompts(blocks []*chatBlock) []prompt {
	var out []prompt
	for _, p := range ch.outline.older {
		if p.seq < ch.stream.Oldest {
			out = append(out, p)
		}
	}
	for i, cb := range blocks {
		if cb.Kind != kit.BlockUser || cb.ItemsSig == nil {
			continue
		}
		items := cb.ItemsSig.Peek()
		if len(items) == 0 {
			continue
		}
		if it := items[0]; it.Kind == kit.ItemUser {
			out = append(out, prompt{
				id:   it.ID,
				seq:  it.Seq,
				text: promptLine(it.TextSig.Peek(), len(it.Pictures) > 0),
				at:   it.At,
				row:  i,
			})
		}
	}
	return out
}

func promptKey(p prompt) string {
	if p.seq != 0 {
		return "seq-" + strconv.FormatInt(p.seq, 10)
	}
	return "id-" + strconv.Itoa(p.id)
}

// promptReplyPreview 按需计算指定提问的助手回复摘要；仅在预览卡片展示该轮次时订阅其流式文本。
func (ch *chat) promptReplyPreview(p prompt) string {
	if p.row < 0 {
		return p.reply
	}
	blocks := ch.stream.BlocksSig.Get()
	var reply string
	for i := p.row + 1; i < len(blocks); i++ {
		cb := blocks[i]
		if cb.Kind == kit.BlockUser {
			break
		}
		if cb.ItemsSig == nil {
			continue
		}
		items := cb.ItemsSig.Get()
		if len(items) == 0 {
			continue
		}
		if r := blockReplyPreview(items); r != "" {
			reply = r
		}
	}
	return reply
}

func blockReplyPreview(items []*item) string {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Kind == kit.ItemAssistant {
			if txt := strings.TrimSpace(it.TextSig.Get()); txt != "" {
				return replyPreview(txt)
			}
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

// replyPreview 将助手回复压平为单段可读摘要，去除代码块围栏与常见 Markdown 标记；
// 收集够 outlineReplyRunes 个字符即提前停止，避免流式输出时处理整段长回复。
func replyPreview(text string) string {
	var out strings.Builder
	count := 0
	needSpace := false
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			continue
		}
		clean := stripMarkdownLine(trimmed)
		if clean == "" {
			continue
		}
		for field := range strings.FieldsSeq(clean) {
			if needSpace {
				if count >= outlineReplyRunes {
					out.WriteString("…")
					return out.String()
				}
				out.WriteByte(' ')
				count++
			}
			for _, r := range field {
				if count >= outlineReplyRunes {
					out.WriteString("…")
					return out.String()
				}
				out.WriteRune(r)
				count++
			}
			needSpace = true
		}
	}
	return out.String()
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
	if o.fetched || ch.id == "" || ch.stream.Oldest <= 1 {
		return
	}
	o.fetched = true
	id, before, gen := ch.id, ch.stream.Oldest, o.gen
	go func() {
		resp, err := a.service.ListUserMessages(context.Background(),
			protocol.ListUserMessagesRequest{SessionID: id, Before: before})
		a.post(func() {
			if o.gen != gen {
				return
			}
			if err != nil {
				ch.err = err.Error()
				ch.bump()
				return
			}
			o.older = olderPrompts(resp.Messages)
			bump(o.rev)
		})
	}()
}

// outlineRail 在消息区左缘设隐形感应带，悬停或开启键盘浏览时淡入圆点轨道并浮出预览卡片。
func (a *App) outlineRail(ch *chat) {
	o := &ch.outline

	hasOutline := ui.NewMemo(func() bool {
		ch.stateRev.Get()
		ch.stream.BlocksSig.Get()
		return ch.hasOutline()
	})
	ui.Watch(hasOutline.Get, func(has, _ bool) {
		if !has && o.openSig.Peek() {
			setSig(o.openSig, false)
		}
	})
	ui.Effect(func() {
		if hasOutline.Get() {
			a.fetchOlder(ch)
		}
	})

	ui.Show(hasOutline, func() {
		railHovered := ui.NewSignal(false)
		hoveredIdx := ui.NewSignal(-1)
		hoveredAnchor := ui.NewSignal(ui.Element{})
		activeAnchor := ui.NewSignal(ui.Element{})

		wantVisible := func() bool { return railHovered.Get() || o.openSig.Get() }
		shown := ui.AnimateTo(func() float32 {
			if wantVisible() {
				return 1
			}
			return 0
		}, ui.Animation{Duration: outlineFadeDuration})

		prompts := ui.NewMemoFunc(func() []prompt {
			o.rev.Get()
			return ch.outlinePrompts(ch.stream.BlocksSig.Get())
		}, slices.Equal)
		current := ui.NewMemo(func() int {
			ps := prompts.Get()
			if ch.listScroll != nil {
				_ = ch.listScroll.Y()
			}
			if ch.listEl == nil {
				return -1
			}
			top, bottom := ch.listEl.Visible()
			if ch.listEl.AtEnd() {
				top = bottom
			}
			return currentPrompt(ps, top)
		})

		// 打开键盘浏览模式时把光标对齐到当前轮次。
		ui.Watch(o.openSig.Get, func(open, _ bool) {
			if !open {
				return
			}
			ps := prompts.Peek()
			if len(ps) == 0 {
				setSig(o.openSig, false)
				return
			}
			cur := current.Peek()
			idx := max(cur, 0)
			if cur < 0 {
				idx = len(ps) - 1
			}
			o.nav.index = min(max(idx, 0), len(ps)-1)
			o.navIdx.Set(o.nav.index)
		})

		rail := ui.Column().Key("outline-rail").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0),
			s.Width(outlineRailWidth), s.Padding(outlineRailInset, 0),
			s.Justify(s.Center), s.Align(s.Center),
		).OnHover(func(in bool) {
			railHovered.Set(in)
			if !in {
				hoveredIdx.Set(-1)
				hoveredAnchor.Set(ui.Element{})
				o.lastCurrent = 0
			}
		})

		rail.Children(func() {
			ui.Show(func() bool { return wantVisible() || shown.Get() > 0 }, func() {
				// 仅在轨道可见或淡出期间建立索引与 Selector，避免隐藏时每次滚动和流式更新主动求值。
				promptIndex := ui.NewMemoFunc(func() map[string]int {
					ps := prompts.Get()
					idx := make(map[string]int, len(ps))
					for i, p := range ps {
						idx[promptKey(p)] = i
					}
					return idx
				}, maps.Equal)
				currentSel := ui.NewSelector(current)
				hoveredSel := ui.NewSelector(hoveredIdx)
				navSel := ui.NewSelector(o.navIdx)
				ui.ScrollView().Key("outline-scroll").TrackScroll(o.scroll).
					Scrollbars(false).
					Style(
						s.Width(outlineRailWidth), s.MaxHeight(s.Percent(100)),
						ui.LiveOpacity(shown),
					).IgnoreInput(func() bool { return !wantVisible() }).
					Children(func() {
						ui.Column().Style(s.Align(s.Center), s.Gap(0)).Children(func() {
							ui.For(prompts, promptKey, func(p prompt) {
								a.outlineDot(
									ch, p, prompts, promptIndex, currentSel, hoveredSel, navSel,
									hoveredIdx, hoveredAnchor, activeAnchor,
								)
							})
						})
					})
			})
		})

		// 浮出预览卡片：键盘模式锚定选中圆点，悬停模式锚定指针所在圆点。
		ui.Show(func() bool {
			if !wantVisible() {
				return false
			}
			ps := prompts.Get()
			if len(ps) == 0 {
				return false
			}
			if o.openSig.Get() {
				idx := o.navIdx.Get()
				return idx >= 0 && idx < len(ps) && activeAnchor.Get() != (ui.Element{})
			}
			idx := hoveredIdx.Get()
			return idx >= 0 && idx < len(ps) && hoveredAnchor.Get() != (ui.Element{})
		}, func() {
			a.outlinePreview(ch, prompts, hoveredIdx, hoveredAnchor, activeAnchor)
		})
	})
}

func (a *App) outlineDot(
	ch *chat, p prompt, prompts *ui.Memo[[]prompt], promptIndex *ui.Memo[map[string]int],
	currentSel, hoveredSel, navSel *ui.Selector[int],
	hoveredIdx *ui.Signal[int], hoveredAnchor, activeAnchor *ui.Signal[ui.Element],
) {
	o := &ch.outline
	key := promptKey(p)
	idxMemo := ui.NewMemo(func() int {
		if idx, ok := promptIndex.Get()[key]; ok {
			return idx
		}
		return -1
	})
	var btn ui.Element
	isActive := func() bool {
		idx := idxMemo.Get()
		if idx < 0 {
			return false
		}
		if o.openSig.Get() {
			return navSel.Is(idx)
		}
		return hoveredSel.Is(idx)
	}
	btn = ui.ButtonBase().Key(key).Style(
		s.Width(outlineRailWidth), s.Height(outlineDotSlot),
		s.Justify(s.Center), s.Align(s.Center),
	).FocusRing(false).Label(func() string {
		return fmt.Sprintf("第 %d 轮：%s", idxMemo.Get()+1, p.text)
	}).
		OnHover(func(in bool) {
			idx := idxMemo.Peek()
			if in {
				hoveredIdx.Set(idx)
				hoveredAnchor.Set(btn)
			} else if hoveredIdx.Peek() == idx {
				hoveredIdx.Set(-1)
				hoveredAnchor.Set(ui.Element{})
			}
		}).
		OnPointerMove(func(x, y float32) {
			if !o.openSig.Peek() {
				return
			}
			ps := prompts.Peek()
			idx := idxMemo.Peek()
			if idx < 0 {
				return
			}
			b := btn.Bounds()
			prev := o.nav.index
			o.nav.pointerTo([2]float32{b.X + x, b.Y + y}, idx)
			if o.nav.index != prev {
				o.navIdx.Set(o.nav.row(len(ps)))
			}
		}).
		OnClick(func() {
			setSig(o.openSig, false)
			ch.jump(p)
		})

	ui.Watch(isActive, func(active, _ bool) {
		if active && o.openSig.Peek() {
			activeAnchor.Set(btn)
			btn.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	ui.Effect(func() {
		idx := idxMemo.Get()
		isCur := idx >= 0 && currentSel.Is(idx)
		if isCur && !o.openSig.Get() && hoveredIdx.Get() < 0 && o.lastCurrent != idx+1 {
			var opts ui.ScrollIntoViewOptions
			if o.lastCurrent == 0 {
				opts.Align = s.Center
			}
			btn.ScrollIntoView(opts)
			o.lastCurrent = idx + 1
		}
	})

	btn.Children(func() {
		ui.Box().Style(
			s.Width(outlineDotSize), s.Height(outlineDotSize), s.Radius(outlineDotSize/2),
			s.Background(func() s.Color {
				switch {
				case isActive():
					return s.Palette.Text
				case idxMemo.Get() >= 0 && currentSel.Is(idxMemo.Get()):
					return s.Palette.Accent
				default:
					return tokenOutlineDot
				}
			}),
		)
	})
}

func (a *App) outlinePreview(
	ch *chat, prompts *ui.Memo[[]prompt],
	hoveredIdx *ui.Signal[int], hoveredAnchor, activeAnchor *ui.Signal[ui.Element],
) {
	o := &ch.outline
	type previewKey struct {
		anchor ui.Element
		open   bool
	}
	keyFn := func() previewKey {
		open := o.openSig.Get()
		if open {
			return previewKey{anchor: activeAnchor.Get(), open: true}
		}
		return previewKey{anchor: hoveredAnchor.Get(), open: false}
	}
	idxFn := func() int {
		if o.openSig.Get() {
			return o.navIdx.Get()
		}
		return hoveredIdx.Get()
	}
	ui.DynamicOn(keyFn, func(k previewKey) {
		if k.anchor == (ui.Element{}) {
			return
		}
		ui.AttachTo(k.anchor, ui.Placement{Side: ui.SideRight, Align: s.Center, Offset: space2}, func(panel ui.Element) {
			o.panel = panel
			ui.OnCleanup(func() {
				if o.panel == panel {
					o.panel = ui.Element{}
				}
			})
			overlayPanel(panel).Style(
				s.Width(outlineCardWidth), s.Padding(space3, space4), s.Gap(space2),
				submenuAnimStyle,
			).IgnoreInput(func() bool { return !o.openSig.Get() })

			if k.open {
				panel.Focusable().FocusRing(false).AutoFocus()
				bindOutlineKeys(ch, panel, prompts)
				panel.OnPressOutside(func() { setSig(o.openSig, false) })
			}
			panel.Children(func() {
				curPrompt := func() (prompt, int, int) {
					ps := prompts.Get()
					i := idxFn()
					if i < 0 || i >= len(ps) {
						return prompt{}, 0, len(ps)
					}
					return ps[i], i, len(ps)
				}
				ui.Text(func() string {
					p, _, _ := curPrompt()
					return p.text
				}).Style(
					s.FontSize(bodySize), s.FontWeight(s.Bold),
					s.TextColor(s.Palette.Text), s.MaxLines(2),
				)
				replyMemo := ui.NewMemo(func() string {
					p, _, _ := curPrompt()
					return ch.promptReplyPreview(p)
				})
				ui.Show(func() bool { return replyMemo.Get() != "" }, func() {
					ui.Text(replyMemo).Style(
						s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.MaxLines(3),
					)
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
					ui.Text(func() string {
						_, i, total := curPrompt()
						return fmt.Sprintf("%d / %d", i+1, total)
					}).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
					ui.Box().Style(s.Grow(1))
					ui.Show(func() bool {
						p, _, _ := curPrompt()
						return outlineTime(p.at) != ""
					}, func() {
						ui.Text(func() string {
							p, _, _ := curPrompt()
							return outlineTime(p.at)
						}).Style(
							s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
						)
					})
				})
			})
		})
	})
}

func bindOutlineKeys(ch *chat, panel ui.Element, prompts *ui.Memo[[]prompt]) {
	o := &ch.outline
	move := func(delta int) {
		ps := prompts.Peek()
		if len(ps) == 0 {
			return
		}
		o.nav.index = min(max(o.nav.row(len(ps))+delta, 0), len(ps)-1)
		o.nav.moved = true
		o.navIdx.Set(o.nav.index)
	}
	panel.OnShortcut(0, ui.KeyUp, func() { move(-1) }).
		OnShortcut(ui.Ctrl, ui.KeyP, func() { move(-1) }).
		OnShortcut(0, ui.KeyDown, func() { move(1) }).
		OnShortcut(ui.Ctrl, ui.KeyN, func() { move(1) }).
		OnShortcut(0, ui.KeyEnter, func() {
			ps := prompts.Peek()
			if len(ps) == 0 {
				return
			}
			p := ps[o.nav.row(len(ps))]
			setSig(o.openSig, false)
			ch.jump(p)
		}).
		OnShortcut(0, ui.KeyEscape, func() { setSig(o.openSig, false) }).
		OverlayShortcut(0, ui.KeyEscape, func() { setSig(o.openSig, false) })
}

// jump 滚到大纲里的一条提问，让它排在视野顶端。它还没加载进对话时，记下要跳到它，
// 由 loadOlder 一路加载过来，到了再由 seek 滚过去。
func (ch *chat) jump(p prompt) {
	if ch.listEl != nil {
		if row := rowOf(ch.stream.BlocksSig.Peek(), p); row >= 0 {
			ch.listEl.ScrollTo(row, s.Start, ui.Smooth)
			return
		}
	}
	ch.seekSeq = p.seq
	ch.bump()
}

// seek 在要跳到的提问加载进来之后滚到它。
func (ch *chat) seek(blocks []*chatBlock) {
	if ch.seekSeq == 0 || ch.listEl == nil {
		return
	}
	if row := rowOf(blocks, prompt{seq: ch.seekSeq}); row >= 0 {
		ch.listEl.ScrollTo(row, s.Start, ui.Smooth)
		ch.seekSeq = 0
	}
}

// rowOf 返回大纲里的提问所在的行；还没加载进对话时为 -1。
func rowOf(blocks []*chatBlock, p prompt) int {
	return slices.IndexFunc(blocks, func(cb *chatBlock) bool {
		if cb.Kind != kit.BlockUser || cb.ItemsSig == nil {
			return false
		}
		items := cb.ItemsSig.Peek()
		if len(items) == 0 {
			return false
		}
		it := items[0]
		return it.Kind == kit.ItemUser && (it.ID == p.id || p.seq != 0 && it.Seq == p.seq)
	})
}
