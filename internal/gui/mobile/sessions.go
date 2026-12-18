package mobile

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

type workspaceGroup struct {
	cwd      string
	title    string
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
				a.fillBlankWorkspace()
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
	titles := kit.DisambiguateDirTitles(order)
	out := make([]workspaceGroup, 0, len(order))
	for _, cwd := range order {
		out = append(out, workspaceGroup{cwd: cwd, title: titles[cwd], sessions: byCwd[cwd]})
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
		a.connectOpen.Set(true)
		return
	}
	cwd := a.preferredWorkspace()
	if a.current != nil && a.current.cwd != "" {
		cwd = a.current.cwd
	}
	a.workspaceInput.Set(cwd)
	a.workspaceOpen.Set(true)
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
			if a.current != nil && a.current.id == id {
				a.optionsOpen.Set(false)
				a.usageOpen.Set(false)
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
