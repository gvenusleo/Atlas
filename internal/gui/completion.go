package gui

import (
	"cmp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// 补全列表的尺寸：menuHeight 是最大高度，选项多时在里面滚动；menuRows 是它大约能放下的
// 行数；menuNameMax 是名称一列的最大宽度，过长的文件名省略，不挤掉后面的内容。
const (
	menuHeight  = 240
	menuRows    = 10
	menuNameMax = 280
)

type option struct {
	name, hint string
	icon       *ui.SVG // 名称前的图标，没有时为空
	tag        string  // 名称后的标记，如技能的 Skill
	insert     string  // 选中后换进输入框的文本
	run        bool    // 内置命令：选中就执行，不是补全
	disabled   bool    // 仅展示信息（如“正在索引文件…”），不可选中
}

// completion 是输入框里正在补全的词与它的候选。
type completion struct {
	text     string   // 列出候选时输入框里的文本
	from, to int      // text 里会被选中项换掉的部分，rune 偏移
	options  []option // 没有候选时为空
}

// menuState 是输入框上方补全列表的状态。
type menuState struct {
	listNav
	closed    string                  // 被 Esc 关掉或刚补全完时的输入框文本
	closedAt  int                     // 被关闭的词在 closed 中的位置
	nameWidth float32                 // 上一帧视野内最长的名称的宽度，没有时为 0
	caretAt   int                     // 补全之后光标该在的位置，rune 偏移
	caretDue  bool                    // 下一帧要把输入框的光标放到 caretAt
	cur       completion              // 上一帧列出的候选，按键作用于它
	mention   memo[rankKey, []option] // @ 补全按查询排好的候选
}

// apply 把选中的项换进输入框里正在补全的词，返回此后输入框里的文本。换了文本，光标
// 还留在原处，所以记下它该在的位置，下一帧放到换进去的文本后面；这段文本也不再列出。
func (m *menuState) apply(cur completion, opt option) string {
	runes := []rune(cur.text)
	text := string(runes[:cur.from]) + opt.insert + string(runes[cur.to:])
	m.caretAt, m.caretDue = cur.from+utf8.RuneCountInString(opt.insert), true
	m.closed, m.closedAt = text, cur.from
	return text
}

// placeCaret 在补全之后的下一帧，把输入框的光标放到该在的位置。
func (m *menuState) placeCaret(input ui.Element) {
	if m.caretDue {
		input.SetTextSelection(m.caretAt, m.caretAt)
		m.caretDue = false
	}
}

// findCompletion 按光标处的词补全斜杠命令或 @ 文件引用。
func (a *App) findCompletion(ch *chat, input ui.Element) completion {
	if ch.loading {
		return completion{}
	}
	caret, end := input.TextSelection()
	cur := ch.findCommandCompletion(ch.input, caret, end)
	if cur.text == "" {
		cur = a.mentionCompletion(ch, input)
	}
	if cur.text == ch.menu.closed && cur.from == ch.menu.closedAt {
		return completion{}
	}
	return cur
}

// activate 选中一个选项，返回此后输入框里的文本：内置命令直接执行，输入框清空；
// 其余换进输入框里正在补全的词。
func (a *App) activate(ch *chat, cur completion, opt option) string {
	if opt.run && a.send(ch, opt.name, false) {
		return ""
	}
	return ch.menu.apply(cur, opt)
}

// completionKey 处理补全列表显示时的按键：↑↓ 与 Ctrl+N/P 移动选中的行，Enter 选中、
// Tab 补全选中的项，Esc 关闭；返回是否已处理，没处理的按键照常输入。
func (a *App) completionKey(ch *chat, k ui.TextKey) bool {
	m := &ch.menu
	cur, text := m.cur, k.Text()
	if len(cur.options) == 0 || text != cur.text {
		return false
	}
	i, n := m.row(len(cur.options)), len(cur.options)
	switch {
	case k.Mods == 0 && k.Key == ui.KeyUp, k.Mods == ui.Ctrl && k.Key == ui.KeyP:
		m.index, m.moved = (i+n-1)%n, true
	case k.Mods == 0 && k.Key == ui.KeyDown, k.Mods == ui.Ctrl && k.Key == ui.KeyN:
		m.index, m.moved = (i+1)%n, true
	case k.Mods == 0 && k.Key == ui.KeyTab:
		if !cur.options[i].disabled {
			k.SetText(m.apply(cur, cur.options[i]))
		}
	case k.Mods == 0 && k.Key == ui.KeyEscape:
		m.closed, m.closedAt = text, cur.from
	case k.Mods == 0 && k.Key == ui.KeyEnter:
		if !cur.options[i].disabled {
			k.SetText(a.activate(ch, cur, cur.options[i]))
		}
	default:
		return false
	}
	return true
}

// completionMenu 在输入框上方列出补全的候选。选项不抢走输入框的焦点，所以点选之后
// 还能接着输入。
func (a *App) completionMenu(c *ui.Context, t *ui.Theme, ch *chat, card, input ui.Element) {
	m := &ch.menu
	// 文本离开了被 Esc 关掉时的样子，就不再算关掉：再输入同样的内容要重新列出。
	if ch.input != m.closed {
		m.closed = ""
	}
	cur := a.findCompletion(ch, input)
	if len(cur.options) == 0 || !input.Focused() {
		m.cur, m.pointer = completion{}, noPointer
		return
	}
	if cur.text != m.cur.text || cur.from != m.cur.from {
		m.index = 0
	}
	m.cur = cur
	// 名称后面的内容在视野内左对齐：名称一列的宽度取上一帧视野内最长的名称；
	// 还没有上一帧时，取列表顶端一屏的。
	nameW := m.nameWidth
	if nameW == 0 {
		for _, opt := range cur.options[:min(len(cur.options), menuRows)] {
			nameW = max(nameW, measureName(c, opt.name))
		}
	}
	rows, visibleW := a.menuPanel(c, t, ch, card, nameW)
	selected := m.row(len(cur.options))
	if selected < len(rows) && !cur.options[selected].disabled {
		rows[selected].Background(fillHover(t))
		if m.moved {
			rows[selected].ScrollIntoView()
		}
	}
	// 视野变了、名称一列该换宽度时，再画一帧。
	if visibleW != 0 && visibleW != nameW {
		c.After(0)
	}
	m.nameWidth, m.moved = visibleW, false
}

// menuPanel 画贴在 card 上沿的补全列表，返回各行，以及视野内最长的名称的宽度。
func (a *App) menuPanel(
	c *ui.Context, t *ui.Theme, ch *chat, card ui.Element, nameW float32,
) ([]ui.Element, float32) {
	m := &ch.menu
	var rows []ui.Element
	var visibleW float32
	ui.Overlay(c, func() {
		panel := ui.Column(c).Width(card.Bounds().W).
			AttachTo(card, ui.AnchorTopStart, ui.AnchorBottomStart).KeepFocus()
		popupPanel(panel, t).Margin(0, 0, space1+2, 0)
		panel.Children(func() {
			ui.Scroll(c).MaxHeight(menuHeight).Children(func() {
				for i, opt := range m.cur.options {
					pick := func() {
						if !opt.disabled {
							ch.input = a.activate(ch, m.cur, opt)
						}
					}
					row := completionRow(c.Key(cmp.Or(opt.insert, opt.name)), t, opt, nameW, pick)
					rows = append(rows, row)
					if x, y, over := row.PointerPosition(); over {
						b := row.Bounds()
						m.pointerTo([2]float32{b.X + x, b.Y + y}, i)
					}
					if row.InView() {
						visibleW = max(visibleW, measureName(c, opt.name))
					}
				}
			})
		})
	})
	return rows, visibleW
}

func completionRow(
	c *ui.Context, t *ui.Theme, opt option, nameW float32, pick func(),
) ui.Element {
	row := popupItem(ui.ButtonBase(c), t).Justify(ui.Start).AlignItems(ui.Center).
		Gap(space2 + 2).Label(opt.name).Disabled(opt.disabled)
	if !opt.disabled {
		row.OnClick(pick)
	}
	row.Children(func() {
		if opt.icon != nil {
			renderFileIcon(c, t, opt.icon)
		}
		nameEl := ui.Text(c, opt.name).FontSize(uiSize).SingleLine().Width(nameW).Shrink(0)
		if opt.disabled {
			nameEl.TextColor(t.TextMuted)
		}
		if opt.tag != "" {
			ui.Text(c, "["+opt.tag+"]").FontSize(captionSize).TextColor(accentFg(t)).
				SingleLine().Shrink(0)
		}
		hint := strings.Join(strings.Fields(opt.hint), " ")
		ui.Text(c, hint).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	})
	return row
}

func measureName(c *ui.Context, name string) float32 {
	w, _ := c.MeasureText(1e6, ui.Span{Text: name, Size: uiSize})
	return min(w+1, menuNameMax)
}
