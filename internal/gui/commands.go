package gui

import (
	"cmp"
	"strings"
	"unicode"
)

// findCommandCompletion 查找光标处的斜杠命令候选。内置命令必须单独发送，因为选中后会立即执行。
func (ch *chat) findCommandCompletion(text string, caret, end int) completion {
	if caret != end {
		return completion{}
	}
	runes := []rune(text)
	if caret > len(runes) {
		return completion{}
	}
	if mentionStart(runes[:caret]) >= 0 {
		return completion{}
	}
	from := caret
	for from > 0 && !unicode.IsSpace(runes[from-1]) {
		from--
	}
	if from == caret || runes[from] != '/' {
		return completion{}
	}
	to := caret
	for to < len(runes) && !unicode.IsSpace(runes[to]) {
		to++
	}
	word := string(runes[from:to])
	prefix := strings.ToLower(word)
	standalone := strings.TrimSpace(text) == word
	// 将已有的分隔空白原样插回，使补全后的光标落在分隔符之后。
	var separator string
	if to < len(runes) {
		separator = string(runes[to])
		to++
	}
	cur := completion{text: text, from: from, to: to}
	for _, cmd := range ch.commands {
		name := "/" + cmd.Name
		run := cmd.Input == nil
		canRun := standalone && len(ch.attachments) == 0 && ch.preparing == 0 &&
			!ch.run.Running && ch.queueEditing == nil
		if (run && !canRun) || !strings.HasPrefix(strings.ToLower(name), prefix) {
			continue
		}
		hint := cmd.Description
		if run && cmd.Name == "compact" {
			hint = cmp.Or(hint, "压缩当前会话上下文") + " · 立即执行"
		} else if run {
			hint = cmp.Or(hint, "立即执行")
		}
		opt := option{name: name, hint: hint, insert: name + separator, run: run}
		if !run {
			opt.insert = name + cmp.Or(separator, " ")
			if ch.agentID == "" {
				opt.tag = "Skill"
			} else if cmd.Input != nil && cmd.Input.Hint != "" {
				opt.tag = cmd.Input.Hint
			}
		}
		cur.options = append(cur.options, opt)
	}
	return cur
}
