package gui

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

type agentPreset struct {
	id      string
	name    string
	short   string
	command string
	args    []string
}

var agentPresets = []agentPreset{
	{
		id: "claude-code", name: "Claude Code", short: "CC",
		command: "npx", args: []string{"-y", "@agentclientprotocol/claude-agent-acp"},
	},
	{
		id: "codex", name: "Codex", short: "CX",
		command: "npx", args: []string{"-y", "@agentclientprotocol/codex-acp"},
	},
	{
		id: "antigravity", name: "Antigravity CLI", short: "AG",
		command: "agy", args: []string{"acp"},
	},
	{
		id: "opencode", name: "OpenCode", short: "OC",
		command: "opencode", args: []string{"acp"},
	},
	{
		id: "pi", name: "Pi", short: "Pi",
		command: "npx", args: []string{"-y", "pi-acp"},
	},
}

// agentShortCode 返回外部 Agent 用于侧栏紧凑微标的 1–2 字符代号。
func agentShortCode(id, name string) string {
	for _, p := range agentPresets {
		if strings.EqualFold(id, p.id) || strings.EqualFold(name, p.name) {
			return p.short
		}
	}
	src := strings.TrimSpace(cmp.Or(name, id))
	if src == "" {
		return "AC"
	}
	words := strings.FieldsFunc(src, func(r rune) bool {
		return unicode.IsSpace(r) || r == '-' || r == '_' || r == '/'
	})
	if len(words) == 0 {
		return "AC"
	}
	first := []rune(words[0])
	if first[0] > unicode.MaxASCII {
		return string(first[0])
	}
	if len(words) >= 2 {
		second := []rune(words[1])
		return string([]rune{unicode.ToUpper(first[0]), unicode.ToUpper(second[0])})
	}
	for _, r := range first[1:] {
		if unicode.IsUpper(r) {
			return string([]rune{unicode.ToUpper(first[0]), r})
		}
	}
	if len(first) >= 2 {
		return string([]rune{unicode.ToUpper(first[0]), unicode.ToUpper(first[1])})
	}
	return string(unicode.ToUpper(first[0]))
}

type envEntry struct {
	id      int // 稳定 UI Key，防止删行后输入框焦点与选区错位
	key     string
	value   string
	visible bool
}

type agentTestState struct {
	running bool
	gen     int
	ok      bool
	summary string
	errText string
}

type agentSettingsForm struct {
	editing    bool
	originalID string
	id         string
	idEdited   bool
	name       string
	command    string
	argsText   string
	env        []envEntry
	nextEnvID  int
	envOpen    bool
	enabled    bool
	initial    config.AgentConfig
	nameErr    string
	idErr      string
	cmdErr     string
	argsErr    string
	envErr     string
	err        string
	test       agentTestState
}

// agentsPage 是设置窗口「外部 Agent」分类的界面状态。
type agentsPage struct {
	cfg          *config.AgentsConfig
	snapshot     []byte
	pickDefault  string
	loadErr      string
	saveErr      string
	crumb        int
	form         *agentSettingsForm
	leaveOpen    bool
	nextCategory int
	deleteOpen   bool
	deleteID     string
	scroll       ui.ScrollState
	formScroll   ui.ScrollState
}

func (p *agentsPage) hasDraft() bool {
	return p.form != nil && p.form.dirty()
}

func (f *agentSettingsForm) title() string {
	if f.editing {
		return cmp.Or(strings.TrimSpace(f.name), f.originalID)
	}
	return "添加 Agent"
}

func (f *agentSettingsForm) addEnvRow(k, v string) {
	f.nextEnvID++
	f.env = append(f.env, envEntry{id: f.nextEnvID, key: k, value: v})
}

func (f *agentSettingsForm) removeEnvRow(id int) {
	f.env = slices.DeleteFunc(f.env, func(e envEntry) bool { return e.id == id })
}

