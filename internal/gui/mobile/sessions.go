package mobile

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/ws"
)

type workspaceGroup struct {
	cwd      string
	title    string
	sessions []protocol.SessionInfo
}

type menuAction struct {
	icon     *ui.SVG
	label    string
	danger   bool
	disabled func() bool
	onTap    func()
}

// refreshSessions 并行拉取桌面端会话列表与可用 Agent；仅在默认目录未知时请求 ListWorkspaces，
// 其余时刻从会话列表与默认目录本地去重派生工作目录列表，避免重复全量查询 ListSessions。
func (a *App) refreshSessions() {
	cli := a.client
	if cli == nil {
		a.sessionsRefreshing.Set(false)
		return
	}
	a.sessionsReqGen++
	reqGen, cgen := a.sessionsReqGen, a.connGen
	needDefault := a.defaultCwd == ""
	a.sessionsLoading = true
	a.sessionsErr = ""
	bump(a.sessionsRev)

	go func() {
		sessResp, sessErr, agResp, agErr, wsResp, wsErr := fetchSessionsSnapshot(cli, needDefault)
		a.post(func() {
			if a.connGen != cgen || a.sessionsReqGen != reqGen {
				return
			}
			a.sessionsLoading = false
			a.sessionsRefreshing.Set(false)
			if sessErr != nil {
				a.sessionsErr = sessErr.Error()
			} else {
				a.sessions = sessResp.Sessions
				a.sessionsErr = ""
				a.pruneCollapsedGroups()
			}
			if needDefault && wsErr == nil && wsResp.Default != "" {
				a.defaultCwd = wsResp.Default
			}
			a.workspaces = deriveWorkspaces(a.sessions, a.defaultCwd)
			a.fillBlankWorkspace()
			if agErr == nil {
				a.agents = agResp.Agents
			}
			bump(a.sessionsRev)
		})
	}()
}

func fetchSessionsSnapshot(cli *ws.Client, needDefault bool) (
	sessResp protocol.ListSessionsResponse, sessErr error,
	agResp protocol.ListAgentsResponse, agErr error,
	wsResp ws.ListWorkspacesResponse, wsErr error,
) {
	ctx, cancel := withTimeout()
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() {
		sessResp, sessErr = cli.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	})
	wg.Go(func() {
		agResp, agErr = cli.ListAgents(ctx, protocol.ListAgentsRequest{})
	})
	if needDefault {
		wg.Go(func() {
			wsResp, wsErr = cli.ListWorkspaces(ctx)
		})
	}
	wg.Wait()
	return sessResp, sessErr, agResp, agErr, wsResp, wsErr
}

func (a *App) findSessionInfo(id string) (protocol.SessionInfo, bool) {
	for _, info := range a.sessions {
		if info.SessionID == id {
			return info, true
		}
	}
	return protocol.SessionInfo{}, false
}

func deriveWorkspaces(sessions []protocol.SessionInfo, def string) []string {
	seen := make(map[string]bool, len(sessions)+1)
	var out []string
	for _, info := range sessions {
		if info.Cwd != "" && !seen[info.Cwd] {
			seen[info.Cwd] = true
			out = append(out, info.Cwd)
		}
	}
	if def != "" && !seen[def] {
		out = append(out, def)
	}
	return out
}

func (a *App) groupedSessions() []workspaceGroup {
	order := make([]string, 0)
	byCwd := make(map[string][]protocol.SessionInfo)
	for _, info := range a.sessions {
		if _, ok := byCwd[info.Cwd]; !ok {
			order = append(order, info.Cwd)
		}
		byCwd[info.Cwd] = append(byCwd[info.Cwd], info)
	}
	titles := kit.DisambiguateDirTitles(order)
	out := make([]workspaceGroup, 0, len(order))
	for _, cwd := range order {
		out = append(out, workspaceGroup{cwd: cwd, title: titles[cwd], sessions: byCwd[cwd]})
	}
	return out
}

const recentSearchLimit = 8

// searchSessions 返回全屏搜索页的扁平会话列表：空输入展示最近会话，
// 有关键词时按空格分词要求全部命中标题、目录或解析后的 Agent 名称，且标题前缀命中排在前面。
func (a *App) searchSessions(query string) []protocol.SessionInfo {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		n := min(len(a.sessions), recentSearchLimit)
		return slices.Clone(a.sessions[:n])
	}
	var prefix, other []protocol.SessionInfo
	for _, info := range a.sessions {
		if !a.matchesSession(info, q) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(info.Title)), q) {
			prefix = append(prefix, info)
		} else {
			other = append(other, info)
		}
	}
	return append(prefix, other...)
}

