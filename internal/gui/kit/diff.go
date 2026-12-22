package kit

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// DiffLines 是写入内容最多显示的行数。
const (
	DiffLines = 300
	maxMyersD = 1024
)

// DiffBadgeHeight 是桌面端默认 DiffPill 的高度。
const DiffBadgeHeight = ControlHeightSM - Space1

// EditDiff 是编辑里一处替换的行级对比。
type EditDiff struct {
	Lines              []string // 补丁里的行：空格开头不变，- 删除，+ 新增
	OldCount, NewCount int      // 替换前后的行数
	Added, Removed     int      // 增删的行数
	Shift              int      // 这处替换使文件多出的换行数，累计到后面各处在新文件里的起始行
}

// DiffLineStats 仅统计两段文本的增删行数：先按行裁剪公共前后缀，再对变化区间求最短编辑距离，
// 避免在折叠态为统计数字构造完整的编辑器缓冲与 rope。
func DiffLineStats(oldText, newText string) (added, removed int) {
	if oldText == newText {
		return 0, 0
	}
	if oldText == "" {
		return LineCount(newText), 0
	}
	if newText == "" {
		return 0, LineCount(oldText)
	}
	a := strings.TrimSuffix(oldText, "\n")
	b := strings.TrimSuffix(newText, "\n")
	if a == b {
		return 0, 0
	}
	a, b, aEmpty, bEmpty := trimCommonLineEdges(a, b)
	if aEmpty && bEmpty {
		return 0, 0
	}
	if aEmpty {
		return strings.Count(b, "\n") + 1, 0
	}
	if bEmpty {
		return 0, strings.Count(a, "\n") + 1
	}
	oldLines := strings.Split(a, "\n")
	newLines := strings.Split(b, "\n")
	if d, ok := myersEditDistance(oldLines, newLines, maxMyersD); ok {
		n, m := len(oldLines), len(newLines)
		return (d + m - n) / 2, (d + n - m) / 2
	}
	return fallbackLineDiffStats(oldLines, newLines)
}

func trimCommonLineEdges(a, b string) (remA, remB string, aEmpty, bEmpty bool) {
	minLen := min(len(a), len(b))
	p := 0
	for p < minLen && a[p] == b[p] {
		p++
	}
	switch {
	case p == len(a) && b[p] == '\n':
		return "", b[p+1:], true, false
	case p == len(b) && a[p] == '\n':
		return a[p+1:], "", false, true
	default:
		cut := strings.LastIndexByte(a[:p], '\n') + 1
		a, b = a[cut:], b[cut:]
	}

	minLen = min(len(a), len(b))
	q := 0
	for q < minLen && a[len(a)-1-q] == b[len(b)-1-q] {
		q++
	}
	switch {
	case q == len(a) && len(b) > q && b[len(b)-1-q] == '\n':
		return "", b[:len(b)-1-q], true, false
	case q == len(b) && len(a) > q && a[len(a)-1-q] == '\n':
		return a[:len(a)-1-q], "", false, true
	case q > 0:
		tail := a[len(a)-q:]
		if nl := strings.IndexByte(tail, '\n'); nl >= 0 {
			drop := len(tail) - nl
			a, b = a[:len(a)-drop], b[:len(b)-drop]
		}
	}
	return a, b, false, false
}

func myersEditDistance(a, b []string, maxD int) (int, bool) {
	n, m := len(a), len(b)
	limit := min(n+m, maxD)
	offset := limit + 1
	v := make([]int, 2*limit+3)
	for d := range limit + 1 {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				return d, true
			}
		}
	}
	return 0, false
}

func fallbackLineDiffStats(a, b []string) (added, removed int) {
	counts := make(map[string]int, len(a))
	for _, line := range a {
		counts[line]++
	}
	common := 0
	for _, line := range b {
		if counts[line] > 0 {
			counts[line]--
			common++
		}
	}
	return len(b) - common, len(a) - common
}

// DiffEdit 对比一处替换的前后文本并排成补丁行。
func DiffEdit(oldText, newText string) EditDiff {
	oldLines, newLines := TextLines(oldText), TextLines(newText)
	d := EditDiff{
		OldCount: len(oldLines), NewCount: len(newLines),
		Shift: strings.Count(newText, "\n") - strings.Count(oldText, "\n"),
	}
	if len(newLines) == 0 {
		d.Removed = len(oldLines)
		d.Lines = prefixedLines(nil, "-", oldLines)
		return d
	}
	state := &editor.DiffState{
		Old: editor.NewBuffer(strings.Join(oldLines, "\n")),
		New: editor.NewBuffer(strings.Join(newLines, "\n")),
	}
	d.Added, d.Removed = state.Stats()
	pos := 0
	for _, h := range state.Hunks() {
		d.Lines = prefixedLines(d.Lines, " ", oldLines[pos:h.OldStart])
		d.Lines = prefixedLines(d.Lines, "-", oldLines[h.OldStart:h.OldEnd])
		d.Lines = prefixedLines(d.Lines, "+", newLines[h.NewStart:h.NewEnd])
		pos = h.OldEnd
	}
	d.Lines = prefixedLines(d.Lines, " ", oldLines[pos:])
	return d
}