func (f *agentSettingsForm) toConfig() config.AgentConfig {
	var args []string
	for line := range strings.SplitSeq(f.argsText, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			args = append(args, s)
		}
	}
	var env map[string]string
	for _, row := range f.env {
		k := strings.TrimSpace(row.key)
		if k == "" && row.value == "" {
			continue
		}
		if env == nil {
			env = make(map[string]string)
		}
		env[k] = row.value
	}
	return config.AgentConfig{
		ID:      strings.TrimSpace(f.id),
		Name:    strings.TrimSpace(f.name),
		Command: strings.TrimSpace(f.command),
		Args:    args,
		Env:     env,
		Enabled: f.enabled,
	}
}

func (f *agentSettingsForm) dirty() bool {
	cur := f.toConfig()
	return cur.ID != f.initial.ID ||
		cur.Name != f.initial.Name ||
		cur.Command != f.initial.Command ||
		!slices.Equal(cur.Args, f.initial.Args) ||
		!maps.Equal(cur.Env, f.initial.Env) ||
		cur.Enabled != f.initial.Enabled
}

func (a *App) loadAgentSettings() {
	p := &a.settings.agents
	p.loadErr, p.saveErr = "", ""
	dir, err := config.Dir()
	if err != nil {
		p.loadErr = err.Error()
		return
	}
	cfg, snap, err := config.LoadAgentsSnapshot(dir)
	if err != nil {
		p.loadErr = err.Error()
		return
	}
	p.cfg, p.snapshot = cfg, snap
	p.pickDefault = cfg.EffectiveDefaultAgent()
}

func (p *agentsPage) usedIDs(exclude string) map[string]bool {
	used := make(map[string]bool)
	if p.cfg == nil {
		return used
	}
	for _, ag := range p.cfg.Agents {
		if ag.ID != exclude {
			used[ag.ID] = true
		}
	}
	return used
}

func (a *App) newAgentForm(preset *agentPreset) {
	p := &a.settings.agents
	p.saveErr = ""
	f := &agentSettingsForm{enabled: true}
	if preset != nil {
		used := p.usedIDs("")
		f.name = preset.name
		f.id = config.SlugifyAgentID(preset.id, used)
		f.command = preset.command
		f.argsText = strings.Join(preset.args, "\n")
	}
	f.initial = config.AgentConfig{Enabled: true}
	p.formScroll = ui.ScrollState{}
	p.form = f
}

func (a *App) editAgentForm(id string) {
	p := &a.settings.agents
	p.saveErr = ""
	if p.cfg == nil {
		return
	}
	ag, ok := p.cfg.Find(id)
	if !ok {
		return
	}
	f := &agentSettingsForm{
		editing:    true,
		originalID: ag.ID,
		id:         ag.ID,
		idEdited:   true,
		name:       ag.Name,
		command:    ag.Command,
		argsText:   strings.Join(ag.Args, "\n"),
		envOpen:    len(ag.Env) > 0,
		enabled:    ag.Enabled,
		initial:    ag,
	}
	for _, k := range slices.Sorted(maps.Keys(ag.Env)) {
		f.addEnvRow(k, ag.Env[k])
	}
	p.formScroll = ui.ScrollState{}
	p.form = f
}

func (p *agentsPage) hasEnabledExternal() bool {
	if p.cfg == nil {
		return false
	}
	return slices.ContainsFunc(p.cfg.Agents, func(ag config.AgentConfig) bool {
		return ag.Enabled
	})
}

func (p *agentsPage) hasPreset(preset agentPreset) bool {
	if p.cfg == nil {
		return false
	}
	return slices.ContainsFunc(p.cfg.Agents, func(ag config.AgentConfig) bool {
		return ag.ID == preset.id || strings.EqualFold(ag.Name, preset.name)
	})
}

func (p *agentsPage) agentName(id string) string {
	if p.cfg != nil {
		if ag, ok := p.cfg.Find(id); ok && ag.Name != "" {
			return ag.Name
		}
	}
	return id
}

