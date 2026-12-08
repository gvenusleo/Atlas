package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSaveAndLoadAgentsRoundTripAndConflicts(t *testing.T) {
	dir := t.TempDir()
	want := &AgentsConfig{
		DefaultAgent: "claude-code",
		Agents: []AgentConfig{
			{
				ID:      "claude-code",
				Name:    "Claude Code",
				Command: "npx",
				Args:    []string{"-y", "@agentclientprotocol/claude-agent-acp"},
				Env:     map[string]string{"ANTHROPIC_API_KEY": "secret"},
				Enabled: true,
			},
			{
				ID:      "codex",
				Name:    "Codex",
				Command: "codex-acp",
				Enabled: false,
			},
		},
	}

	snap, err := SaveAgents(dir, want, nil)
	if err != nil {
		t.Fatalf("保存 agents.json 失败：%v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, AgentsFile))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("agents.json 权限 = %o，期望 0600", perm)
		}
	}

	got, snap2, err := LoadAgentsSnapshot(dir)
	if err != nil {
		t.Fatalf("读取 agents.json 失败：%v", err)
	}
	if string(snap) != string(snap2) {
		t.Fatal("保存返回的快照与重新读取不一致")
	}
	if got.EffectiveDefaultAgent() != "claude-code" || len(got.Agents) != 2 ||
		got.Agents[0].Env["ANTHROPIC_API_KEY"] != "secret" || got.Agents[1].Enabled {
		t.Fatalf("往返结果不匹配：%+v", got)
	}

	// 磁盘被外部改动后，使用旧快照保存必须报错。
	if err := os.WriteFile(filepath.Join(dir, AgentsFile), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveAgents(dir, want, snap); err == nil ||
		!strings.Contains(err.Error(), "在磁盘上已变更") {
		t.Fatalf("带冲突的保存应当失败，实际：%v", err)
	}
}

func TestAgentsConfigValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  AgentsConfig
	}{
		{
			name: "reserved id",
			cfg:  AgentsConfig{Agents: []AgentConfig{{ID: "atlas", Name: "Atlas", Command: "a"}}},
		},
		{
			name: "invalid id colon",
			cfg:  AgentsConfig{Agents: []AgentConfig{{ID: "a:b", Name: "A", Command: "a"}}},
		},
		{
			name: "duplicate id",
			cfg: AgentsConfig{Agents: []AgentConfig{
				{ID: "dup", Name: "A", Command: "a"},
				{ID: "dup", Name: "B", Command: "b"},
			}},
		},
		{
			name: "missing command",
			cfg:  AgentsConfig{Agents: []AgentConfig{{ID: "a", Name: "A"}}},
		},
		{
			name: "invalid env key",
			cfg: AgentsConfig{Agents: []AgentConfig{{
				ID: "a", Name: "A", Command: "cmd", Env: map[string]string{"A=B": "1"},
			}}},
		},
		{
			name: "unknown default agent",
			cfg:  AgentsConfig{DefaultAgent: "missing"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.Validate(); err == nil {
				t.Fatalf("%s 应当校验失败", tc.name)
			}
		})
	}
}
