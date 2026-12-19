package kit

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// ThinkingChoice 表示一个模型可选的思考深度项。
type ThinkingChoice struct {
	Value string
	Label string
}

// ModelChoice 表示一个模型选项及其支持的思考深度列表。
type ModelChoice struct {
	Value    string
	Label    string
	Thinking []ThinkingChoice
}

// ThinkingDisplayName 统一将思考深度枚举值格式化为规范大小写文案。
func ThinkingDisplayName(v string) string {
	switch v {
	case "":
		return ""
	case "xhigh":
		return "XHigh"
	default:
		r, size := utf8.DecodeRuneInString(v)
		return string(unicode.ToUpper(r)) + v[size:]
	}
}

// ProtocolModelThinking 把协议层的思考深度值列表转换为界面选项。
func ProtocolModelThinking(values []protocol.ConfigValue) []ThinkingChoice {
	if len(values) == 0 {
		return nil
	}
	out := make([]ThinkingChoice, len(values))
	for i, v := range values {
		out[i] = ThinkingChoice{
			Value: v.Value,
			Label: cmp.Or(v.Name, ThinkingDisplayName(v.Value)),
		}
	}
	return out
}

// ModelProvider 从形如 "provider/model" 的模型标识中提取提供方名称。
func ModelProvider(ref string) string {
	provider, id, ok := strings.Cut(ref, "/")
	if !ok || provider == "" || id == "" {
		return ""
	}
	return provider
}

// SummarizeModelChoice 汇总当前选中的模型名与思考深度，重名模型附带提供方区分。
func SummarizeModelChoice(
	choices []ModelChoice, modelRef, fallbackLabel, thinking string,
) string {
	model, think := SplitModelChoice(choices, modelRef, fallbackLabel, thinking)
	if model != "" && think != "" {
		return model + " " + think
	}
	return cmp.Or(model, think)
}

// SplitModelChoice 将当前选中的模型名与思考深度拆分为独立文案，便于窄屏下仅截断模型名而保留思考深度。
func SplitModelChoice(
	choices []ModelChoice, modelRef, fallbackLabel, thinking string,
) (modelLabel, thinkingLabel string) {
	modelLabel = cmp.Or(modelRef, fallbackLabel)
	if i := slices.IndexFunc(choices, func(c ModelChoice) bool {
		return c.Value == modelRef
	}); i >= 0 {
		ch := choices[i]
		modelLabel = ch.Label
		if prov := ModelProvider(ch.Value); prov != "" && slices.ContainsFunc(choices,
			func(other ModelChoice) bool {
				return other.Value != "" && other.Value != ch.Value && other.Label == ch.Label
			}) {
			modelLabel += " (" + prov + ")"
		}
		if thinking != "" {
			if j := slices.IndexFunc(ch.Thinking, func(t ThinkingChoice) bool {
				return t.Value == thinking
			}); j >= 0 && ch.Thinking[j].Label != "" {
				return modelLabel, ch.Thinking[j].Label
			}
			return modelLabel, ThinkingDisplayName(thinking)
		}
		return modelLabel, ""
	}
	return modelLabel, ThinkingDisplayName(thinking)
}

// SummarizeSessionModel 从会话配置项中汇总「模型 + 思考深度」紧凑标签，供输入区底栏显示。
func SummarizeSessionModel(options []protocol.ConfigOption) string {
	model, think := SplitSessionModelSummary(options)
	if model != "" && think != "" {
		return model + " " + think
	}
	return cmp.Or(model, think)
}

// SplitSessionModelSummary 从会话配置项中提取分离的模型名与思考深度文案，缺省模型回退为「选择模型」。
func SplitSessionModelSummary(options []protocol.ConfigOption) (modelLabel, thinkingLabel string) {
	var modelOpt protocol.ConfigOption
	hasModel := false
	for _, opt := range options {
		if opt.ID == protocol.ConfigModel || opt.Category == protocol.ConfigCategoryModel {
			modelOpt = opt
			hasModel = true
			break
		}
	}
	if !hasModel || modelOpt.CurrentValue == "" {
		return "选择模型", ""
	}
	choices := make([]ModelChoice, len(modelOpt.Options))
	for i, v := range modelOpt.Options {
		choices[i] = ModelChoice{
			Value:    v.Value,
			Label:    cmp.Or(v.Name, v.Value),
			Thinking: ProtocolModelThinking(v.Thinking),
		}
	}
	thinking := ""
	for _, opt := range options {
		if opt.ID == protocol.ConfigThinking ||
			opt.Category == protocol.ConfigCategoryThoughtLevel {
			thinking = opt.CurrentValue
			break
		}
	}
	modelLabel, thinkingLabel = SplitModelChoice(
		choices, modelOpt.CurrentValue, modelOpt.CurrentValue, thinking,
	)
	return cmp.Or(modelLabel, "选择模型"), thinkingLabel
}

