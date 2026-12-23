package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/llm"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// modelInfo 是配置里声明的一个模型。可用（Supported）是指协议已实现、支持工具调用。
type modelInfo struct {
	Ref            string
	Name           string
	Images         bool
	ThinkingLevels []agent.ThinkingLevel
	Supported      bool
}

// listModels 列出 providers 里声明的全部模型，按显示名排序，不分大小写，显示名相同的再按引用排。
func listModels(settings *config.Settings) []modelInfo {
	var models []modelInfo
	for providerID, provider := range settings.Providers {
		_, err := settings.Provider(providerID)
		for modelID, metadata := range provider.Models {
			models = append(models, modelInfo{
				Ref:            providerID + "/" + modelID,
				Name:           cmp.Or(metadata.Name, modelID),
				Images:         metadata.Modalities.AcceptsImages(),
				ThinkingLevels: thinkingOptions(metadata),
				Supported:      err == nil && llm.Supports(string(provider.WireAPI)),
			})
		}
	}
	slices.SortFunc(models, func(a, b modelInfo) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.Ref, b.Ref))
	})
	return models
}

// pickModel 为会话选模型：preferred（上次用的）可用就用它，否则用配置的默认模型，再否则用清单里
// 第一个可用的。未传入 thinking 且选中默认模型时优先采用 default_thinking；选中的思考深度在
// 目标模型里受支持就保留，否则用它默认的。一个可用的模型都没有时返回错误。
func pickModel(
	settings *config.Settings, preferred string, thinking agent.ThinkingLevel,
) (string, agent.ThinkingLevel, error) {
	models := listModels(settings)
	selected := func(m modelInfo) (string, agent.ThinkingLevel, error) {
		want := thinking
		if want == "" && (settings.DefaultModel == "" || m.Ref == settings.DefaultModel) {
			want = agent.ThinkingLevel(settings.DefaultThinking)
		}
		return m.Ref, fitLevel(m, want), nil
	}
	for _, ref := range []string{preferred, settings.DefaultModel} {
		i := slices.IndexFunc(models, func(m modelInfo) bool { return m.Supported && m.Ref == ref })
		if i >= 0 {
			return selected(models[i])
		}
	}
	if i := slices.IndexFunc(models, func(m modelInfo) bool { return m.Supported }); i >= 0 {
		return selected(models[i])
	}
	return "", "", errors.New(
		"没有可用的模型：请在 ~/.atlas/settings.json 的 providers 里声明模型，并用 default_model 指定默认模型")
}

// chooseModel 选出会话该用的模型并配好（见 pickModel）。一个可用的模型都没有时 ref 为空，配不起来
// （缺凭据等）时 model 只有引用，都不算失败：会话照常打开，要运行时再试一次并报原因。
func (c *Core) chooseModel(
	settings *config.Settings, preferred string, thinking agent.ThinkingLevel,
) (agent.ThinkingLevel, agent.Model) {
	ref, level, err := pickModel(settings, preferred, thinking)
	if err != nil {
		return thinking, agent.Model{Ref: preferred}
	}
	model, err := c.modelConfig(settings, ref, level)
	if err != nil {
		return level, agent.Model{Ref: ref}
	}
	return level, model
}

// fitLevel 返回 model 支持的思考取值：thinking 在其中就是它，否则是 model 的默认档；
// 没有可选项时为空。
func fitLevel(model modelInfo, thinking agent.ThinkingLevel) agent.ThinkingLevel {
	switch {
	case slices.Contains(model.ThinkingLevels, thinking):
		return thinking
	case len(model.ThinkingLevels) > 0:
		return model.ThinkingLevels[0]
	}
	return ""
}

// thinkingOptions 是模型可选的思考档位，由配置的 reasoning_options 展开：effort 给出档位，
// toggle 只有开与关，其余类型不影响选择。空表示没有可选项。
func thinkingOptions(metadata config.Model) []agent.ThinkingLevel {
	var levels []agent.ThinkingLevel
	add := func(level agent.ThinkingLevel) {
		if !slices.Contains(levels, level) {
			levels = append(levels, level)
		}
	}
	for _, option := range metadata.ReasoningOptions {
		switch option.Type {
		case config.ReasoningTypeEffort:
			for _, value := range option.Values {
				// on 属于开关型，写在 effort 里不作数。
				if level := agent.ThinkingLevel(value); level.Valid() && level != agent.ThinkingOn {
					add(level)
				}
			}
		case config.ReasoningTypeToggle:
			add(agent.ThinkingOn)
			add(agent.ThinkingOff)
		}
	}
	return levels
}

