package kit

import (
	"embed"
	"strings"

	"github.com/egoist/mygo/ui"
)

// iconFiles 是取用的图标，一个来源一个目录，各带自己的许可证，随二进制发布：
// lucide 是界面图标（lucide-static，ISC 许可），material 是文件类型图标
// （Material Icon Theme，MIT 许可），agents 是 Agent 品牌与 ACP 协议图标
// （agentclientprotocol/registry 与 ACP 官方品牌资产，Apache-2.0 许可；
// atlas.svg 源自本仓 cmd/icon/tray.go）。
//
//go:embed icons
var iconFiles embed.FS

// Icon 解析一个嵌入的图标，name 是 icons 下不带 .svg 的路径，如 lucide/plus。
// Lucide 图标是描边的，颜色取自文字色；material 的图标有自己的颜色。
func Icon(name string) *ui.SVG {
	data, err := iconFiles.ReadFile("icons/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return ui.MustParseSVG(data)
}

var (
	PlusIcon             = Icon("lucide/plus")
	MinusIcon            = Icon("lucide/minus")
	RotateCCWIcon        = Icon("lucide/rotate-ccw")
	ArrowUpIcon          = Icon("lucide/arrow-up")
	SendIcon             = ArrowUpIcon
	StopIcon             = Icon("lucide/square")
	SidebarIcon          = Icon("lucide/panel-left")
	InspectorIcon        = Icon("lucide/panel-right")
	ChevronIcon          = Icon("lucide/chevron-right")
	ChevronLeftIcon      = Icon("lucide/chevron-left")
	ChevronDownIcon      = Icon("lucide/chevron-down")
	CloseIcon            = Icon("lucide/x")
	FolderIcon           = Icon("lucide/folder")
	FolderOpenIcon       = Icon("lucide/folder-open")
	BranchIcon           = Icon("lucide/git-branch")
	TerminalIcon         = Icon("lucide/terminal")
	DiffIcon             = Icon("lucide/file-diff")
	ArrowDownIcon        = Icon("lucide/arrow-down")
	ClockIcon            = Icon("lucide/clock")
	MoreIcon             = Icon("lucide/ellipsis")
	CopyIcon             = Icon("lucide/copy")
	PencilIcon           = Icon("lucide/pencil")
	TrashIcon            = Icon("lucide/trash-2")
	CheckIcon            = Icon("lucide/check")
	ListIcon             = Icon("lucide/list")
	OutlineIcon          = Icon("lucide/table-of-contents")
	CodeIcon             = Icon("lucide/code")
	EyeIcon              = Icon("lucide/eye")
	EyeOffIcon           = Icon("lucide/eye-off")
	ExpandIcon           = Icon("lucide/maximize-2")
	RestoreIcon          = Icon("lucide/minimize-2")
	SearchIcon           = Icon("lucide/search")
	SettingsIcon         = Icon("lucide/settings")
	DownloadIcon         = Icon("lucide/download")
	PaletteIcon          = Icon("lucide/palette")
	MonitorIcon          = Icon("lucide/monitor")
	SunIcon              = Icon("lucide/sun")
	MoonIcon             = Icon("lucide/moon")
	ScrollIcon           = Icon("lucide/scroll-text")
	PackageIcon          = Icon("lucide/package")
	PlugIcon             = Icon("lucide/plug")
	CircleIcon           = Icon("lucide/circle")
	OpenFileIcon         = Icon("lucide/square-arrow-up-right")
	BotIcon              = Icon("lucide/bot")
	AtlasAgentIcon       = Icon("agents/atlas")
	ClaudeAgentIcon      = Icon("agents/claude")
	CodexAgentIcon       = Icon("agents/codex")
	PiAgentIcon          = Icon("agents/pi")
	AntigravityAgentIcon = Icon("agents/antigravity")
	OpenCodeAgentIcon    = Icon("agents/opencode")
	CursorAgentIcon      = Icon("agents/cursor")
	CopilotAgentIcon     = Icon("agents/copilot")
	GrokAgentIcon        = Icon("agents/grok")
	ACPAgentIcon         = Icon("agents/acp")
)

// AgentIcon 按标识或名称返回单色 Agent 图标，内置会话返回 Atlas，未知外部 Agent 回退 ACP 图标。
func AgentIcon(id, name string) *ui.SVG {
	if id == "" {
		return AtlasAgentIcon
	}
	hay := strings.ToLower(id + " " + name)
	switch {
	case strings.Contains(hay, "claude"):
		return ClaudeAgentIcon
	case strings.Contains(hay, "codex"):
		return CodexAgentIcon
	case strings.Contains(hay, "antigravity"):
		return AntigravityAgentIcon
	case strings.Contains(hay, "opencode"):
		return OpenCodeAgentIcon
	case strings.Contains(hay, "cursor"):
		return CursorAgentIcon
	case strings.Contains(hay, "copilot"):
		return CopilotAgentIcon
	case strings.Contains(hay, "grok"):
		return GrokAgentIcon
	case strings.Contains(hay, "pi"):
		return PiAgentIcon
	default:
		return ACPAgentIcon
	}
}
