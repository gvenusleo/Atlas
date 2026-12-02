package gui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
)

// 设置页面板的尺寸与留白。settingsPad 是内容离左右与底部边缘的留白，也是标题到第一项的间距，
// 与下面角落里标题和关闭叉离边缘的 18 一致；settingsGap 是各项之间的间距；comboWidth 是
// 下拉的宽度，放得下最长的字体名。
const (
	settingsWidth  = 720
	settingsHeight = 480
	settingsNavW   = 180
	settingsPad    = 18
	settingsGap    = 14
	comboWidth     = 220
)

// 角落里的“设置”“外观”标题与关闭的叉，看得见的部分离面板边缘都是 18 DIP。文字与图标在各自的
// 盒子里有内边距，所以盒子比 18 更靠近边缘，这几个数是量出来的：标题行（高 barButton）离顶部
// settingsTop，分类栏的左右留白 settingsNavSide 再加行内的 8；关闭按钮（barButton 见方）
// 单独定位，离顶部 settingsCloseTop、离右侧 settingsCloseRight。
const (
	settingsTop        = 11
	settingsNavSide    = 9
	settingsCloseTop   = 9
	settingsCloseRight = 9
)

// settingsCategory 是设置页左侧的一个分类。
type settingsCategory struct {
	name string
	icon *ui.SVG
}

// 设置页左侧各分类的序号，与 settingsCategories 的次序一致。
const (
	categoryAppearance = iota
	categorySystem
	categoryModels
	categoryInstructions
)

// settingsCategories 是设置页左侧的分类。
var settingsCategories = []settingsCategory{
	{"外观", paletteIcon}, {"系统", computerIcon},
	{"模型接入", packageIcon}, {"全局指令", scrollIcon},
}

// settingsDialog 在设置页打开时画它：左侧是分类，右侧是当前分类的各项。
func (a *App) settingsDialog(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	width, height := c.Size()
	showModal(c, "settings-dialog", &s.open, func() {
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.settingsNav(c, t)
			a.settingsContent(c, t)
		})
	}).Width(min(settingsWidth, width-2*gutter)).Height(min(settingsHeight, height-2*gutter)).Clip()
}

// settingsNav 画左侧的分类：一列竖排的标签，点击或上下方向键切换。
func (a *App) settingsNav(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	ui.Column(c).Width(settingsNavW).Shrink(0).Padding(settingsTop, settingsNavSide).
		Background(t.Surface).BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Children(func() {
		ui.Row(c).Height(barButton).AlignItems(ui.Center).Padding(0, 8).Margin(0, 0, 14).
			Children(func() { ui.Text(c, "设置").FontSize(dialogSize).Bold() })
		tabs := ui.TabsBase(c.Key("settings-nav"), &s.category, len(settingsCategories))
		tabs.List.Column().FocusGroup(ui.Vertical).AlignItems(ui.Stretch).Gap(2).Label("设置分类").
			Children(func() {
				for i, category := range settingsCategories {
					tab := tabs.Tab(i).AlignItems(ui.Center).Gap(8).Padding(6, 8).
						Radius(controlRound).Label(category.name)
					color := t.TextMuted
					switch {
					case i == s.category:
						tab.Background(selectedFill(t))
						color = t.Text
					case tab.Pressed():
						tab.Background(pressFill(t))
					case tab.Hovered():
						tab.Background(rowFill(t))
					}
					tab.Children(func() {
						ui.Icon(c, category.icon).FontSize(iconSize).TextColor(color)
						ui.Text(c, category.name)
					})
				}
			})
	})
}

// settingsContent 画右侧：分类的标题固定在顶部，关闭按钮在右上角，其下的各项在放不下时滚动；
// “全局指令”是例外，它的文本框撑满面板，自己滚动。
func (a *App) settingsContent(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	ui.Column(c).Grow(1).MinWidth(0).Padding(settingsTop, 0, 0).Children(func() {
		ui.Row(c).Height(barButton).AlignItems(ui.Center).Padding(0, 0, 0, settingsPad).
			Children(func() {
				ui.Text(c, settingsCategories[s.category].name).FontSize(dialogSize).Bold()
			})
		quietButton(c, t, "关闭设置", func() { s.open = false }).Tooltip("关闭设置").
			Absolute().Top(settingsCloseTop).Right(settingsCloseRight).Size(barButton, barButton).
			Children(func() {
				ui.Icon(c, closeIcon).FontSize(barButton * 0.6).TextColor(t.TextMuted)
			})
		// “全局指令”的文本框自己滚动并撑满面板；其余各项在放不下时整体滚动。
		if s.category == categoryInstructions {
			ui.Column(c).Grow(1).MinHeight(0).Gap(settingsGap).Padding(settingsPad).
				Children(func() { a.instructions(c, t) })
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Gap(settingsGap).Padding(settingsPad).Children(func() {
				switch s.category {
				case categoryAppearance:
					a.appearance(c, t)
				case categorySystem:
					a.system(c, t)
				case categoryModels:
					a.modelSettings(c, t)
				}
			})
		})
	})
}

// appearance 画“外观”的偏好与字体预览。
func (a *App) appearance(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	settingRow(c, "主题", func() { a.themeSwitch(c, t) })
	ui.Column(c).Gap(8).Children(func() {
		ui.Text(c, "配色")
		a.paletteCards(c, t)
	})
	settingRow(c, "界面字体", func() {
		a.comboBox(c, t, "界面字体", &s.uiFont, s.uiFonts, a.chooseFonts)
	})
	settingRow(c, "代码字体", func() {
		a.comboBox(c, t, "代码字体", &s.codeFont, s.codeFonts, a.chooseFonts)
	})
	fontPreview(c, t)
	settingRow(c, "右侧面板布局", func() { a.sidePanelLayoutSwitch(c, t) })
}