func (a *App) matchesSession(info protocol.SessionInfo, q string) bool {
	title := strings.ToLower(info.Title)
	cwd := strings.ToLower(info.Cwd)
	agent := strings.ToLower(a.agentDisplayName(info.AgentID, info.AgentName))
	for term := range strings.FieldsSeq(q) {
		if !strings.Contains(title, term) &&
			!strings.Contains(cwd, term) &&
			!strings.Contains(agent, term) {
			return false
		}
	}
	return true
}

// sessionSubtitle 生成与桌面启动器一致的副文本：外部会话为「Agent · 目录」，内置会话为目录名。
func (a *App) sessionSubtitle(info protocol.SessionInfo) string {
	dir := kit.DirShortName(info.Cwd)
	if info.AgentID == "" {
		return dir
	}
	agName := a.agentDisplayName(info.AgentID, info.AgentName)
	if dir == "" {
		return agName
	}
	return agName + " · " + dir
}

func (a *App) openActionMenu(sessionID, title, subtitle string, actions []menuAction) {
	if len(actions) == 0 {
		return
	}
	a.menuSessionID = sessionID
	a.menuTitle = title
	a.menuSubtitle = subtitle
	a.menuActions = actions
	bump(a.menuRev)
	a.menuOpen.Set(true)
}

func (a *App) openSessionMenu(info protocol.SessionInfo) {
	title := cmp.Or(strings.TrimSpace(info.Title), "新会话")
	subtitle := a.sessionSubtitle(info)
	a.openActionMenu(info.SessionID, title, subtitle, a.sessionMenuActions(info))
}

func (a *App) openCurrentSessionMenu(ch *chatSession) {
	if ch == nil {
		return
	}
	info := protocol.SessionInfo{
		SessionID:    ch.id,
		Title:        ch.title,
		Cwd:          ch.cwd,
		AgentID:      ch.agentID,
		AgentName:    ch.agentName,
		Capabilities: ch.caps,
	}
	title := cmp.Or(strings.TrimSpace(info.Title), "新会话")
	subtitle := a.sessionSubtitle(info)
	actions := make([]menuAction, 0, 4)
	if a.canOpenSideChat(ch) {
		actions = append(actions, menuAction{
			icon:  kit.ScrollIcon,
			label: "旁白",
			onTap: func() { a.openSideChat(ch) },
		})
	}
	if len(ch.subagents.Items) > 0 {
		actions = append(actions, menuAction{
			icon:  kit.BotIcon,
			label: "子代理",
			onTap: func() { a.openSubagentView(ch, "") },
		})
	}
	persisted := ch.id != "" && (ch.saved || len(ch.stream.Items) > 0)
	if persisted {
		actions = append(actions, a.sessionMenuActions(info)...)
	} else if info.Cwd != "" {
		cwd := info.Cwd
		actions = append(actions, menuAction{
			icon:  kit.CopyIcon,
			label: "复制目录路径",
			onTap: func() { a.copyText(cwd) },
		})
	}
	if len(actions) == 0 {
		return
	}
	a.openActionMenu(info.SessionID, title, subtitle, actions)
}

func (a *App) sessionMenuActions(info protocol.SessionInfo) []menuAction {
	actions := make([]menuAction, 0, 3)
	if info.AgentID == "" || info.Capabilities.Rename {
		actions = append(actions, menuAction{
			icon:  kit.PencilIcon,
			label: "重命名…",
			onTap: func() { a.openRenameSheet(info.SessionID, info.Title) },
		})
	}
	if info.Cwd != "" {
		cwd := info.Cwd
		actions = append(actions, menuAction{
			icon:  kit.CopyIcon,
			label: "复制目录路径",
			onTap: func() { a.copyText(cwd) },
		})
	}
	removeOnly := info.AgentID != "" && !info.Capabilities.Delete
	delLabel := "删除此会话…"
	if removeOnly {
		delLabel = "从列表移除…"
	}
	actions = append(actions, menuAction{
		icon:   kit.TrashIcon,
		label:  delLabel,
		danger: true,
		onTap:  func() { a.askDeleteSession(info.SessionID, removeOnly) },
	})
	return actions
}

