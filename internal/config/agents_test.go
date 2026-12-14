package config_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gvenusleo/atlas/internal/config"
)

func TestSaveAndLoadAgentsRoundTripConflictsAndValidation(t *testing.T) {
	dir := t.TempDir()
	// 非法配置在落盘前即被 SaveAgents 拒绝，不得写出文件。
	for _, invalid := range []config.AgentsConfig{
		{Agents: []config.AgentConfig{{ID: "atlas", Name: "Atlas", Command: "a"}}},
		{Agents: []config.AgentConfig{{ID: "a:b", Name: "A", Command: "a"}}},
		{Agents: []config.AgentConfig{
			{ID: "dup", Name: "A", Command: "a"},
			{ID: "dup", Name: "B", Command: "b"},
		}},
		{Agents: []config.AgentConfig{{ID: "a", Name: "A"}}},
		{Agents: []config.AgentConfig{{
			ID: "a", Name: "A", Command: "cmd", Env: map[string]string{"A=B": "1"},
		}}},
		{DefaultAgent: "missing"},
	} {
		if _, err := config.SaveAgents(dir, &invalid, nil); err == nil {
			t.Fatalf("非法配置 %+v 应当被 SaveAgents 拒绝", invalid)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, config.AgentsFile)); !os.IsNotExist(err) {
		t.Fatalf("拒绝非法配置后不应写出 agents.json：%v", err)
	}

	want := &config.AgentsConfig{
		DefaultAgent: "claude-code",
		Agents: []config.AgentConfig{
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

	snap, err := config.SaveAgents(dir, want, nil)
	if err != nil {
		t.Fatalf("保存 agents.json 失败：%v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, config.AgentsFile))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("agents.json 权限 = %o，期望 0600", perm)
		}
	}

	got, snap2, err := config.LoadAgentsSnapshot(dir)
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
	if err := os.WriteFile(
		filepath.Join(dir, config.AgentsFile), []byte("{}\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := config.SaveAgents(dir, want, snap); err == nil ||
		!strings.Contains(err.Error(), "在磁盘上已变更") {
		t.Fatalf("带冲突的保存应当失败，实际：%v", err)
	}
}
