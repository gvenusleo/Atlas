package desktop

import (
	"cmp"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// 启动器列出的条数：输入为空时列出最近的 launcherRecent 个会话，有输入时每组最多列
// launcherGroup 项。
const (
	launcherRecent = 5
	launcherGroup  = 5
)

// launcher 是启动器的状态：⌘K 打开的搜索面板，同时搜索会话、操作与当前工作目录下的文件。
type launcher struct {
	open       *ui.Signal[bool]
	query      *ui.Signal[string]
	selIdx     *ui.Signal[int]
	rev        *ui.Signal[int]
	moved      bool // 键盘移动高亮时置位，供 Effect 将高亮行滚入视口
	gen        int  // 打开的次数，先前请求的会话列表据此作废
	infos      []protocol.SessionInfo
	sessionErr string
	fileRanks  memo[rankKey, []string]
}

// result 是启动器里的一项结果。
type result struct {
	// 用目标的标识保持结果身份，排序或标题变化时不会把输入投给同一位置的新行。
	group, id  string
	name, hint string
	trail      string  // 行尾：会话的相对时间，或操作的快捷键
	icon       *ui.SVG // 名称前的图标
	fileIcon   bool    // 文件结果保留 Material 自身配色
	agentIcon  bool    // Agent 单色图标在等宽槽内按较小字号居中，匹配同列 Lucide 图标体量
	run        func()
}

func newLauncher() launcher {
	return launcher{
		open:   ui.NewSignal(false),
		query:  ui.NewSignal(""),
		selIdx: ui.NewSignal(0),
		rev:    ui.NewSignal(0),
	}
}

func (l *launcher) isOpen() bool {
	return peekSig(l.open)
}

func (l *launcher) bump() {
	bump(l.rev)
}

// openLauncher 打开启动器：输入清空，并在后台取全会话。
func (a *App) openLauncher() {
	l := &a.launch
	l.gen++
	l.infos = nil
	l.sessionErr = ""
	l.fileRanks = memo[rankKey, []string]{}
	l.moved = false
	l.query.Set("")
	l.selIdx.Set(0)
	l.open.Set(true)
	l.bump()
	a.loadAllSessions(l.gen)
	if ch := a.current; ch != nil && ch.cwd != "" && ch.index.stale(ch.cwd) {
		a.loadPaths(ch)
	}
}

// chooseResult 关掉启动器，执行选中的一项。
func (a *App) chooseResult(r result) {
	if a.launch.open != nil {
		a.launch.open.Set(false)
	}
	r.run()
}

// launcherResults 列出当前输入的结果：会话、操作、文件，各为一组。
func (a *App) launcherResults(query string) []result {
	terms := strings.Fields(strings.ToLower(query))
	results := a.sessionResults(terms)
	results = append(results, a.actionResults(terms)...)
	return append(results, a.fileResults(query)...)
}

// matchAll 报告 s（已转小写）是否包含每一个词。
func matchAll(s string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(s, term) {
			return false
		}
	}
	return true
}

// sessionResults 同时匹配会话标题、项目、分支、自定义组、Agent 与目录名：标题前缀匹配的在前，
// 其余保持更新时间的倒序。
func (a *App) sessionResults(terms []string) []result {
	infos := a.launch.infos
	var navByID map[string]protocol.SessionInfo
	if infos == nil {
		infos = a.nav.infos
	} else if len(a.nav.infos) > 0 {
		navByID = make(map[string]protocol.SessionInfo, len(a.nav.infos))
		for _, n := range a.nav.infos {
			navByID[n.SessionID] = n
		}
	}
	limit := launcherGroup
	if len(terms) == 0 {
		limit = launcherRecent
	}
	useAgentIcons := a.hasExternalAgents() || kit.HasExternalSession(infos)
	var first, rest, archived []result
	for _, info := range infos {
		if info.Archived && len(terms) == 0 {
			continue
		}
		if n, ok := navByID[info.SessionID]; ok {
			info.ProjectName = cmp.Or(info.ProjectName, n.ProjectName)
			info.Branch = cmp.Or(info.Branch, n.Branch)
			info.Group = cmp.Or(info.Group, n.Group)
		}
		title := cmp.Or(info.Title, "新会话")
		dir := filepath.Base(info.Cwd)
		agentName := ""
		hint := dir
		if info.AgentID != "" {
			agentName = a.sessionAgentName(info)
			hint = agentName + " · " + dir
		}
		haystack := strings.ToLower(
			title + " " + agentName + " " + dir + " " +
				info.ProjectName + " " + info.Branch + " " + info.Group,
		)
		if !matchAll(haystack, terms) {
			continue
		}
		rowIcon := scrollIcon
		if useAgentIcons {
			rowIcon = a.sessionAgentIcon(info)
		}
		r := result{
			group: "会话", id: info.SessionID, name: title, hint: hint, trail: ago(info.UpdatedAt),
			icon: rowIcon, agentIcon: useAgentIcons, run: func() { a.openSession(info) },
		}
		if info.Archived {
			r.group = "已归档"
			archived = append(archived, r)
		} else if len(terms) > 0 && strings.HasPrefix(strings.ToLower(title), terms[0]) {
			first = append(first, r)
		} else {
			rest = append(rest, r)
		}
	}
	results := slices.Concat(first, rest)
	return slices.Concat(results[:min(len(results), limit)], archived[:min(len(archived), limit)])
}