func newAgentActionLabel(ag protocol.AgentInfo) string {
	if ag.Kind == protocol.AgentBuiltin {
		return "使用 Atlas（内置）新建会话"
	}
	return "使用 " + ag.Name + " 新建会话"
}

func (a *App) openNewSessionAgentMenu() {
	if !a.hasExternalAgents() {
		return
	}
	cwd := a.preferredWorkspace()
	actions := make([]menuAction, 0, len(a.agents))
	for _, ag := range a.agents {
		id := ag.ID
		actions = append(actions, menuAction{
			icon:  kit.AgentIcon(id, ag.Name),
			label: newAgentActionLabel(ag),
			onTap: func() { a.startBlankSession(cwd, id) },
		})
	}
	a.openActionMenu("", "新建会话", kit.DirShortName(cwd), actions)
}

func (a *App) openGroupMenu(g workspaceGroup, collapsed bool) {
	cwd := g.cwd
	title := cmp.Or(g.title, kit.DirShortName(cwd))
	actions := make([]menuAction, 0, len(a.agents)+3)
	if a.hasExternalAgents() {
		for _, ag := range a.agents {
			id := ag.ID
			actions = append(actions, menuAction{
				icon:  kit.AgentIcon(id, ag.Name),
				label: newAgentActionLabel(ag),
				onTap: func() { a.startBlankSession(cwd, id) },
			})
		}
	} else {
		actions = append(actions, menuAction{
			icon:  kit.PlusIcon,
			label: "在此目录新建会话",
			onTap: func() { a.startBlankSession(cwd, "") },
		})
	}
	toggleLabel := "收起分组"
	if collapsed {
		toggleLabel = "展开分组"
	}
	actions = append(actions, menuAction{
		icon:  kit.ChevronIcon,
		label: toggleLabel,
		onTap: func() { a.toggleGroupCollapsed(cwd) },
	})
	if cwd != "" {
		actions = append(actions, menuAction{
			icon:  kit.CopyIcon,
			label: "复制目录路径",
			onTap: func() { a.copyText(cwd) },
		})
	}
	a.openActionMenu("", title, cwd, actions)
}

func (a *App) preferredWorkspace() string {
	if a.defaultCwd != "" {
		return a.defaultCwd
	}
	if len(a.workspaces) > 0 {
		return a.workspaces[0]
	}
	if len(a.sessions) > 0 {
		return a.sessions[0].Cwd
	}
	return ""
}

func (a *App) hasExternalAgents() bool {
	for _, ag := range a.agents {
		if ag.Kind == protocol.AgentACP {
			return true
		}
	}
	return false
}

func (a *App) openWorkspaceSheet() {
	if a.client == nil {
		a.openSettings()
		return
	}
	cwd := a.preferredWorkspace()
	if a.current != nil && a.current.cwd != "" {
		cwd = a.current.cwd
	}
	a.workspaceQuery.Set("")
	a.workspaceInput.Set(cwd)
	a.workspaceCustomOpen.Set(false)
	a.workspaceOpen.Set(true)
}

func (a *App) openAgentPicker() {
	if a.client == nil {
		a.openSettings()
		return
	}
	a.agentPickerOpen.Set(true)
}

func (a *App) openModelPicker() {
	if a.client == nil {
		a.openSettings()
		return
	}
	a.modelQuery.Set("")
	a.modelPickerOpen.Set(true)
}

func (a *App) openConfigPicker(configID string) {
	if a.client == nil {
		a.openSettings()
		return
	}
	a.configPickerID = configID
	bump(a.configPickerRev)
	a.configPickerOpen.Set(true)
}

func (a *App) openRenameSheet(id, currentTitle string) {
	a.renameGen++
	a.renameID = id
	a.renameInput.Set(currentTitle)
	a.renameErr.Set("")
	a.renameBusy.Set(false)
	a.renameOpen.Set(true)
}

