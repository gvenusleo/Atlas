package gui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// diffLines 是写入内容最多显示的行数。
const diffLines = 300

// editDiff 是编辑里一处替换的行级对比。
type editDiff struct {
	lines              []string // 补丁里的行：空格开头不变，- 删除，+ 新增
	oldCount, newCount int      // 替换前后的行数
	added, removed     int      // 增删的行数
	shift              int      // 这处替换使文件多出的换行数，累计到后面各处在新文件里的起始行
}

// diffLineStats 仅统计两段文本的增删行数，不挂语法高亮也不保留编辑器缓冲。
func diffLineStats(oldText, newText string) (added, removed int) {
	if oldText == newText {
		return 0, 0
	}
	if oldText == "" {
		return lineCount(newText), 0
	}
	if newText == "" {
		return 0, lineCount(oldText)
	}
	state := &editor.DiffState{
		Old: editor.NewBuffer(oldText),
		New: editor.NewBuffer(newText),
	}
	return state.Stats()
}

// diffEdit 对比一处替换的前后文本。找出改动与统计增删都用 DiffView 自己的 diff（不渲染
// 也能算），这里只把它找出的改动区间排成补丁里的行。
func diffEdit(oldText, newText string) editDiff {
	oldLines, newLines := textLines(oldText), textLines(newText)
	d := editDiff{
		oldCount: len(oldLines), newCount: len(newLines),
		shift: strings.Count(newText, "\n") - strings.Count(oldText, "\n"),
	}
	if len(newLines) == 0 {
		// 删除：DiffView 把空文本当作一个空行，会算成新增，所以直接排。
		d.removed = len(oldLines)
		d.lines = prefixed(nil, "-", oldLines)
		return d
	}
	state := &editor.DiffState{
		Old: editor.NewBuffer(strings.Join(oldLines, "\n")),
		New: editor.NewBuffer(strings.Join(newLines, "\n")),
	}
	d.added, d.removed = state.Stats()
	pos := 0
	for _, h := range state.Hunks() {
		d.lines = prefixed(d.lines, " ", oldLines[pos:h.OldStart])
		d.lines = prefixed(d.lines, "-", oldLines[h.OldStart:h.OldEnd])
		d.lines = prefixed(d.lines, "+", newLines[h.NewStart:h.NewEnd])
		pos = h.OldEnd
	}
	d.lines = prefixed(d.lines, " ", oldLines[pos:])
	return d
}

// prefixed 给每一行加上补丁的行首符号，追加到 dst。
func prefixed(dst []string, mark string, lines []string) []string {
	for _, l := range lines {
		dst = append(dst, mark+l)
	}
	return dst
}

// deleteOnly 报告各处替换是否都只删除、没有新文本。
func deleteOnly(edits []editDiff) bool {
	return len(edits) > 0 && !slices.ContainsFunc(edits, func(e editDiff) bool {
		return e.newCount > 0
	})
}

// diffBody 画写入与编辑的内容：写入是整份新增，编辑是各处替换的前后对比。
func diffBody(it *item, v *callView) {
	edit := it.tool == "edit"
	// 编辑的起始行在执行完附带的数据里，等到那时再建。
	if edit && (!it.done || len(v.starts) != len(v.edits)) {
		return
	}
	if edit && deleteOnly(v.edits) {
		deletedRows(v.args, v.starts)
		return
	}
	if v.diffs == nil {
		v.diffs = buildDiffs(it.tool, v)
	}
	if len(v.diffs) == 0 {
		return
	}
	diffBox(v.diffs)
	if msg := truncatedNote(v.args.Content); !edit && msg != "" {
		ui.Text(msg).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
	}
}

// diffBox 把对比放进浅底的圆角框，超过 panelHeight 时在框内滚动。
func diffBox(ds []*editor.DiffState) {
	c := ui.Current()
	ui.Effect(func() {
		ct := codeTheme(c.Theme())
		for _, d := range ds {
			d.Theme, d.Font = ct, codeFont
			d.Refresh()
		}
	})
	boxed(func() {
		for _, d := range ds {
			editor.DiffView(d).Style(s.Width(s.Fill))
		}
	})
}

// codeBox 把只读的代码视图放进同样的圆角框。
func codeBox(st *editor.State) {
	c := ui.Current()
	ui.Effect(func() {
		st.Theme, st.Font = codeTheme(c.Theme()), codeFont
		st.Refresh()
	})
	boxed(func() {
		ui.Column().Style(s.Padding(8, 10)).Children(func() {
			editor.View(st).Style(s.Width(s.Fill))
		})
	})
}

func boxed(body func()) {
	ui.Column().Style(
		surfaceCodeAttr(), s.Radius(radiusMD), s.Overflow(s.Clip),
	).Children(func() {
		scrolled(body)
	})
}

func fileContent(it *item, v *callView) {
	w := v.window
	if w.Start < 1 || w.End < w.Start {
		if it.result != "" {
			note(it.result, captionSize, s.Palette.TextMuted)
		}
		return
	}
	if v.code == nil {
		text := strings.TrimSuffix(headLines(it.result, w.End-w.Start+1), "\n")
		v.code = readOnlyCode(text, editor.LanguageFor(v.args.Path), "文件内容")
	}
	codeBox(v.code)
}