func thinkingLabel(level agent.ThinkingLevel) string {
	s := string(level)
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func thinkingValues(levels []agent.ThinkingLevel) []protocol.ConfigValue {
	if len(levels) == 0 {
		return nil
	}
	out := make([]protocol.ConfigValue, len(levels))
	for i, l := range levels {
		out[i] = protocol.ConfigValue{Value: string(l), Name: thinkingLabel(l)}
	}
	return out
}

// configOptions 是会话的配置项：模型，以及当前模型支持思考时的思考选项。
func configOptions(
	settings *config.Settings, ref string, thinking agent.ThinkingLevel,
) []protocol.ConfigOption {
	model := protocol.ConfigOption{
		ID: protocol.ConfigModel, Name: "模型", Category: protocol.ConfigCategoryModel,
		Type: protocol.ConfigTypeSelect, CurrentValue: ref,
	}
	var levels []agent.ThinkingLevel
	for _, m := range listModels(settings) {
		if !m.Supported {
			continue
		}
		model.Options = append(model.Options, protocol.ConfigValue{
			Value: m.Ref, Name: m.Name, Images: m.Images,
			Thinking: thinkingValues(m.ThinkingLevels),
		})
		if m.Ref == ref {
			levels = m.ThinkingLevels
		}
	}
	options := []protocol.ConfigOption{model}
	if len(levels) > 0 {
		options = append(options, protocol.ConfigOption{
			ID: protocol.ConfigThinking, Name: "思考深度",
			Category: protocol.ConfigCategoryThoughtLevel, Type: protocol.ConfigTypeSelect,
			CurrentValue: string(thinking), Options: thinkingValues(levels),
		})
	}
	return options
}

// modelConfig 校验协议和思考取值、加载凭据并创建客户端，不发起模型请求。
func (c *Core) modelConfig(
	settings *config.Settings, modelRef string, thinkingLevel agent.ThinkingLevel,
) (agent.Model, error) {
	if modelRef == "" {
		return agent.Model{}, fmt.Errorf("请在 ~/.atlas/settings.json 中配置 default_model")
	}
	provider, modelID, metadata, err := settings.ModelRef(modelRef)
	if err != nil {
		return agent.Model{}, err
	}
	if !llm.Supports(string(provider.WireAPI)) {
		return agent.Model{}, fmt.Errorf("协议 %q 尚未实现", provider.WireAPI)
	}
	if thinkingLevel != "" && !slices.Contains(thinkingOptions(metadata), thinkingLevel) {
		return agent.Model{}, fmt.Errorf("模型 %q 未声明支持思考取值 %q", modelRef, thinkingLevel)
	}
	providerID, _, _ := config.ParseModel(modelRef)
	dir, err := config.Dir()
	if err != nil {
		return agent.Model{}, err
	}
	key, err := config.APIKey(dir, providerID, provider.APIKey)
	if err != nil {
		return agent.Model{}, err
	}
	stream, err := llm.NewStream(string(provider.WireAPI), provider.BaseURL, key, modelID,
		metadata.Modalities.AcceptsImages(), metadata.MaxOutput, c.llm)
	if err != nil {
		return agent.Model{}, err
	}
	return agent.Model{Ref: modelRef, ContextWindow: metadata.ContextWindow,
		Images: metadata.Modalities.AcceptsImages(), Stream: stream}, nil
}

// checkCwd 要求工作目录是仍然存在的绝对目录。
func checkCwd(cwd string) error {
	if !filepath.IsAbs(cwd) {
		return fmt.Errorf("会话工作目录 %q 不是绝对路径", cwd)
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return fmt.Errorf("检查会话工作目录 %s 失败: %w", cwd, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("会话工作目录 %s 不是目录", cwd)
	}
	return nil
}

// setConfig 换模型或思考深度：配好新模型，保存，再采用；返回完整的配置项，并推送给所有订阅者。
func (s *session) setConfig(
	ctx context.Context, cn *conn, id, value, extraThinking string,
) ([]protocol.ConfigOption, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	if s.runState.Invalidated || !slices.Contains(s.subscribers, cn) {
		s.mu.Unlock()
		return nil, protocol.ErrNotFound
	}
	ref, thinking, saved := s.model.Ref, s.thinking, s.saved
	s.configuring = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.configuring = false
		s.mu.Unlock()
	}()
	settings, err := config.Load()
	if err != nil {
		return nil, err
	}
	switch id {
	case protocol.ConfigModel:
		ref = value
		if extraThinking != "" {
			thinking = agent.ThinkingLevel(extraThinking)
		} else {
			models := listModels(settings)
			i := slices.IndexFunc(models, func(m modelInfo) bool {
				return m.Ref == ref
			})
			if i >= 0 {
				thinking = fitLevel(models[i], thinking)
			}
		}
	case protocol.ConfigThinking:
		thinking = agent.ThinkingLevel(value)
	default:
		return nil, errors.New("未知的配置项 " + id)
	}
	model, err := s.core.modelConfig(settings, ref, thinking)
	if err != nil {
		return nil, err
	}
	if saved {
		if err := s.core.db.SetModel(ctx, s.id, ref, string(thinking)); err != nil {
			return nil, mapStoreError(err)
		}
	}
	s.mu.Lock()
	s.model, s.thinking, s.cacheTTL = model, thinking, settings.EffectiveCacheTTL()
	s.mu.Unlock()
	options := configOptions(settings, ref, thinking)
	s.broadcast(protocol.ConfigOptionUpdate{ConfigOptions: options})
	s.publishUsage()
	return options, nil
}

// options 读设置，刷新缓存失效时间与当前模型的上下文窗口，并返回最新配置项。
func (s *session) options() ([]protocol.ConfigOption, error) {
	settings, err := config.Load()
	if err != nil {
		return nil, err
	}
	var usageChanged bool
	s.mu.Lock()
	s.cacheTTL = settings.EffectiveCacheTTL()
	if s.model.Ref != "" {
		if _, _, meta, err := settings.ModelRef(s.model.Ref); err == nil &&
			s.model.ContextWindow != meta.ContextWindow {
			s.model.ContextWindow = meta.ContextWindow
			usageChanged = true
		}
	}
	opts := configOptions(settings, s.model.Ref, s.thinking)
	s.mu.Unlock()
	if usageChanged {
		s.publishUsage()
	}
	return opts, nil
}

// readModel 让一条请求拿到相互匹配的模型和思考深度。
func (s *session) readModel() (agent.Model, agent.ThinkingLevel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.model, s.thinking
}

// ensureModel 在会话没有可用的模型时再选一次（设置可能已经改好了）；仍然选不出就返回原因。
func (s *session) ensureModel(ctx context.Context) error {
	// 模型已就绪时走无写锁快路径，避免主会话写库期间阻塞并行旁白请求。
	s.mu.Lock()
	ready := s.model.Stream != nil
	s.mu.Unlock()
	if ready {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	ref, thinking, ok, saved := s.model.Ref, s.thinking, s.model.Stream != nil, s.saved
	s.mu.Unlock()
	if ok {
		return nil
	}
	settings, err := config.Load()
	if err != nil {
		return err
	}
	if ref, thinking, err = pickModel(settings, ref, thinking); err != nil {
		return err
	}
	model, err := s.core.modelConfig(settings, ref, thinking)
	if err != nil {
		return err
	}
	if saved {
		if err := s.core.db.SetModel(ctx, s.id, ref, string(thinking)); err != nil {
			return mapStoreError(err)
		}
	}
	s.mu.Lock()
	s.model, s.thinking, s.cacheTTL = model, thinking, settings.EffectiveCacheTTL()
	s.mu.Unlock()
	s.broadcast(protocol.ConfigOptionUpdate{ConfigOptions: configOptions(settings, ref, thinking)})
	s.publishUsage()
	return nil
}