// OrderedConfigOptions 过滤有效配置项并按桌面端统一的语义分类顺序稳定排序。
func OrderedConfigOptions(opts []protocol.ConfigOption) []protocol.ConfigOption {
	var out []protocol.ConfigOption
	for _, opt := range opts {
		if opt.Type == protocol.ConfigTypeBoolean || len(opt.Options) > 0 {
			out = append(out, opt)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.ConfigOption) int {
		return cmp.Compare(configCategoryRank(a.Category), configCategoryRank(b.Category))
	})
	return out
}

func configCategoryRank(cat string) int {
	switch cat {
	case protocol.ConfigCategoryMode:
		return 0
	case protocol.ConfigCategoryModel:
		return 1
	case protocol.ConfigCategoryThoughtLevel:
		return 2
	case protocol.ConfigCategorySpeed:
		return 3
	case protocol.ConfigCategoryModelConfig:
		return 4
	default:
		return 5
	}
}

// CurrentOptionLabel 返回单个选择型配置项当前值的显示文案。
func CurrentOptionLabel(opt protocol.ConfigOption) string {
	for _, v := range opt.Options {
		if v.Value == opt.CurrentValue {
			return cmp.Or(v.Name, v.Value)
		}
	}
	return cmp.Or(opt.CurrentValue, opt.Name)
}

// AcceptsImages 报告当前会话（内置模型或外部 Agent）是否支持图片输入。
func AcceptsImages(
	agentID string, caps protocol.SessionCapabilities, options []protocol.ConfigOption,
) bool {
	if agentID != "" {
		return caps.Images
	}
	for _, opt := range options {
		if opt.ID != protocol.ConfigModel {
			continue
		}
		i := slices.IndexFunc(opt.Options, func(v protocol.ConfigValue) bool {
			return v.Value == opt.CurrentValue
		})
		return i >= 0 && opt.Options[i].Images
	}
	return false
}

// QueueGroupLabel 返回待发队列投递分组的统一标题。
func QueueGroupLabel(group protocol.PromptDelivery) string {
	if group == protocol.PromptInTurn {
		return "插入本轮"
	}
	return "下一轮起依次发送"
}

// PromptPreviewText 把待发或草稿内容块汇总为单行预览文案（首行正文 · N 张图片）。
func PromptPreviewText(prompt []protocol.ContentBlock) string {
	var text string
	var images int
	for _, block := range prompt {
		switch block.Type {
		case protocol.ContentText:
			if text == "" {
				text, _, _ = strings.Cut(strings.TrimSpace(block.Text), "\n")
			}
		case protocol.ContentImage:
			images++
		}
	}
	if images > 0 {
		if text != "" {
			text += " · "
		}
		text += fmt.Sprintf("%d 张图片", images)
	}
	return text
}

// DirShortName 返回目录路径的末段名称，空路径返回「未指定目录」，根路径保留分隔符。
func DirShortName(cwd string) string {
	if cwd == "" {
		return "未指定目录"
	}
	trimmed := strings.TrimRight(cwd, "/\\")
	if trimmed == "" {
		return cwd[:1]
	}
	idx := strings.LastIndexAny(trimmed, "/\\")
	if idx < 0 || idx == len(trimmed)-1 {
		return trimmed
	}
	return trimmed[idx+1:]
}

// DisambiguateDirTitles 为一组工作目录生成短标题，不同路径重名时自动补上一级目录名区分。
func DisambiguateDirTitles(cwds []string) map[string]string {
	titles := make(map[string]string, len(cwds))
	counts := make(map[string]int, len(cwds))
	for _, cwd := range cwds {
		if _, ok := titles[cwd]; ok {
			continue
		}
		base := DirShortName(cwd)
		titles[cwd] = base
		counts[base]++
	}
	for cwd, base := range titles {
		if counts[base] <= 1 {
			continue
		}
		trimmed := strings.TrimRight(cwd, "/\\")
		idx := strings.LastIndexAny(trimmed, "/\\")
		if idx <= 0 {
			continue
		}
		parent := DirShortName(trimmed[:idx])
		if parent != "" && parent != "未指定目录" {
			titles[cwd] = parent + "/" + base
		}
	}
	return titles
}