func (f *agentSettingsForm) envSummary() string {
	count := 0
	for _, row := range f.env {
		if strings.TrimSpace(row.key) != "" || row.value != "" {
			count++
		}
	}
	if count > 0 {
		return fmt.Sprintf("%d 项", count)
	}
	return ""
}

func (a *App) syncAgentFormID() {
	f := a.settings.agents.form
	if f == nil || f.editing || f.idEdited {
		return
	}
	f.id = config.SlugifyAgentID(f.name, a.settings.agents.usedIDs(""))
	f.idErr = ""
}

func (a *App) saveAgentForm() {
	p := &a.settings.agents
	f := p.form
	if p.cfg == nil || f == nil {
		return
	}
	next, ok := f.validate(p.usedIDs(f.originalID))
	if !ok {
		return
	}
	cfg := p.cfg.Clone()
	if f.editing {
		i := slices.IndexFunc(cfg.Agents, func(x config.AgentConfig) bool {
			return x.ID == f.originalID
		})
		if i < 0 {
			f.err = "要编辑的外部 Agent 已不存在"
			return
		}
		cfg.Agents[i] = next
	} else {
		cfg.Agents = append(cfg.Agents, next)
	}
	if err := a.persistAgentsConfig(cfg); err != nil {
		f.err = err.Error()
		return
	}
	p.form = nil
}

func (f *agentSettingsForm) validate(used map[string]bool) (config.AgentConfig, bool) {
	f.nameErr, f.idErr, f.cmdErr, f.argsErr, f.envErr, f.err = "", "", "", "", "", ""
	ag := f.toConfig()
	if ag.Name == "" {
		f.nameErr = "请填写名称"
	}
	if err := config.ValidateAgentID(ag.ID); err != nil {
		f.idErr = "标识无效：" + err.Error()
	} else if used[ag.ID] {
		f.idErr = fmt.Sprintf("标识 %q 已被占用", ag.ID)
	}
	if ag.Command == "" {
		f.cmdErr = "请填写启动命令"
	} else if strings.ContainsRune(ag.Command, 0) {
		f.cmdErr = "启动命令包含非法字符"
	}
	for _, arg := range ag.Args {
		if strings.ContainsRune(arg, 0) {
			f.argsErr = "启动参数包含非法字符"
			break
		}
	}
	for k, v := range ag.Env {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			f.envErr = fmt.Sprintf("环境变量 %q 无效", k)
			f.envOpen = true
			break
		}
	}
	ok := f.nameErr == "" && f.idErr == "" && f.cmdErr == "" && f.argsErr == "" && f.envErr == ""
	return ag, ok
}

func (a *App) toggleAgentEnabled(id string, enabled bool) {
	p := &a.settings.agents
	if p.cfg == nil {
		return
	}
	cfg := p.cfg.Clone()
	i := slices.IndexFunc(cfg.Agents, func(x config.AgentConfig) bool { return x.ID == id })
	if i < 0 {
		return
	}
	cfg.Agents[i].Enabled = enabled
	if err := a.persistAgentsConfig(cfg); err != nil {
		p.saveErr = err.Error()
	}
}

func (a *App) chooseDefaultAgent(id string) {
	p := &a.settings.agents
	if p.cfg == nil {
		return
	}
	cfg := p.cfg.Clone()
	cfg.DefaultAgent = id
	if err := a.persistAgentsConfig(cfg); err != nil {
		p.saveErr = err.Error()
		p.pickDefault = p.cfg.EffectiveDefaultAgent()
	}
}

func (a *App) askDeleteAgent(id string) {
	p := &a.settings.agents
	p.deleteID, p.deleteOpen = id, true
}

