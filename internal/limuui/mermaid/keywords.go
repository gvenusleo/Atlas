// 改编自 github.com/firede/limu/limumygo v0.5.1（MIT 许可），用于解除对不兼容 MyGo 1.0 的 limumygo 模块的依赖。
package mermaid

import (
	_ "embed"
	"encoding/json/v2"
	"strings"
	"sync"

	"github.com/firede/limu/diagram"
)

//go:embed keywords.json
var keywordsJSON []byte

type keywords struct {
	starts, inline map[string]bool
}

type keywordFile struct {
	Common     string            `json:"common"`
	Directions string            `json:"directions"`
	Starts     map[string]string `json:"starts"`
	Inline     map[string]string `json:"inline"`
}

func set(words string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(words) {
		m[w] = true
	}
	return m
}

var file = sync.OnceValue(func() keywordFile {
	var f keywordFile
	if err := json.Unmarshal(keywordsJSON, &f); err != nil {
		panic("mermaid: keywords.json: " + err.Error())
	}
	return f
})

var tables = sync.OnceValue(func() map[diagram.Type]keywords {
	f := file()
	t := map[diagram.Type]keywords{}
	var all strings.Builder
	for typ, words := range f.Starts {
		t[diagram.Type(typ)] = keywords{set(words + " " + f.Common), set(f.Inline[typ])}
		all.WriteString(words + " ")
	}
	t[""] = keywords{set(all.String() + f.Common), nil}
	return t
})

func keywordsOf(t diagram.Type) keywords {
	if k, ok := tables()[t]; ok {
		return k
	}
	return tables()[""]
}

var directions = sync.OnceValue(func() map[string]bool { return set(file().Directions) })