// GroupSessionLimit 是侧栏与抽屉每个目录组默认展示的最近会话条数，其余收在「显示更多」后。
const GroupSessionLimit = 8

// VisibleGroupSessions 截取目录组当前可见的会话列表：保留前 GroupSessionLimit 条及当前选中的旧会话。
func VisibleGroupSessions(
	sessions []protocol.SessionInfo, selectedID string, showAll bool,
) []protocol.SessionInfo {
	if len(sessions) <= GroupSessionLimit || showAll {
		return sessions
	}
	if selectedID == "" {
		return sessions[:GroupSessionLimit]
	}
	for _, info := range sessions[GroupSessionLimit:] {
		if info.SessionID == selectedID {
			return append(slices.Clone(sessions[:GroupSessionLimit]), info)
		}
	}
	return sessions[:GroupSessionLimit]
}

// OptionValueGroup 表示按提供方或协议分组归类后的一组配置项值。
type OptionValueGroup struct {
	Title  string
	Values []protocol.ConfigValue
}

// GroupOptionValues 按协议声明的 Group 字段对配置项值做稳定分组。
func GroupOptionValues(opt protocol.ConfigOption) []OptionValueGroup {
	var groups []OptionValueGroup
	index := make(map[string]int)
	for _, v := range opt.Options {
		g := v.Group
		i, ok := index[g]
		if !ok {
			i = len(groups)
			index[g] = i
			groups = append(groups, OptionValueGroup{Title: g})
		}
		groups[i].Values = append(groups[i].Values, v)
	}
	if len(groups) == 1 && groups[0].Title != "" {
		groups[0].Title = ""
	}
	return groups
}

// ModelProviders 提取模型选项中去重并排序后的提供方列表。
func ModelProviders(values []protocol.ConfigValue) []string {
	var providers []string
	for _, v := range values {
		if p := ModelProvider(v.Value); p != "" && !slices.Contains(providers, p) {
			providers = append(providers, p)
		}
	}
	slices.Sort(providers)
	return providers
}

// FilterModelGroups 按查询词（大小写不敏感并忽略首尾空白）过滤内置模型列表并按提供方分组
// （单提供方时归并到「模型」）。
func FilterModelGroups(opt protocol.ConfigOption, query string) []OptionValueGroup {
	q := strings.ToLower(strings.TrimSpace(query))
	providers := ModelProviders(opt.Options)
	matches := func(v protocol.ConfigValue) bool {
		if q == "" {
			return true
		}
		return strings.Contains(strings.ToLower(cmp.Or(v.Name, v.Value)), q) ||
			strings.Contains(strings.ToLower(v.Value), q) ||
			strings.Contains(strings.ToLower(ModelProvider(v.Value)), q)
	}
	if len(providers) <= 1 {
		var vals []protocol.ConfigValue
		for _, v := range opt.Options {
			if matches(v) {
				vals = append(vals, v)
			}
		}
		if len(vals) == 0 {
			return nil
		}
		return []OptionValueGroup{{Title: "模型", Values: vals}}
	}
	var groups []OptionValueGroup
	for _, prov := range providers {
		var vals []protocol.ConfigValue
		for _, v := range opt.Options {
			if ModelProvider(v.Value) == prov && matches(v) {
				vals = append(vals, v)
			}
		}
		if len(vals) > 0 {
			groups = append(groups, OptionValueGroup{Title: prov, Values: vals})
		}
	}
	var others []protocol.ConfigValue
	for _, v := range opt.Options {
		if ModelProvider(v.Value) == "" && matches(v) {
			others = append(others, v)
		}
	}
	if len(others) > 0 {
		groups = append(groups, OptionValueGroup{Title: "其他", Values: others})
	}
	return groups
}

// HasExternalSession 报告会话列表中是否存在外部 Agent 会话。
func HasExternalSession(sessions []protocol.SessionInfo) bool {
	return slices.ContainsFunc(sessions, func(info protocol.SessionInfo) bool {
		return info.AgentID != ""
	})
}