func prefixedLines(dst []string, mark string, lines []string) []string {
	for _, l := range lines {
		dst = append(dst, mark+l)
	}
	return dst
}

// DeleteOnly 报告各处替换是否都只删除、没有新文本。
func DeleteOnly(edits []EditDiff) bool {
	return len(edits) > 0 && !slices.ContainsFunc(edits, func(e EditDiff) bool {
		return e.NewCount > 0
	})
}

// DiffState 构造统一风格的上下合并对比状态。
func DiffState(font editor.Font) *editor.DiffState {
	return &editor.DiffState{
		Layout: editor.DiffUnified, Indicators: editor.DiffClassic,
		ExpandUnchanged: true, Wrap: true, FitContent: true, Font: font,
	}
}

// FileDiff 对比文件前后的内容，覆盖时未改动行按原生方式折叠。
func FileDiff(path, old, text string, font editor.Font) *editor.DiffState {
	before := editor.NewBuffer(old)
	after := editor.NewBuffer(text)
	lang := editor.LanguageFor(path)
	before.SetLanguage(lang)
	after.SetLanguage(lang)
	d := DiffState(font)
	d.ExpandUnchanged = false
	d.Old, d.New = before, after
	return d
}

// EditPatch 将一次编辑的各处替换排成带真实行号的补丁。
func EditPatch(path string, edits []EditDiff, starts []int, font editor.Font) *editor.DiffState {
	var hunks []editor.PatchHunk
	shift := 0
	for _, i := range InFileOrder(starts) {
		e := edits[i]
		hunks = append(hunks, editor.PatchHunk{
			OldStart: starts[i], OldLines: e.OldCount,
			NewStart: starts[i] + shift, NewLines: e.NewCount,
			Lines: e.Lines,
		})
		shift += e.Shift
	}
	d := DiffState(font)
	d.SetPatch(editor.FilePatch{OldName: path, NewName: path, Hunks: hunks})
	return d
}

// ReadOnlyCode 构造只读代码缓冲状态。
func ReadOnlyCode(text string, lang *editor.Language, font editor.Font, label string) *editor.State {
	buf := editor.NewBuffer(text)
	buf.SetLanguage(lang)
	return &editor.State{
		Buffer: buf, ReadOnly: true, SoftWrap: true, FitContent: true,
		LineNumbers: editor.LineNumbersOff, NoFolding: true, NoActiveLine: true,
		NoIndentGuides: true, NoScrollPastEnd: true, Font: font, Label: label,
	}
}

// InFileOrder 返回各处替换按在原文件中的位置从前到后的下标。
func InFileOrder(starts []int) []int {
	order := make([]int, len(starts))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(x, y int) int { return cmp.Compare(starts[x], starts[y]) })
	return order
}

// TruncatedNote 在写入内容超过 DiffLines 行时说明仅显示前一部分。
func TruncatedNote(content string) string {
	if n := LineCount(content); n > DiffLines {
		return fmt.Sprintf("仅显示前 %d 行，共 %d 行", DiffLines, n)
	}
	return ""
}

// TextLines 把文本拆成行，末尾的换行不另算一行；空文本没有行。
func TextLines(str string) []string {
	if str == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(str, "\n"), "\n")
}

// HeadLines 返回文本的前 n 行。
func HeadLines(str string, n int) string {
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

// DiffPill 渲染工具或步骤组的增删行统计徽标（+N −M）。
func DiffPill(counts func() (added, removed int)) ui.Element {
	return DiffPillSized(counts, DiffBadgeHeight, CaptionSize)
}

// DiffPillSized 按指定高度与字号渲染增删行统计徽标（+N −M），供桌面与移动端各自对齐高度标尺。
func DiffPillSized(
	counts func() (added, removed int), height, fontSize float32,
) ui.Element {
	return ui.Row().Style(
		s.Height(height), s.NoShrink(true), s.Radius(RadiusXS), s.Overflow(s.Clip),
	).Children(func() {
		ui.Row().Style(
			s.Height(height), s.Align(s.Center), s.Padding(0, Space1+2),
			s.Background(PillBg(s.Palette.Success)),
		).Children(func() {
			ui.Text(func() string {
				ad, _ := counts()
				return fmt.Sprintf("+%d", ad)
			}).ContentTransition(ui.ContentTransition{Numeric: true}).
				Style(s.FontSize(fontSize), s.TextColor(s.Palette.Success), s.SingleLine(true))
		})
		ui.Row().Style(
			s.Height(height), s.Align(s.Center), s.Padding(0, Space1+2),
			s.Background(PillBg(s.Palette.Danger)),
		).Children(func() {
			ui.Text(func() string {
				_, rm := counts()
				return fmt.Sprintf("−%d", rm)
			}).ContentTransition(ui.ContentTransition{Numeric: true}).
				Style(s.FontSize(fontSize), s.TextColor(s.Palette.Danger), s.SingleLine(true))
		})
	})
}