// actionResults 列出名称包含全部词的操作；没有输入时是全部。
func (a *App) actionResults(terms []string) []result {
	actions := []result{
		{name: "新建会话", icon: plusIcon, trail: "⌘N", run: a.newChat},
		{name: "定时任务", icon: clockIcon, run: a.openTasks},
		{name: "切换侧栏", icon: sidebarIcon, trail: "⌘B", run: a.toggleSidebar},
		{name: "切换更改", icon: diffIcon, trail: "⌘⇧G", run: a.toggleChanges},
		{name: "切换文件", icon: folderIcon, trail: "⌘⇧E", run: a.toggleFiles},
		{name: "切换终端", icon: terminalIcon, trail: "⌃`", run: a.toggleTerminal},
		{name: "切换外观主题", icon: paletteIcon, run: a.cycleTheme},
		{name: "检查更新…", icon: downloadIcon, run: updater.CheckForUpdates},
		{name: "打开设置…", icon: settingsIcon, trail: "⌘,", run: a.openSettings},
	}
	if a.hasExternalAgents() && a.defaultAgentID() != "" {
		actions = append(actions, result{
			name: "用 Atlas（内置）新建会话", icon: atlasAgentIcon, agentIcon: true,
			run: func() { a.newChatWithAgent(a.newCwd, "") },
		})
	}
	for _, ag := range a.externalAgents() {
		id := ag.ID
		actions = append(actions, result{
			name: "用 " + ag.Name + " 新建会话", icon: a.agentIconByID(id, ag.Name), agentIcon: true,
			run: func() { a.newChatWithAgent(a.newCwd, id) },
		})
	}
	if !a.showTasks && a.current != nil && a.canSideChat(a.current) {
		actions = slices.Insert(actions, 6, result{
			name: "旁白", icon: scrollIcon, trail: "⌘;",
			run: a.toggleSideChat,
		})
	}
	if !a.showTasks && a.current != nil && a.current.hasSubagents() {
		actions = slices.Insert(actions, 6, result{
			name: "切换子代理", icon: kit.BotIcon,
			run: a.toggleSubagents,
		})
	}
	if !a.showTasks && a.current != nil && a.current.hasOutline() {
		actions = slices.Insert(actions, 6, result{
			name: "会话大纲", icon: listIcon, trail: "⌘⇧O",
			run: func() { a.current.toggleOutline() },
		})
	}
	if !a.showTasks && a.current != nil && a.current.run.Running {
		actions = slices.Insert(actions, 1, result{
			name: "停止当前轮", icon: stopIcon, trail: "⌘.",
			run: func() { a.cancelTurn(a.current) },
		})
	} else if !a.showTasks && a.current != nil && a.current.hasRunningSubagent() {
		actions = slices.Insert(actions, 1, result{
			name: "停止子代理", icon: stopIcon, trail: "⌘.",
			run: func() { a.stopPrimaryOrSubagents(a.current) },
		})
	}
	var results []result
	for _, r := range actions {
		if matchAll(strings.ToLower(r.name), terms) {
			r.group, r.id = "操作", r.name
			results = append(results, r)
		}
	}
	if len(terms) > 0 {
		results = results[:min(len(results), launcherGroup)]
	}
	return results
}

// fileResults 列出当前会话的工作目录下路径包含输入的文件。
func (a *App) fileResults(rawQuery string) []result {
	ch, query := a.current, strings.TrimSpace(rawQuery)
	if ch == nil || query == "" || ch.cwd == "" {
		return nil
	}
	files := a.launch.fileRanks.get(rankKey{query, ch.index.version}, func() []string {
		return rankPathEntries(ch.index.entries, query, launcherGroup, true)
	})
	var results []result
	for _, p := range files {
		dir, name := path.Split(p)
		results = append(results, result{
			group: "文件", id: p, name: name, hint: strings.TrimSuffix(dir, "/"),
			icon: fileIcon(p), fileIcon: true, run: func() { a.showFile(ch, p) },
		})
	}
	return results
}