func (a *App) deleteAgent(id string) {
	p := &a.settings.agents
	if p.cfg == nil {
		return
	}
	cfg := p.cfg.Clone()
	cfg.Agents = slices.DeleteFunc(cfg.Agents, func(x config.AgentConfig) bool {
		return x.ID == id
	})
	if cfg.DefaultAgent == id {
		cfg.DefaultAgent = ""
	}
	if err := a.persistAgentsConfig(cfg); err != nil {
		p.saveErr = err.Error()
		return
	}
	p.form = nil
}

func (a *App) persistAgentsConfig(cfg *config.AgentsConfig) error {
	p := &a.settings.agents
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	snap, err := config.SaveAgents(dir, cfg, p.snapshot)
	if err != nil {
		return err
	}
	p.cfg, p.snapshot, p.saveErr = cfg, snap, ""
	p.pickDefault = cfg.EffectiveDefaultAgent()
	a.reloadAgentsBackend()
	return nil
}

func (a *App) testAgentForm() {
	f := a.settings.agents.form
	if f == nil || f.test.running {
		return
	}
	draft := f.toConfig()
	if draft.Command == "" {
		f.cmdErr = "请填写启动命令"
		return
	}
	f.cmdErr, f.err = "", ""
	f.test.gen++
	gen := f.test.gen
	f.test = agentTestState{running: true, gen: gen}
	req := protocol.TestAgentRequest{Command: draft.Command, Args: draft.Args, Env: draft.Env}
	svc := a.service
	go func() {
		resp, err := svc.TestAgent(context.Background(), req)
		a.win.Update(func() {
			cur := a.settings.agents.form
			if cur != f || cur.test.gen != gen {
				return
			}
			cur.test.running = false
			if err != nil {
				cur.test.ok = false
				cur.test.errText = err.Error()
			} else {
				cur.test.ok = true
				cur.test.summary = formatTestAgentSummary(resp)
			}
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		})
	}()
}

func formatTestAgentSummary(resp protocol.TestAgentResponse) string {
	parts := []string{"已连接"}
	if name := strings.TrimSpace(resp.Name + " " + resp.Version); name != "" {
		parts = append(parts, name)
	}
	if caps := agentCapabilityLabels(resp.Capabilities); len(caps) > 0 {
		parts = append(parts, "支持"+strings.Join(caps, "、"))
	}
	if resp.Auth != nil {
		parts = append(parts, "需要登录鉴权")
	}
	return strings.Join(parts, " · ")
}

// agentCapabilityLabels 返回外部 Agent 具有区分度的支持能力中文名称。
func agentCapabilityLabels(caps protocol.SessionCapabilities) []string {
	var out []string
	if caps.CanReload {
		out = append(out, "历史恢复")
	}
	if caps.Images {
		out = append(out, "图片输入")
	}
	if caps.Rename {
		out = append(out, "远端重命名")
	}
	if caps.Delete {
		out = append(out, "远端删除")
	}
	if caps.Compact {
		out = append(out, "上下文压缩")
	}
	if caps.Quota {
		out = append(out, "订阅额度")
	}
	return out
}

func (a *App) goBackAgentSettings() {
	a.leaveAgentSettings(categoryAgents)
}

func (a *App) leaveAgentSettings(nextCategory int) {
	p := &a.settings.agents
	if p.hasDraft() {
		p.nextCategory, p.leaveOpen = nextCategory, true
		return
	}
	p.form = nil
	a.settings.category, a.settings.navCategory = nextCategory, nextCategory
}

// openAgentSettings 打开或聚焦设置窗口并切到「外部 Agent」分类，保留已有未保存表单的脏检查。
func (a *App) openAgentSettings() {
	wasOpen := a.settingsWin != nil
	a.openSettings()
	if wasOpen {
		if a.settings.category != categoryAgents {
			a.settings.navCategory = categoryAgents
			a.chooseSettingsCategory()
		}
		if a.settingsWin != nil {
			a.settingsWin.Invalidate()
		}
		return
	}
	a.settings.category, a.settings.navCategory = categoryAgents, categoryAgents
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}

