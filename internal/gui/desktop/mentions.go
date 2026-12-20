package desktop

import (
	"cmp"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// mentionLimit 是路径筛选最多列出的项数，@ 补全与文件树的筛选都用它。
const mentionLimit = 50

// mentionCompletion 返回光标处的 @ 词的候选：路径里包含它已输入的部分的文件与目录。
// 输入框里选了一段文字、或光标不在 @ 词里时没有。
func (a *App) mentionCompletion(ch *chat, text string, caret, end int) completion {
	if caret != end {
		return completion{}
	}
	from, to, query := findMention(text, caret)
	if from < 0 {
		return completion{}
	}
	if ch.index.stale(ch.cwd) {
		a.loadPaths(ch)
	}
	options := ch.menu.mention.get(rankKey{query, ch.index.version}, func() []option {
		return pathEntryOptions(ch.index.entries, query)
	})
	if len(options) == 0 && ch.index.loading {
		options = []option{{name: "正在索引文件…", disabled: true}}
	}
	return completion{text: text, from: from, to: to, options: options}
}

// findMention 返回 text 里光标 caret（rune 偏移）处正在输入的 @ 词：它在 text 里的 rune
// 区间 [from, to)，与 @ 后面光标前已输入的路径；光标不在 @ 词里时 from 为 -1。
// 不带引号的词到光标为止，后面的字不属于它；带引号的词到闭合的引号为止。
func findMention(text string, caret int) (from, to int, query string) {
	runes := []rune(text)
	if caret > len(runes) {
		return -1, 0, ""
	}
	before := runes[:caret]
	if from = mentionStart(before); from < 0 {
		return -1, 0, ""
	}
	query, quoted := strings.CutPrefix(string(before[from+1:]), `"`)
	to = caret
	if quoted {
		for i := caret; i < len(runes) && runes[i] != '\n'; i++ {
			if runes[i] == '"' && !isEscaped(runes, i) {
				to = i + 1
				break
			}
		}
	}
	return from, to, query
}

// mentionStart 返回 before 末尾那个 @ 词的 @ 的下标，没有时返回 -1。@ 要在词首：前面
// 不能是 ASCII 字母或数字，这样邮箱不算，而紧跟在汉字后面的 @ 算。词里不含空白，
// 只有 @" 开头的、路径带空白的词可以含空白，直到再遇到引号。
func mentionStart(before []rune) int {
	for i, r := range slices.Backward(before) {
		if r == '\n' {
			break
		}
		if r == '"' && !isEscaped(before, i) {
			if i > 0 && before[i-1] == '@' && atWordStart(before, i-1) {
				return i - 1
			}
			break
		}
	}
	for i, r := range slices.Backward(before) {
		if unicode.IsSpace(r) {
			break
		}
		if r == '@' {
			if atWordStart(before, i) {
				return i
			}
			break
		}
	}
	return -1
}

// isEscaped 报告 runes[i] 是否被前面连续的奇数个反斜杠转义。
func isEscaped(runes []rune, i int) bool {
	n := 0
	for i > 0 && runes[i-1] == '\\' {
		n++
		i--
	}
	return n%2 == 1
}

// atWordStart 报告 runes[i] 前面是不是词的边界：开头，或不是 ASCII 字母与数字。
func atWordStart(runes []rune, i int) bool {
	if i == 0 {
		return true
	}
	r := runes[i-1]
	return r >= utf8.RuneSelf || !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

// pathEntryOptions 使用预计算索引排序并生成补全选项。
func pathEntryOptions(entries []pathEntry, query string) []option {
	ranked := rankPathEntries(entries, query, mentionLimit, false)
	options := make([]option, len(ranked))
	for i, p := range ranked {
		options[i] = pathOption(p)
	}
	return options
}

// rankPathEntries 基于预计算的小写路径、文件名边界与深度打分排序，消除按键时的逐项字符串分配。
func rankPathEntries(entries []pathEntry, query string, limit int, filesOnly bool) []string {
	if limit <= 0 || len(entries) == 0 {
		return nil
	}
	type hit struct {
		path         string
		score, depth int
	}
	query = strings.ToLower(query)
	var hits []hit
	for _, e := range entries {
		if filesOnly && e.isDir {
			continue
		}
		name := e.lower[e.baseStart:e.baseEnd]
		var score int
		switch {
		case name == query:
			score = 4
		case strings.HasPrefix(name, query):
			score = 3
		case strings.Contains(name, query):
			score = 2
		case strings.Contains(e.lower, query):
			score = 1
		default:
			continue
		}
		hits = append(hits, hit{path: e.orig, score: score, depth: e.depth})
	}
	slices.SortFunc(hits, func(x, y hit) int {
		return cmp.Or(cmp.Compare(y.score, x.score), cmp.Compare(x.depth, y.depth),
			cmp.Compare(len(x.path), len(y.path)), cmp.Compare(x.path, y.path))
	})
	n := min(len(hits), limit)
	ranked := make([]string, n)
	for i := range n {
		ranked[i] = hits[i].path
	}
	return ranked
}

// pathOption 是一个文件或目录（以 / 结尾）在列表里的一项：图标按类型，名称是文件名，
// 说明是所在的目录，选中后换成 @路径，路径带空白时加引号。
func pathOption(p string) option {
	dir, name := path.Split(strings.TrimSuffix(p, "/"))
	if strings.HasSuffix(p, "/") {
		name += "/"
	}
	return option{
		name: name, hint: strings.TrimSuffix(dir, "/"), icon: fileIcon(p), insert: pathMention(p) + " ",
	}
}

func pathMention(p string) string {
	if strings.ContainsRune(p, '"') || strings.ContainsFunc(p, unicode.IsSpace) {
		p = strconv.Quote(p)
	}
	return "@" + p
}

func insertFileMentions(ch *chat, input *ui.TextAreaElement, paths []string) {
	mentions := make([]string, len(paths))
	for i, p := range paths {
		mentions[i] = pathMention(filepath.ToSlash(relOrAbs(ch.cwd, p)))
	}
	text := strings.Join(mentions, " ") + " "
	start, end := input.TextSelection()
	runes := []rune(ch.inputText())
	if start > 0 && start <= len(runes) && !unicode.IsSpace(runes[start-1]) {
		text = " " + text
	}
	// 复用选区后的空格，让光标落在分隔符之后。
	if end < len(runes) && runes[end] == ' ' {
		end++
	}
	input.ReplaceText(start, end, text).Focus()
	ch.input = ch.inputSig.Peek()
}

func quoteLinesLabel(start, end int) string {
	if end > start {
		return fmt.Sprintf("引用 L%d-L%d", start, end)
	}
	return fmt.Sprintf("引用 L%d", start)
}

func quoteOldLinesLabel(start, end int) string {
	if end > start {
		return fmt.Sprintf("引用旧版 L%d-L%d", start, end)
	}
	return fmt.Sprintf("引用旧版 L%d", start)
}

func (a *App) quotePathToComposer(ch *chat, targetPath string) bool {
	if ch.loading || (ch.queueEditing != nil && ch.queueEditing.saving) {
		a.showToast("当前无法插入引用，请稍后再试")
		return false
	}
	if filepath.IsAbs(targetPath) {
		targetPath = relOrAbs(ch.cwd, targetPath)
	}
	return a.appendComposerRef(ch, pathMention(filepath.ToSlash(targetPath)))
}

func (a *App) quoteLinesToComposer(ch *chat, targetPath string, start, end int) bool {
	if ch.loading || (ch.queueEditing != nil && ch.queueEditing.saving) {
		a.showToast("当前无法插入引用，请稍后再试")
		return false
	}
	if filepath.IsAbs(targetPath) {
		targetPath = relOrAbs(ch.cwd, targetPath)
	}
	ref := fmt.Sprintf("%s#L%d", pathMention(filepath.ToSlash(targetPath)), start)
	if end > start {
		ref = fmt.Sprintf("%s#L%d-L%d", pathMention(filepath.ToSlash(targetPath)), start, end)
	}
	return a.appendComposerRef(ch, ref)
}

func (a *App) quoteOldLinesToComposer(ch *chat, targetPath string, start, end int) bool {
	if ch.loading || (ch.queueEditing != nil && ch.queueEditing.saving) {
		a.showToast("当前无法插入引用，请稍后再试")
		return false
	}
	if filepath.IsAbs(targetPath) {
		targetPath = relOrAbs(ch.cwd, targetPath)
	}
	ref := fmt.Sprintf("%s（旧版 L%d）", pathMention(filepath.ToSlash(targetPath)), start)
	if end > start {
		ref = fmt.Sprintf("%s（旧版 L%d-L%d）", pathMention(filepath.ToSlash(targetPath)), start, end)
	}
	return a.appendComposerRef(ch, ref)
}

func (a *App) quoteCommitLinesToComposer(
	ch *chat, targetPath, shortHash string, start, end int,
) bool {
	if ch.loading || (ch.queueEditing != nil && ch.queueEditing.saving) {
		a.showToast("当前无法插入引用，请稍后再试")
		return false
	}
	if filepath.IsAbs(targetPath) {
		targetPath = relOrAbs(ch.cwd, targetPath)
	}
	tag := "提交"
	if shortHash != "" {
		tag = "提交 " + shortHash
	}
	ref := fmt.Sprintf("%s（%s L%d）", pathMention(filepath.ToSlash(targetPath)), tag, start)
	if end > start {
		ref = fmt.Sprintf("%s（%s L%d-L%d）",
			pathMention(filepath.ToSlash(targetPath)), tag, start, end)
	}
	return a.appendComposerRef(ch, ref)
}

func (a *App) appendComposerRef(ch *chat, ref string) bool {
	cur := ch.inputText()
	if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
		cur += " "
	}
	ch.setInput(cur + ref + " ")
	setSig(ch.inspectorExpandedSig, false)
	ui.Flush()
	ch.focusComposerEnd()
	return true
}

// quoteMarkdownToComposer 将选中的 Markdown 片段格式化为引用块追加到输入框并聚焦。
func (a *App) quoteMarkdownToComposer(ch *chat, selection string) bool {
	if ch == nil || ch.loading || (ch.queueEditing != nil && ch.queueEditing.saving) {
		a.showToast("当前无法插入引用，请稍后再试")
		return false
	}
	trimmed := strings.Trim(selection, "\r\n")
	if strings.TrimSpace(trimmed) == "" {
		return false
	}
	var b strings.Builder
	for line := range strings.SplitSeq(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n") {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		if line == "" {
			b.WriteByte('>')
		} else {
			b.WriteString("> ")
			b.WriteString(line)
		}
	}
	cur := ch.inputText()
	var next string
	switch {
	case cur == "":
		next = b.String() + "\n\n"
	case strings.HasSuffix(cur, "\n\n"):
		next = cur + b.String() + "\n\n"
	case strings.HasSuffix(cur, "\n"):
		next = cur + "\n" + b.String() + "\n\n"
	default:
		next = cur + "\n\n" + b.String() + "\n\n"
	}
	ch.setInput(next)
	setSig(ch.inspectorExpandedSig, false)
	ui.Flush()
	ch.focusComposerEnd()
	return true
}
