package desktop

import (
	"regexp"

	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

var markdownTaskMarker = regexp.MustCompile(`^(?:[-+*]|[0-9]{1,9}[.)])[\t ]+\[([ xX])\]`)

func (a *App) canEditMarkdown(ch *chat, tb *fileTab) bool {
	return a.current == ch && ch.files != nil && len(ch.files.tabs) > 0 &&
		ch.files.tabs[ch.files.active] == tb && ch.panelOpen(filesPanel) &&
		tb.ed != nil && peekSig(tb.renderSig) && isMarkdown(tb.path) &&
		!tb.loading && !tb.reloading && !tb.saving && !tb.changed && !tb.gone &&
		a.unsaved.ch == nil && a.wt.recoveries[ch.id].Root == "" && !a.worktreeBlocked(tb.path)
}

// editMarkdownTask 以解析结果定位清单标记，引用和嵌套列表可能有多个前缀。
func editMarkdownTask(buf *editor.Buffer, ext parser.Extensions, line int, checked bool) {
	snap := buf.Snapshot()
	if line < 1 || line > snap.LineCount() {
		return
	}
	src := snap.String()
	doc := parser.New(ext)
	doc.Set(src)
	start, end := snap.LineStart(line-1), snap.LineEnd(line-1)
	offset := -1
	for i := 1; i < doc.Len(); i++ {
		item := doc.Block(i)
		if item.Kind != parser.Item || item.Task == parser.NoTask ||
			item.Start < start || item.Start >= end {
			continue
		}
		marker := markdownTaskMarker.FindStringSubmatchIndex(src[item.Start:end])
		if marker == nil || offset >= 0 {
			return
		}
		offset = item.Start + marker[2]
	}
	if offset < 0 || (src[offset] != ' ') == checked {
		return
	}
	mark := " "
	if checked {
		mark = "x"
	}
	buf.Edit(editor.Edit{Start: offset, End: offset + 1, Text: mark})
}