// openAgentConfig 打开「外部 Agent」设置，并在没有未保存表单或确认框时直接定位到指定 Agent 的配置页。
func (a *App) openAgentConfig(id string) {
	a.openAgentSettings()
	p := &a.settings.agents
	if id == "" || a.settings.category != categoryAgents || p.hasDraft() || a.settingsDialogOpen() {
		return
	}
	if p.form != nil && p.form.editing && p.form.originalID == id {
		return
	}
	a.editAgentForm(id)
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}

// ---- 主窗口外部 Agent 状态与操作 ----

func (a *App) reloadAgentsBackend() {
	svc := a.service
	go func() {
		err := svc.ReloadAgents(context.Background(), protocol.ReloadAgentsRequest{})
		a.win.Update(func() {
			if err != nil {
				a.toastSettingsError("重新加载外部 Agent 失败：" + err.Error())
				return
			}
			clear(a.quotas)
			a.refreshAgents()
			a.refresh()
		})
	}()
}

func (a *App) refreshAgents() {
	svc := a.service
	go func() {
		resp, err := svc.ListAgents(context.Background(), protocol.ListAgentsRequest{})
		a.win.Update(func() {
			if err != nil {
				return
			}
			a.agents = resp.Agents
			a.agentsLoaded = true
			maps.DeleteFunc(a.quotas, func(id string, _ *agentQuotaState) bool {
				return !a.agentSupportsQuota(id)
			})
			for _, ag := range a.agents {
				if ag.Status == protocol.AgentReady {
					a.onAgentReadyForQuota(ag.ID)
				}
			}
			if ch := a.current; ch != nil && ch.agentID != "" &&
				a.isQuotaPopoverVisible(ch.agentID) && a.supportsQuota(ch) {
				a.ensureAgentQuota(ch.agentID)
			}
			defID := a.defaultAgentID()
			if !a.newAgentPicked || !a.hasEnabledAgent(a.newAgent) {
				a.newAgent = defID
				if !a.hasEnabledAgent(a.newAgent) {
					a.newAgentPicked = false
				}
			}
			if ch := a.current; ch != nil && ch.fresh() {
				invalidCurrent := ch.agentID != "" && !a.hasEnabledAgent(ch.agentID)
				if invalidCurrent {
					a.newAgentPicked = false
					a.applyAgent(ch, defID, false)
				} else if !a.newAgentPicked && ch.agentID != a.newAgent {
					a.applyAgent(ch, a.newAgent, false)
				}
			}
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		})
	}()
}

func (a *App) defaultAgentID() string {
	for _, ag := range a.agents {
		if ag.Default {
			return ag.ID
		}
	}
	return ""
}

func (a *App) hasEnabledAgent(id string) bool {
	if id == "" {
		return true
	}
	return slices.ContainsFunc(a.agents, func(ag protocol.AgentInfo) bool { return ag.ID == id })
}

func (a *App) hasExternalAgents() bool {
	return slices.ContainsFunc(a.agents, func(ag protocol.AgentInfo) bool {
		return ag.Kind == protocol.AgentACP
	})
}

func (a *App) externalAgents() []protocol.AgentInfo {
	var out []protocol.AgentInfo
	for _, ag := range a.agents {
		if ag.Kind == protocol.AgentACP {
			out = append(out, ag)
		}
	}
	return out
}

func (a *App) agentInfo(id string) (protocol.AgentInfo, bool) {
	i := slices.IndexFunc(a.agents, func(ag protocol.AgentInfo) bool { return ag.ID == id })
	if i < 0 {
		return protocol.AgentInfo{}, false
	}
	return a.agents[i], true
}

func (a *App) agentDisplayName(id string) string {
	if id == "" {
		return "Atlas"
	}
	if ag, ok := a.agentInfo(id); ok && ag.Name != "" {
		return ag.Name
	}
	return id
}

