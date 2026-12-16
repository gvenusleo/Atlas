package gui

import (
	"embed"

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

// icon 解析一个嵌入的图标，name 是 icons 下不带 .svg 的路径，如 lucide/plus。
// Lucide 图标是描边的，颜色取自文字色；material 的图标有自己的颜色。
func icon(name string) *ui.SVG {
	data, err := iconFiles.ReadFile("icons/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return ui.MustParseSVG(data)
}

var (
	plusIcon             = icon("lucide/plus")
	minusIcon            = icon("lucide/minus")
	rotateCCWIcon        = icon("lucide/rotate-ccw")
	arrowUpIcon          = icon("lucide/arrow-up")
	sendIcon             = arrowUpIcon
	stopIcon             = icon("lucide/square")
	sidebarIcon          = icon("lucide/panel-left")
	chevronIcon          = icon("lucide/chevron-right")
	chevronLeftIcon      = icon("lucide/chevron-left")
	chevronDownIcon      = icon("lucide/chevron-down")
	closeIcon            = icon("lucide/x")
	folderIcon           = icon("lucide/folder")
	branchIcon           = icon("lucide/git-branch")
	terminalIcon         = icon("lucide/terminal")
	diffIcon             = icon("lucide/file-diff")
	arrowDownIcon        = icon("lucide/arrow-down")
	clockIcon            = icon("lucide/clock")
	moreIcon             = icon("lucide/ellipsis")
	copyIcon             = icon("lucide/copy")
	pencilIcon           = icon("lucide/pencil")
	trashIcon            = icon("lucide/trash-2")
	checkIcon            = icon("lucide/check")
	listIcon             = icon("lucide/list")
	codeIcon             = icon("lucide/code")
	eyeIcon              = icon("lucide/eye")
	eyeOffIcon           = icon("lucide/eye-off")
	expandIcon           = icon("lucide/maximize-2")
	restoreIcon          = icon("lucide/minimize-2")
	searchIcon           = icon("lucide/search")
	settingsIcon         = icon("lucide/settings")
	downloadIcon         = icon("lucide/download")
	paletteIcon          = icon("lucide/palette")
	monitorIcon          = icon("lucide/monitor")
	sunIcon              = icon("lucide/sun")
	moonIcon             = icon("lucide/moon")
	scrollIcon           = icon("lucide/scroll-text")
	packageIcon          = icon("lucide/package")
	plugIcon             = icon("lucide/plug")
	circleIcon           = icon("lucide/circle")
	openFileIcon         = icon("lucide/square-arrow-up-right")
	atlasAgentIcon       = icon("agents/atlas")
	claudeAgentIcon      = icon("agents/claude")
	codexAgentIcon       = icon("agents/codex")
	piAgentIcon          = icon("agents/pi")
	antigravityAgentIcon = icon("agents/antigravity")
	opencodeAgentIcon    = icon("agents/opencode")
	cursorAgentIcon      = icon("agents/cursor")
	copilotAgentIcon     = icon("agents/copilot")
	grokAgentIcon        = icon("agents/grok")
	acpAgentIcon         = icon("agents/acp")
)
