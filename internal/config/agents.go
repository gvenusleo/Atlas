package config

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// AgentsFile 是外部 ACP Agent 配置文件在配置目录下的文件名。
const AgentsFile = "agents.json"

// AgentsConfig 是 agents.json 的结构。
type AgentsConfig struct {
	// DefaultAgent 为新会话默认选用的外部 Agent 标识；空字符串表示内置 Atlas。
	DefaultAgent string        `json:"default_agent,omitempty"`
	Agents       []AgentConfig `json:"agents,omitempty"`
}

// AgentConfig 描述一个通过 ACP 协议（stdio）接入的外部 Agent。
type AgentConfig struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Enabled bool              `json:"enabled"`
}

// LoadAgents 读取 ~/.atlas/agents.json，等价于 LoadAgentsFrom(Dir())。
func LoadAgents() (*AgentsConfig, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	return LoadAgentsFrom(dir)
}

// LoadAgentsFrom 读取 dir 下的 agents.json 并校验；文件缺失视为零配置。
func LoadAgentsFrom(dir string) (*AgentsConfig, error) {
	cfg, _, err := LoadAgentsSnapshot(dir)
	return cfg, err
}

// LoadAgentsSnapshot 返回解析后的外部 Agent 配置与同一次读取的原始内容，供保存时检查冲突。
func LoadAgentsSnapshot(dir string) (*AgentsConfig, []byte, error) {
	path := filepath.Join(dir, AgentsFile)
	cfg := &AgentsConfig{}
	data, err := readOptional(path)
	if err != nil {
		return nil, nil, err
	}
	if data == nil {
		return cfg, nil, nil
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, data, nil
}

// SaveAgents 校验后以 0o600 权限原子写入 agents.json，并检查磁盘并发冲突。
func SaveAgents(dir string, cfg *AgentsConfig, original []byte) ([]byte, error) {
	if cfg == nil {
		cfg = &AgentsConfig{}
	}
	path := filepath.Join(dir, AgentsFile)
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := checkSnapshot(path, original); err != nil {
		return nil, err
	}
	return writeJSON(path, cfg, 0o600, original)
}

// Validate 校验外部 Agent 标识唯一性、必填字段与合法字符。
func (c *AgentsConfig) Validate() error {
	seen := make(map[string]bool, len(c.Agents))
	for i, a := range c.Agents {
		if err := ValidateAgentID(a.ID); err != nil {
			return fmt.Errorf("agents[%d].id: %w", i, err)
		}
		if seen[a.ID] {
			return fmt.Errorf("agents[%d].id = %q 重复", i, a.ID)
		}
		seen[a.ID] = true
		if strings.TrimSpace(a.Name) == "" {
			return fmt.Errorf("agents[%d](%s) 缺少名称", i, a.ID)
		}
		if strings.TrimSpace(a.Command) == "" {
			return fmt.Errorf("agents[%d](%s) 缺少启动命令", i, a.ID)
		}
		if strings.ContainsRune(a.Command, 0) {
			return fmt.Errorf("agents[%d](%s) 启动命令包含非法空字节", i, a.ID)
		}
		for _, arg := range a.Args {
			if strings.ContainsRune(arg, 0) {
				return fmt.Errorf("agents[%d](%s) 启动参数包含非法空字节", i, a.ID)
			}
		}
		for k, v := range a.Env {
			if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
				return fmt.Errorf("agents[%d](%s) 环境变量 %q 无效", i, a.ID, k)
			}
		}
	}
	if c.DefaultAgent != "" && !seen[c.DefaultAgent] {
		return fmt.Errorf("default_agent = %q 未在 agents 中声明", c.DefaultAgent)
	}
	return nil
}

// ValidateAgentID 校验外部 Agent 标识：仅允许小写字母、数字、连字符与下划线，
// 且不得使用保留名 atlas。
func ValidateAgentID(id string) error {
	if id == "" {
		return errors.New("不能为空")
	}
	if id == "atlas" {
		return errors.New("不能使用保留标识 atlas")
	}
	for i, r := range id {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || (i > 0 && (r == '-' || r == '_'))
		if !ok {
			return fmt.Errorf("%q 只能以小写字母或数字开头，并包含小写字母、数字、- 或 _", id)
		}
	}
	return nil
}

// Find 按标识查找外部 Agent 配置。
func (c *AgentsConfig) Find(id string) (AgentConfig, bool) {
	if c == nil || id == "" {
		return AgentConfig{}, false
	}
	for _, a := range c.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return AgentConfig{}, false
}

// EffectiveDefaultAgent 返回当前有效的默认外部 Agent 标识；未设置或已停用时返回空串（内置 Atlas）。
func (c *AgentsConfig) EffectiveDefaultAgent() string {
	if c == nil || c.DefaultAgent == "" {
		return ""
	}
	if a, ok := c.Find(c.DefaultAgent); ok && a.Enabled {
		return a.ID
	}
	return ""
}

// Clone 深拷贝外部 Agent 配置，供界面编辑态隔离原值。
func (c *AgentsConfig) Clone() *AgentsConfig {
	if c == nil {
		return &AgentsConfig{}
	}
	out := &AgentsConfig{DefaultAgent: c.DefaultAgent}
	if len(c.Agents) > 0 {
		out.Agents = make([]AgentConfig, len(c.Agents))
		for i, a := range c.Agents {
			a.Args = slices.Clone(a.Args)
			a.Env = maps.Clone(a.Env)
			out.Agents[i] = a
		}
	}
	return out
}

// SlugifyAgentID 根据展示名生成合法且不与 used 冲突的外部 Agent 标识。
func SlugifyAgentID(name string, used map[string]bool) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		case (r == '-' || r == '_' || r == ' ' || r == '.') && b.Len() > 0 && !prevDash:
			b.WriteByte('-')
			prevDash = true
		}
	}
	base := strings.TrimRight(b.String(), "-")
	if base == "" || base == "atlas" {
		base = "agent"
	}
	if !used[base] {
		return base
	}
	for n := 2; ; n++ {
		cand := base + "-" + strconv.Itoa(n)
		if !used[cand] {
			return cand
		}
	}
}