func (a *App) isLiveChat(ch *chat) bool {
	if ch == nil {
		return false
	}
	if ch.id != "" {
		return a.chats[ch.id] == ch
	}
	return a.current == ch
}

func (a *App) newChatWithAgent(cwd, agentID string) bool {
	return a.openNewChat(cwd, agentID, true, false)
}

func (a *App) setAgent(ch *chat, agentID string) {
	a.applyAgent(ch, agentID, true)
}

func (a *App) applyAgent(ch *chat, agentID string, userPicked bool) {
	if !ch.fresh() || ch.agentID == agentID || a.worktreeBlocked(ch.cwd) {
		return
	}
	a.newAgent = agentID
	if userPicked {
		a.newAgentPicked = true
	}
	ch.agentID = agentID
	ch.agentName = a.agentDisplayName(agentID)
	ch.agentStatus, ch.agentError, ch.agentStderr = "", "", ""
	ch.auth, ch.authErr = nil, ""
	ch.caps = protocol.SessionCapabilities{}
	ch.plans = nil
	a.restartWith(ch, !userPicked)
}

func (a *App) reconnectAgent(ch *chat) {
	if ch == nil || ch.agentID == "" || ch.reconnecting {
		return
	}
	agentID, starts := ch.agentID, ch.starts
	ch.reconnecting = true
	ch.agentStatus = protocol.AgentStarting
	ch.agentError, ch.agentStderr, ch.authErr = "", "", ""
	svc := a.service
	go func() {
		err := svc.ReconnectAgent(context.Background(), protocol.ReconnectAgentRequest{
			AgentID: agentID,
		})
		a.win.Update(func() {
			ch.reconnecting = false
			if !a.isLiveChat(ch) || ch.starts != starts {
				return
			}
			if err != nil {
				ch.agentStatus = protocol.AgentDisconnected
				ch.agentError = err.Error()
				a.toast = "重新连接失败：" + err.Error()
				return
			}
			a.markAgentQuotaDirty(agentID)
			a.refreshAgents()
			if ch.saved {
				a.openSaved(ch)
			} else if ch.fresh() {
				a.restartNow(ch)
			}
		})
	}()
}

func (a *App) authenticateAgent(ch *chat, methodID string) {
	if ch == nil || ch.agentID == "" || ch.authenticating {
		return
	}
	agentID, starts := ch.agentID, ch.starts
	ch.authenticating = true
	ch.authErr = ""
	svc := a.service
	go func() {
		err := svc.AuthenticateAgent(context.Background(), protocol.AuthenticateAgentRequest{
			AgentID: agentID, MethodID: methodID,
		})
		a.win.Update(func() {
			ch.authenticating = false
			if !a.isLiveChat(ch) || ch.starts != starts {
				return
			}
			if err != nil {
				ch.authErr = err.Error()
				return
			}
			ch.auth, ch.authErr, ch.err = nil, "", ""
			a.markAgentQuotaDirty(agentID)
			a.refreshAgents()
			if ch.id == "" && ch.fresh() {
				a.restartNow(ch)
			} else if ch.saved && !ch.ready {
				a.openSaved(ch)
			}
		})
	}()
}

func (a *App) openAuthTerminal(ch *chat, m protocol.AuthMethod) {
	if ch == nil {
		return
	}
	ch.inspectorOpen, ch.inspectorTab = true, termPanel
	a.syncWatch(ch)
	if m.Command != "" {
		cmd := append([]string{m.Command}, m.Args...)
		a.newTerminalWith(ch, cmd, m.Env)
		if ch.termErr != "" {
			ch.authErr = ch.termErr
			return
		}
		a.toast = "已在右侧终端启动登录命令，完成后点击重试"
		return
	}
	if len(ch.terms) == 0 {
		a.newTerminal(ch)
	}
	ch.focusTerm()
	a.toast = "请在右侧终端中完成登录后点击重试"
}
