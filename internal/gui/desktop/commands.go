package desktop

import (
	"cmp"
	"strings"
	"unicode"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// findCommandCompletion 查找光标处的斜杠命令候选；选中后一律补全进输入框，不直接发送。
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
	editingInTurn := ch.queueEditing != nil &&
		ch.queueEditing.item.Delivery == protocol.PromptInTurn
	cur := completion{text: text, from: from, to: to}
	for _, cmd := range ch.commands {
		name := "/" + cmd.Name
		if !strings.HasPrefix(strings.ToLower(name), prefix) {
			continue
		}
		isBTW := ch.agentID == "" && cmd.Name == "btw"
		builtinNoInput := ch.agentID == "" && cmd.Input == nil
		if builtinNoInput && (!standalone || len(ch.attachments) != 0 || editingInTurn) {
			continue
		}
		if isBTW && (!standalone || len(ch.attachments) != 0 ||
			ch.queueEditing != nil || !ch.caps.SideChat) {
			continue
		}
		opt := option{name: name, hint: cmd.Description, insert: name + separator}
		if !builtinNoInput {
			opt.insert = name + cmp.Or(separator, " ")
		}
		if ch.agentID == "" && cmd.Input != nil && !isBTW {
			opt.tag = "Skill"
		} else if cmd.Input != nil && cmd.Input.Hint != "" {
			opt.tag = cmd.Input.Hint
		}
		cur.options = append(cur.options, opt)
	}
	return cur
}