// system 画“系统”：开机时启动，在菜单栏显示 Atlas，当前版本与检查更新。
func (a *App) system(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	settingRow(c, "开机时启动", func() {
		ui.Switch(c.Key("settings-login"), &s.loginOn).Label("开机时启动").
			OnChange(func() { a.setOpenAtLogin(s.loginOn) })
	})
	if s.loginErr != "" {
		ui.Text(c, s.loginErr).FontSize(textSize).TextColor(t.Danger)
	}
	settingRow(c, "在菜单栏显示 Atlas", func() {
		ui.Switch(c.Key("settings-menubar"), &s.menuBar).Label("在菜单栏显示 Atlas").OnChange(func() {
			p := a.prefs
			p.HideTray = !s.menuBar
			a.setPrefs(p)
		})
	})
	a.worktreeDirectorySetting(c, t)
	settingRow(c, "Atlas "+mygo.App.Version(), func() {
		fillButton(c, t, nil, "检查更新…", updater.CheckForUpdates)
	})
}

func (a *App) worktreeDirectorySetting(c *ui.Context, t *ui.Theme) {
	cwd, _ := a.prefs.worktreeDirectory()
	settingControls(c.Key("worktree-directory"), func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, "工作树目录")
			ui.Text(c, shortPath(cwd)).FontSize(smallSize).TextColor(t.TextMuted).
				SingleLine().Tooltip(cwd)
		})
	}, func() {
		ui.Row(c).Gap(8).Children(func() {
			if a.prefs.WorktreeDir != "" {
				fillButton(c, t, nil, "恢复默认", func() { a.setWorktreeDirectory("") })
			}
			fillButton(c, t, nil, "选择…", a.pickWorktreeDirectory)
		})
	})
}

// instructions 画“全局指令”：一个文本框，改动即保存到 ~/.atlas/AGENTS.md。
func (a *App) instructions(c *ui.Context, t *ui.Theme) {
	g := &a.settings.global
	ui.Text(c, "对所有会话生效，保存在 ~/.atlas/AGENTS.md").
		FontSize(textSize).TextColor(t.TextMuted)
	if g.ready {
		fieldBox(ui.TextAreaBase(c.Key("settings-instructions"), &g.text).Grow(1).MinHeight(0).
			Padding(8, 10).Placeholder("例如：用中文回复").OnChange(a.saveInstructions), t)
	}
	if g.err != "" {
		ui.Text(c, g.err).FontSize(textSize).TextColor(t.Danger)
	}
}

// comboBox 画一个带搜索的下拉；下拉里的行用本应用安静的样式，与模型、思考深度的下拉一致，
// 不用 MyGo 默认的强调色高亮。选了就交给 onChange。
func (a *App) comboBox(
	c *ui.Context, t *ui.Theme, label string, value *string, options []string, onChange func(),
) {
	local := *t
	local.Radius, local.FontSize = popupRound-2, textSize
	local.Accent, local.AccentText = rowFill(t), t.Text
	local.InactiveAccent, local.SurfaceHover = local.Accent, local.Accent
	// 候选列表是单独的浮层，需要随组合框继承局部主题。
	ui.Themed(c.Key("settings-"+label), &local).Background(ui.Transparent).Children(func() {
		ui.Combobox(c.Key("font"), value, options).Label(label).
			Width(comboWidth).Padding(3, 8).Radius(controlRound).OnChange(onChange)
	})
}

// themeSwitch 画主题的三个图标分段：太阳、月亮、显示器；悬停给出名称。
func (a *App) themeSwitch(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	segmented(c, t, "settings-theme", "主题", &s.theme, len(themeChoices), 32,
		func() { a.chooseTheme(s.theme) },
		func(i int, color ui.Color) {
			ui.Icon(c, themeChoices[i].icon).FontSize(iconSize).TextColor(color)
		},
		func(i int) string { return themeChoices[i].label })
}

func (a *App) sidePanelLayoutSwitch(c *ui.Context, t *ui.Theme) {
	labels := [...]string{"平铺", "切换"}
	selected := &a.settings.layout
	segmented(c, t, "settings-side-panel-layout", "右侧面板布局", selected, len(labels), 0,
		func() {
			p := a.prefs
			p.SidePanelLayout = ""
			if *selected == 1 {
				p.SidePanelLayout = sideLayoutSwitch
			}
			a.setPrefs(p)
		},
		func(i int, color ui.Color) { ui.Text(c, labels[i]).FontSize(textSize).TextColor(color) },
		func(i int) string { return labels[i] })
}

// settingRow 画一项设置：左边是名称，右边是 control 画的控件。
func settingRow(c *ui.Context, name string, control func()) {
	settingControls(c, func() { ui.Text(c, name).Grow(1).MinWidth(0) }, control)
}

func settingControls(c *ui.Context, label, control func()) {
	ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
		label()
		control()
	})
}

// fontPreview 画一段界面文字与一段代码，用的就是当前选的字体。
func fontPreview(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Gap(6).Padding(12, 14).Radius(boxRound).Background(boxColor(t)).Children(func() {
		ui.Text(c, "今天想做点什么？ The quick brown fox")
		ui.Text(c, `fmt.Println("你好，Atlas", 0123456789)`).
			Font(codeFont.Family).FontSize(codeSize)
	})
}