func overwritten(v *callView) {
	if v.old != nil {
		if v.diffs == nil {
			v.diffs = []*editor.DiffState{fileDiff(v.args.Path, *v.old, v.args.Content)}
		}
		diffBox(v.diffs)
		return
	}
	if v.code == nil {
		head := strings.TrimSuffix(headLines(v.args.Content, diffLines), "\n")
		v.code = readOnlyCode(head, editor.LanguageFor(v.args.Path), "写入的内容")
	}
	codeBox(v.code)
	if msg := truncatedNote(v.args.Content); msg != "" {
		ui.Text(msg).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
	}
}

// truncatedNote 在写入的内容超过 diffLines 行时说明只显示了前面一部分。
func truncatedNote(content string) string {
	if n := lineCount(content); n > diffLines {
		return fmt.Sprintf("仅显示前 %d 行，共 %d 行", diffLines, n)
	}
	return ""
}

// buildDiffs 建写入或编辑的对比：写入对比空文本，编辑排成带真实行号的补丁。
func buildDiffs(tool string, v *callView) []*editor.DiffState {
	if tool == "edit" {
		return []*editor.DiffState{editPatch(v.args.Path, v.edits, v.starts)}
	}
	if v.args.Content == "" {
		return nil
	}
	return []*editor.DiffState{fileDiff(v.args.Path, "", headLines(v.args.Content, diffLines))}
}

// diffState 是对比的统一样式：上下合并，行首有 + 和 -，长行换行，与外层的滚动框配合。
func diffState() *editor.DiffState {
	return &editor.DiffState{
		Layout: editor.DiffUnified, Indicators: editor.DiffClassic,
		ExpandUnchanged: true, Wrap: true, FitContent: true, Font: codeFont,
	}
}

// fileDiff 对比文件前后的内容，行号从 1 数起：新建文件时 old 为空，整份都是新增；
// 覆盖时没有改动的行按 DiffView 原生的做法折叠。
func fileDiff(path, old, text string) *editor.DiffState {
	before := editor.NewBuffer(old)
	after := editor.NewBuffer(text)
	lang := editor.LanguageFor(path)
	before.SetLanguage(lang)
	after.SetLanguage(lang)
	d := diffState()
	d.ExpandUnchanged = false
	d.Old, d.New = before, after
	return d
}

// editPatch 把一次编辑的各处替换排成一份补丁，行号是文件里真实的行号：
// 各处按在原文件中的位置从前到后，新文件的起始行要计入前面各处增删的行数。
func editPatch(path string, edits []editDiff, starts []int) *editor.DiffState {
	var hunks []editor.PatchHunk
	shift := 0
	for _, i := range inFileOrder(starts) {
		e := edits[i]
		hunks = append(hunks, editor.PatchHunk{
			OldStart: starts[i], OldLines: e.oldCount,
			NewStart: starts[i] + shift, NewLines: e.newCount,
			Lines: e.lines,
		})
		shift += e.shift
	}
	d := diffState()
	d.SetPatch(editor.FilePatch{OldName: path, NewName: path, Hunks: hunks})
	return d
}

// inFileOrder 返回各处替换按在原文件中的位置从前到后的下标。
func inFileOrder(starts []int) []int {
	order := make([]int, len(starts))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(x, y int) int { return cmp.Compare(starts[x], starts[y]) })
	return order
}

// deletedRows 画只删除、没有新增的编辑：新文本为空时 DiffView 会多出一行空行，
// 所以这种编辑自己画红色的删除行。
func deletedRows(a toolArgs, starts []int) {
	mono := func(text string, extra ...s.Attr) ui.Element {
		return ui.Text(text).Style(
			s.Font(func() string { return codeFont.Family }),
			s.FontSize(codeFont.Size),
			s.Of(extra...),
		)
	}
	ui.Column().Style(s.Radius(radiusMD), s.Overflow(s.Clip)).Children(func() {
		scrolled(func() {
			for _, i := range inFileOrder(starts) {
				for j, line := range textLines(a.Edits[i].OldText) {
					ui.Row().Style(
						s.MinHeight(18), s.Gap(space2), s.Padding(0, space2+2),
						s.Background(bannerBg(s.Palette.Danger)),
					).Children(func() {
						mono(strconv.Itoa(starts[i]+j),
							s.TextColor(s.Palette.Danger), s.Width(32), s.TextAlign(s.End))
						mono("-", s.TextColor(s.Palette.Danger))
						mono(line, s.Grow(1)).Selectable()
					})
				}
			}
		})
	})
}

// textLines 把文本拆成行，末尾的换行不另算一行；空文本没有行。
func textLines(str string) []string {
	if str == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(str, "\n"), "\n")
}

// headLines 返回文本的前 n 行。
func headLines(str string, n int) string {
	end := 0
	for line := range strings.Lines(str) {
		if n == 0 {
			break
		}
		end += len(line)
		n--
	}
	return str[:end]
}
