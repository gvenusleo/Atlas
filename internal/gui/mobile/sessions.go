package mobile

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/protocol"
)

type workspaceGroup struct {
	cwd      string
	sessions []protocol.SessionInfo
}

// refreshSessions 拉取桌面端会话列表、已知工作目录与可用 Agent。
func (a *App) refreshSessions() {
	cli := a.client
	if cli == nil {
		a.sessionsRefreshing.Set(false)
		return
	}
	a.sessionsReqGen++
	reqGen, cgen := a.sessionsReqGen, a.connGen
	a.sessionsLoading = true
	a.sessionsErr = ""
	bump(a.sessionsRev)

	go func() {
		ctx, cancel := withTimeout()
		defer cancel()
		sessResp, sessErr := cli.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
		wsResp, wsErr := cli.ListWorkspaces(ctx)
		agResp, agErr := cli.ListAgents(ctx, protocol.ListAgentsRequest{})

		a.post(func() {
			if a.connGen != cgen || a.sessionsReqGen != reqGen {
				return
			}
			a.sessionsLoading = false
			a.sessionsRefreshing.Set(false)
			if sessErr != nil {
				a.sessionsErr = "读取会话列表失败：" + sessErr.Error()
			} else {
				a.sessions = sessResp.Sessions
				a.sessionsErr = ""
			}
			if wsErr == nil {
				a.workspaces = wsResp.Workspaces
				a.defaultCwd = wsResp.Default
				if a.newSheetOpen.Peek() && strings.TrimSpace(a.newCwdInput.Peek()) == "" {
					if def := a.preferredWorkspace(); def != "" {
						a.newCwdInput.Set(def)
					}
				}
			}
			if agErr == nil {
				a.agents = agResp.Agents
			}
			bump(a.sessionsRev)
		})
	}()
}

func (a *App) filteredGroups(query string) []workspaceGroup {
	q := strings.ToLower(strings.TrimSpace(query))
	order := make([]string, 0)
	byCwd := make(map[string][]protocol.SessionInfo)
	for _, info := range a.sessions {
		if q != "" && !matchesSession(info, q) {
			continue
		}
		if _, ok := byCwd[info.Cwd]; !ok {
			order = append(order, info.Cwd)
		}
		byCwd[info.Cwd] = append(byCwd[info.Cwd], info)
	}
	out := make([]workspaceGroup, 0, len(order))
	for _, cwd := range order {
		out = append(out, workspaceGroup{cwd: cwd, sessions: byCwd[cwd]})
	}
	return out
}

func matchesSession(info protocol.SessionInfo, q string) bool {
	return strings.Contains(strings.ToLower(info.Title), q) ||
		strings.Contains(strings.ToLower(info.Cwd), q) ||
		strings.Contains(strings.ToLower(info.AgentName), q)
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

func (a *App) openNewSessionSheet() {
	if a.client == nil {
		a.connectOpen.Set(true)
		return
	}
	a.newCwdInput.Set(a.preferredWorkspace())
	a.newAgentID.Set("")
	a.newErr.Set("")
	a.newCreating.Set(false)
	a.newSheetOpen.Set(true)
}

func (a *App) createSession() {
	if a.newCreating.Peek() {
		return
	}
	cli := a.client
	if cli == nil {
		a.newErr.Set("尚未连接到桌面端")
		return
	}
	cwd := strings.TrimSpace(a.newCwdInput.Peek())
	if cwd == "" {
		a.newErr.Set("请填写或选择工作目录")
		return
	}
	agentID := a.newAgentID.Peek()
	cgen := a.connGen
	a.newCreating.Set(true)
	a.newErr.Set("")

	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.NewSession(ctx, protocol.NewSessionRequest{
			Cwd:     cwd,
			AgentID: agentID,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			a.newCreating.Set(false)
			if err != nil {
				a.newErr.Set("创建会话失败：" + err.Error())
				return
			}
			a.newSheetOpen.Set(false)
			ch := a.ensureChat(resp.SessionID, protocol.SessionInfo{
				SessionID:    resp.SessionID,
				AgentID:      resp.State.AgentID,
				AgentName:    resp.State.AgentName,
				Capabilities: resp.State.Capabilities,
				Cwd:          cmp.Or(resp.State.Cwd, cwd),
				Title:        resp.State.Title,
			})
			ch.attach(resp.ConfigOptions, resp.State)
			ch.loading = false
			ch.ready = true
			bump(ch.rev)
			a.enterChat(ch)
			mygo.Haptics.Light()
		})
	}()
}

func (a *App) openRenameSheet(id, currentTitle string) {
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
	cgen := a.connGen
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
			a.renameBusy.Set(false)
			if err != nil {
				a.renameErr.Set("重命名失败：" + err.Error())
				return
			}
			a.renameOpen.Set(false)
			if ch := a.chats[id]; ch != nil {
				ch.title = title
				bump(ch.rev)
			}
			a.refreshSessions()
			a.showToast("已更新会话标题")
		})
	}()
}

func (a *App) deleteSession(id string) {
	cli := a.client
	if cli == nil {
		return
	}
	cgen := a.connGen
	go func() {
		ctx, cancel := withTimeout()
		err := cli.DeleteSession(ctx, protocol.DeleteSessionRequest{SessionID: id})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			if err != nil {
				a.showToast("删除失败：" + err.Error())
				return
			}
			delete(a.chats, id)
			a.sessions = slices.DeleteFunc(a.sessions, func(s protocol.SessionInfo) bool {
				return s.SessionID == id
			})
			bump(a.sessionsRev)
			if a.activeChatID == id {
				a.leaveChat()
			}
			mygo.Haptics.Medium()
			a.showToast("已删除会话")
		})
	}()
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