func (a *App) submitRename() {
	if a.renameBusy.Peek() {
		return
	}
	cli := a.client
	if cli == nil {
		a.renameErr.Set("尚未连接到桌面端")
		return
	}
	id := a.renameID
	title := strings.TrimSpace(a.renameInput.Peek())
	cgen, rgen := a.connGen, a.renameGen
	a.renameBusy.Set(true)
	a.renameErr.Set("")

	go func() {
		ctx, cancel := withTimeout()
		err := cli.RenameSession(ctx, protocol.RenameSessionRequest{
			SessionID: id,
			Title:     title,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			sameSheet := a.renameGen == rgen && a.renameID == id
			if sameSheet {
				a.renameBusy.Set(false)
			}
			if err != nil {
				if sameSheet {
					a.renameErr.Set("重命名失败：" + err.Error())
				} else {
					a.showToast("重命名失败：" + err.Error())
				}
				return
			}
			if sameSheet {
				a.renameOpen.Set(false)
			}
			if ch := a.chats[id]; ch != nil {
				ch.title = title
				bump(ch.rev)
			}
			a.refreshSessions()
			a.showToast("已更新会话标题")
		})
	}()
}

func (a *App) askDeleteSession(id string, removeOnly bool) {
	a.deleteConfirmID = id
	a.deleteConfirmRemoveOnly = removeOnly
	bump(a.deleteConfirmRev)
	a.deleteConfirmOpen.Set(true)
}

func (a *App) deleteSession(id string, removeOnly bool) {
	cli := a.client
	if cli == nil {
		return
	}
	cgen := a.connGen
	go func() {
		ctx, cancel := withTimeout()
		err := cli.DeleteSession(ctx, protocol.DeleteSessionRequest{
			SessionID: id,
			LocalOnly: removeOnly,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			if err != nil {
				a.showToast("删除失败：" + err.Error())
				return
			}
			if old := a.chats[id]; old != nil && old.inspector != nil {
				old.inspector.cancelInFlight()
			}
			delete(a.chats, id)
			a.sessions = slices.DeleteFunc(a.sessions, func(s protocol.SessionInfo) bool {
				return s.SessionID == id
			})
			a.pruneCollapsedGroups()
			bump(a.sessionsRev)
			if a.subagentView != nil && a.subagentView.parent != nil &&
				a.subagentView.parent.id == id {
				a.leaveSubagentView()
			}
			if a.current != nil && a.current.id == id {
				a.closeAllPickers()
				a.startBlankSession(a.preferredWorkspace(), "")
			}
			mygo.Haptics.Medium()
			if removeOnly {
				a.showToast("已从列表移除")
				return
			}
			a.showToast("已删除会话")
		})
	}()
}

func (a *App) setGroupCollapsed(cwd string, collapsed bool) {
	a.collapsedGroups.Set(cwd, collapsed)
	if cwd == "" {
		return
	}
	cur := a.prefs.CollapsedGroups
	i := slices.Index(cur, cwd)
	if collapsed == (i >= 0) {
		return
	}
	if collapsed {
		a.prefs.CollapsedGroups = append(cur, cwd)
	} else {
		a.prefs.CollapsedGroups = slices.Delete(cur, i, i+1)
	}
	a.savePrefs()
}

func (a *App) toggleGroupCollapsed(cwd string) {
	a.setGroupCollapsed(cwd, !a.collapsedGroups.PeekHas(cwd))
}

// pruneCollapsedGroups 按最新会话列表裁掉已不存在的目录键，避免清空后的目录遗留折叠状态。
func (a *App) pruneCollapsedGroups() {
	if len(a.prefs.CollapsedGroups) == 0 && a.collapsedGroups.PeekLen() == 0 {
		return
	}
	present := make(map[string]bool, len(a.sessions))
	for _, info := range a.sessions {
		present[info.Cwd] = true
	}
	next := slices.DeleteFunc(slices.Clone(a.prefs.CollapsedGroups), func(cwd string) bool {
		return cwd == "" || !present[cwd]
	})
	if len(next) == 0 {
		next = nil
	}
	changed := !slices.Equal(next, a.prefs.CollapsedGroups)
	a.prefs.CollapsedGroups = next
	for _, cwd := range a.collapsedGroups.PeekKeys() {
		if !present[cwd] {
			a.collapsedGroups.Delete(cwd)
		}
	}
	if changed {
		a.savePrefs()
	}
}

func (a *App) clearCollapsedGroups() {
	a.collapsedGroups.Clear()
	if len(a.prefs.CollapsedGroups) == 0 {
		return
	}
	a.prefs.CollapsedGroups = nil
	a.savePrefs()
}

func (a *App) agentDisplayName(id, fallback string) string {
	if fallback != "" {
		return fallback
	}
	if id == "" {
		return "Atlas"
	}
	for _, ag := range a.agents {
		if ag.ID == id && ag.Name != "" {
			return ag.Name
		}
	}
	return id
}
