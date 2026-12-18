package desktop

import (
	"slices"
	"strings"
)

// value 保留用户 PATH 原文，owned 只记录 Atlas 自己添加的目录。
type cliPath struct {
	value string
	owned string
}

func (p cliPath) contains(dir string) bool {
	for entry := range strings.SplitSeq(p.value, ";") {
		entry = strings.Trim(strings.TrimSpace(entry), `"`)
		entry = strings.TrimRight(strings.ReplaceAll(entry, "/", `\`), `\`)
		if strings.EqualFold(entry, dir) {
			return true
		}
	}
	return false
}

// owns 仅在用户 PATH 中仍保留 Atlas 原样写入的条目时返回 true。
func (p cliPath) owns(dir string) bool {
	if p.owned == "" || !strings.EqualFold(p.owned, dir) {
		return false
	}
	for entry := range strings.SplitSeq(p.value, ";") {
		if entry == p.owned {
			return true
		}
	}
	return false
}

func (p cliPath) update(dir string, install bool) cliPath {
	if install && p.contains(dir) || !install && !strings.EqualFold(p.owned, dir) {
		return p
	}
	if p.owned != "" {
		// 只移除原样写入的一项，保留用户编辑过的路径、变量和空项。
		entries := strings.Split(p.value, ";")
		if i := slices.Index(entries, p.owned); i >= 0 {
			p.value = strings.Join(slices.Delete(entries, i, i+1), ";")
		}
		p.owned = ""
	}
	if install {
		p.owned = dir
		if p.value == "" {
			p.value = dir
		} else {
			p.value = dir + ";" + p.value
		}
	}
	return p
}
