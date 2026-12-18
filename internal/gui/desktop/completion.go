package desktop

import (
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 补全列表的尺寸：menuHeight 是最大高度，选项多时在里面滚动；
// menuNameMax 是名称一列的最大宽度，过长的文件名省略，不挤掉后面的内容。
const (
	menuHeight  = 240
	menuNameMax = 280
)

type option struct {
	name, hint string
	icon       *ui.SVG // 名称前的图标，没有时为空
	tag        string  // 名称后的标记，如技能的 Skill
	insert     string  // 选中后换进输入框的文本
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
	closed   string // 被 Esc 关掉或刚补全完时的输入框文本
	closedAt int    // 被关闭的词在 closed 中的位置
	cur      completion
	mention  memo[rankKey, []option] // @ 补全按查询排好的候选
	rev      *ui.Signal[int]
	selIdx   *ui.Signal[int]
}

func newMenuState() menuState {
	return menuState{
		rev:    ui.NewSignal(0),
		selIdx: ui.NewSignal(0),
	}
}

// apply 把选中的项换进输入框里正在补全的词，返回新文本与新光标位置。
func (m *menuState) apply(cur completion, opt option) (string, int) {
	runes := []rune(cur.text)
	text := string(runes[:cur.from]) + opt.insert + string(runes[cur.to:])
	caret := cur.from + utf8.RuneCountInString(opt.insert)
	m.closed, m.closedAt = text, cur.from
	return text, caret
}

// findCompletion 按光标处的词补全斜杠命令或 @ 文件引用。
func (a *App) findCompletion(ch *chat, input *ui.TextAreaElement) completion {
	if ch.loading || input == nil {
		return completion{}
	}
	text := ch.inputText()
	caret, end := input.TextSelection()
	cur := ch.findCommandCompletion(text, caret, end)
	if cur.text == "" {
		cur = a.mentionCompletion(ch, text, caret, end)
	}
	if cur.text == ch.menu.closed && cur.from == ch.menu.closedAt {
		return completion{}
	}
	return cur
}

// completionKey 处理补全列表显示时的按键：↑↓ 与 Ctrl+N/P 移动选中的行，Enter 与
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
		if m.selIdx != nil {
			m.selIdx.Set(m.index)
		}
	case k.Mods == 0 && k.Key == ui.KeyDown, k.Mods == ui.Ctrl && k.Key == ui.KeyN:
		m.index, m.moved = (i+1)%n, true
		if m.selIdx != nil {
			m.selIdx.Set(m.index)
		}
	case k.Mods == 0 && (k.Key == ui.KeyTab || k.Key == ui.KeyEnter):
		if !cur.options[i].disabled {
			next, caret := m.apply(cur, cur.options[i])
			k.SetText(next)
			ch.setInput(next)
			if a.mainCtx != nil && ch.composerEl != nil {
				el := ch.composerEl
				a.mainCtx.Post(func() { el.SetTextSelection(caret, caret) })
			}
			bump(m.rev)
		}
	case k.Mods == 0 && k.Key == ui.KeyEscape:
		m.closed, m.closedAt = text, cur.from
		bump(m.rev)
	default:
		return false
	}
	return true
}

func equalCompletion(a, b completion) bool {
	return a.text == b.text && a.from == b.from && a.to == b.to &&
		slices.Equal(a.options, b.options)
}

// completionMenu 在输入框上方列出补全的候选。选项不抢走输入框的焦点，所以点选之后还能接着输入。
func (a *App) completionMenu(ch *chat, card ui.Element) {
	m := &ch.menu

	curMemo := ui.NewMemoFunc(func() completion {
		m.rev.Get()
		ch.stateRev.Get()
		text := ch.inputSig.Get()
		if text != m.closed {
			m.closed = ""
		}
		input := ch.composerEl
		if input == nil || !input.Focused() {
			return completion{}
		}
		return a.findCompletion(ch, input)
	}, equalCompletion)

	ui.WatchFunc(curMemo.Get, func(cur, prev completion) {
		m.cur = cur
		if len(cur.options) == 0 {
			m.pointer = noPointer
			return
		}
		if cur.text != prev.text || cur.from != prev.from {
			m.index = 0
			m.selIdx.Set(0)
		} else if idx := m.row(len(cur.options)); idx != m.selIdx.Peek() {
			m.selIdx.Set(idx)
		}
	}, equalCompletion)

	ui.Show(func() bool { return len(curMemo.Get().options) > 0 }, func() {
		ui.AttachTo(card, ui.Placement{
			Side: ui.SideTop, Align: s.Start, Offset: space1 + 2, MatchWidth: true,
		}, func(panel ui.Element) {
			upwardPopupPanel(panel).Key("completion-menu").KeepFocus().Children(func() {
				ui.ScrollView().Style(s.MaxHeight(menuHeight)).Children(func() {
					ui.Dynamic(func() {
						cur := curMemo.Get()
						if len(cur.options) == 0 {
							return
						}
						var nameW float32
						for _, opt := range cur.options {
							nameW = max(nameW, measureName(opt.name))
						}
						sel := ui.NewSelector(m.selIdx)
						for i, opt := range cur.options {
							a.completionRow(ch, cur, i, opt, nameW, sel)
						}
					})
				})
			})
		})
	})
}

func (a *App) completionRow(
	ch *chat, cur completion, idx int, opt option, nameW float32, sel *ui.Selector[int],
) {
	m := &ch.menu
	var row ui.Element
	pick := func() {
		if opt.disabled {
			return
		}
		next, caret := m.apply(cur, opt)
		ch.setInput(next)
		bump(m.rev)
		if ch.composerEl != nil {
			ui.Flush()
			ch.composerEl.SetTextSelection(caret, caret)
			ch.composerEl.Focus()
		}
	}
	row = ui.ButtonBase().Key(idx).Style(
		popupRowBaseStyle,
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2+2),
		s.When(func() bool { return !opt.disabled && sel.Is(idx) }, s.Background(tokenFillHover)),
	).Label(opt.name).Disabled(opt.disabled)
	if !opt.disabled {
		row.OnClick(pick)
	}
	row.OnPointerMove(func(x, y float32) {
		b := row.Bounds()
		prev := m.index
		m.pointerTo([2]float32{b.X + x, b.Y + y}, idx)
		if m.index != prev {
			m.selIdx.Set(m.index)
		}
	})
	ui.Effect(func() {
		if !opt.disabled && sel.Is(idx) && m.moved {
			m.moved = false
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	row.Children(func() {
		if opt.icon != nil {
			renderFileIcon(opt.icon)
		}
		nameColor := s.Palette.Text
		if opt.disabled {
			nameColor = s.Palette.TextMuted
		}
		ui.Text(opt.name).Style(
			s.FontSize(uiSize), s.SingleLine(true), s.Width(nameW),
			s.NoShrink(true), s.TextColor(nameColor),
		)
		if opt.tag != "" {
			ui.Text("["+opt.tag+"]").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Accent),
				s.SingleLine(true), s.NoShrink(true),
			)
		}
		hint := strings.Join(strings.Fields(opt.hint), " ")
		ui.Text(hint).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.MinWidth(0),
		)
	})
}

func measureName(name string) float32 {
	w := ui.ShapeText(name, s.FontSize(uiSize), 0).Width
	return min(w+1, menuNameMax)
}
