package gui

import (
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/tools"
)

const (
	settingsNavW = 180
	settingsPad  = space5
	settingsGap  = space4
)

type settingsCategory struct {
	name string
	icon *ui.SVG
}

// 设置页左侧各分类的序号，与 settingsCategories 的次序一致。
const (
	categoryGeneral = iota
	categoryAppearance
	categoryModels
	categoryAgents
	categoryInstructions
)

var settingsCategories = []settingsCategory{
	{"通用", computerIcon},
	{"外观", paletteIcon},
	{"模型服务", packageIcon},
	{"外部 Agent", plugIcon},
	{"全局指令", scrollIcon},
}

// settingsView 渲染独立设置窗口及其确认对话框。
func (a *App) settingsView(c *ui.Context) {
	t := a.applyTheme(c)
	if !a.settings.closeConfirmOpen && !a.settings.models.leaveOpen &&
		!a.settings.models.deleteOpen && !a.settings.agents.leaveOpen &&
		!a.settings.agents.deleteOpen {
		c.OnShortcut(ui.Cmd, ui.KeyK, func() {
			if a.win != nil {
				a.win.Update(func() {
					a.reveal()
					a.openLauncher()
				})
			}
		})
	}
	for _, toast := range a.settingsToasts {
		c.AddToast(toast)
	}
	a.settingsToasts = nil

	ui.Row(c).Fill().AlignItems(ui.Stretch).Background(surfaceCanvas(t)).Children(func() {
		a.settingsNav(c, t)
		a.settingsContent(c, t)
	})

	a.confirmModelSettingsAction(c)
	a.confirmAgentSettingsAction(c)

	a.settingsCloseDialog(c)
}

func (a *App) settingsCloseDialog(c *ui.Context) {
	s := &a.settings
	if !s.closeConfirmOpen {
		return
	}
	message, action := "关闭设置窗口将放弃尚未保存的修改", "放弃并关闭"
	if s.confirmQuit {
		message, action = "退出 Atlas 将放弃设置中尚未保存的修改", "放弃设置修改并退出"
	}
	confirmed := confirmDialog(c, "settings-close-confirm", &s.closeConfirmOpen,
		"有未保存的更改", message, action, true)
	if s.closeConfirmOpen {
		return
	}
	quit := s.confirmQuit
	s.confirmQuit = false
	if confirmed {
		s.forceClose = true
		if quit {
			mygo.App.Quit()
		} else if a.settingsWin != nil {
			a.settingsWin.Close()
		}
		return
	}
	if quit {
		a.discardOK = false
	}
	if s.global.timer == nil {
		a.flushInstructions(false)
	}
}

func (a *App) settingsNav(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	ui.Column(c).Width(settingsNavW).Shrink(0).Padding(0, space2, space3).
		Background(surfaceSidebar(t)).BorderWidth(0, 1, 0, 0).BorderColor(borderSubtle(t)).
		Children(func() {
			ui.Row(c).Height(titleBarHeight(c)).DragWindow().AlignItems(ui.Center).
				Padding(0, space2).Children(func() {
				if c.TitleBar().Left == 0 {
					ui.Text(c, "设置").FontSize(headingSize).Bold()
				}
			})
			prev := s.category
			tabs := ui.TabsBase(c.Key("settings-nav"), &s.navCategory, len(settingsCategories))
			tabs.List.Column().FocusGroup(ui.Vertical).AlignItems(ui.Stretch).Gap(space1 / 2).
				Label("设置分类").OnChange(a.chooseSettingsCategory).Children(func() {
				for i, category := range settingsCategories {
					tab := tabs.Tab(i).AlignItems(ui.Center).Gap(space2).
						Padding(space1+2, space2).Radius(radiusSM).Label(category.name)
					color := t.TextMuted
					switch {
					case i == prev:
						tab.Background(fillSelected(t))
						color = t.Text
					case tab.Pressed():
						tab.Background(fillPressed(t))
					case tab.Hovered():
						tab.Background(fillHover(t))
					}
					tab.Children(func() {
						ui.Icon(c, category.icon).FontSize(iconMD).TextColor(color)
						ui.Text(c, category.name).FontSize(uiSize)
					})
				}
			})
		})
}

func (a *App) settingsContent(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.Row(c).Height(titleBarHeight(c)).DragWindow().AlignItems(ui.Center).
			Padding(0, settingsPad).Children(func() {
			if s.category == categoryModels {
				a.drawModelSettingsTitle(c)
				return
			}
			if s.category == categoryAgents {
				a.drawAgentSettingsTitle(c)
				return
			}
			ui.Text(c, settingsCategories[s.category].name).FontSize(headingSize).Bold()
		})
		if s.category == categoryModels {
			a.drawModelSettings(c, t)
			return
		}
		if s.category == categoryAgents {
			a.drawAgentSettings(c, t)
			return
		}
		if s.category == categoryInstructions {
			ui.Column(c).Grow(1).MinHeight(0).Gap(space3).Padding(space2, settingsPad, settingsPad).
				Children(func() { a.instructions(c, t) })
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Gap(settingsGap).Padding(space2, settingsPad, settingsPad).
				Children(func() {
					switch s.category {
					case categoryGeneral:
						a.generalSettings(c, t)
					case categoryAppearance:
						a.appearance(c, t)
					}
				})
		})
	})
}

func settingSection(c *ui.Context, t *ui.Theme, title string, body func()) {
	ui.Column(c).Gap(space2).Children(func() {
		ui.Text(c, title).FontSize(captionSize).TextColor(t.TextMuted).Padding(0, space1)
		body()
	})
}

func settingCard(c *ui.Context, t *ui.Theme, rows ...func()) {
	ui.Column(c).Radius(radiusMD).Background(fillSubtle(t)).Border(1, borderSubtle(t)).
		Children(func() {
			for i, row := range rows {
				wrap := ui.Column(c)
				if i > 0 {
					wrap.BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t))
				}
				wrap.Children(row)
			}
		})
}

func settingItemWith(c *ui.Context, label, control func()) {
	ui.Row(c).AlignItems(ui.Center).Gap(space4).Padding(space3, space4).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(space1 / 2).Children(label)
		control()
	})
}

func settingItem(c *ui.Context, t *ui.Theme, title, desc string, control func()) {
	settingItemWith(c, func() {
		ui.Text(c, title).FontSize(uiSize)
		if desc != "" {
			ui.Text(c, desc).FontSize(captionSize).TextColor(t.TextMuted)
		}
	}, control)
}

func settingBlock(c *ui.Context, title string, body func()) {
	ui.Column(c).Gap(space2).Padding(space3, space4).Children(func() {
		ui.Text(c, title).FontSize(uiSize)
		body()
	})
}

func (a *App) generalSettings(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	settingSection(c, t, "工作区", func() {
		settingCard(c, t, func() { a.worktreeDirectorySetting(c, t) })
	})
	settingSection(c, t, "更改面板", func() {
		a.diffDefaultSettings(c, t)
	})
	settingSection(c, t, "系统", func() {
		settingCard(c, t,
			func() { a.cliSetting(c, t) },
			func() {
				settingItem(c, t, "登录时打开", "", func() {
					ui.Switch(c.Key("settings-login"), &s.loginOn).Label("登录时打开").
						OnChange(func() { a.setOpenAtLogin(s.loginOn) })
				})
			},
			func() {
				settingItem(c, t, "在菜单栏显示图标", "", func() {
					ui.Switch(c.Key("settings-menubar"), &s.menuBar).Label("在菜单栏显示图标").
						OnChange(func() {
							p := a.prefs
							p.HideTray = !s.menuBar
							a.setPrefs(p)
						})
				})
			},
		)
		if s.cli.err != "" {
			ui.Text(c, s.cli.err).FontSize(captionSize).TextColor(t.Danger).Padding(0, space1)
		}
		if s.loginErr != "" {
			ui.Text(c, s.loginErr).FontSize(captionSize).TextColor(t.Danger).Padding(0, space1)
		}
	})
	settingSection(c, t, "关于", func() {
		settingCard(c, t, func() {
			settingItem(c, t, "版本", "Atlas "+mygo.App.Version(), func() {
				uiButton(c, t, btnSecondary, nil, "检查更新…", false, updater.CheckForUpdates)
			})
		})
	})
}

var diffBinaryOptionIndexes = []int{0, 1}

func (a *App) diffDefaultSettings(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	apply := func() {
		p := a.prefs
		p.Diff = diffPrefs{
			Split:    s.diffLayout == 1,
			AllFiles: s.diffBrowse == 1,
			FlatList: s.diffList == 1,
			NoWrap:   !s.diffWrap,
		}
		a.setPrefs(p)
	}
	layoutLabels := [2]string{"合并", "并排"}
	browseLabels := [2]string{"单文件", "全部文件"}
	listLabels := [2]string{"目录树", "平铺"}
	settingCard(c, t,
		func() {
			settingItem(c, t, "对比布局", "", func() {
				fieldSelect(c, t, "settings-diff-layout", "对比布局", &s.diffLayout,
					diffBinaryOptionIndexes, func(i int) string { return layoutLabels[i] },
					false, apply)
			})
		},
		func() {
			settingItem(c, t, "浏览方式", "", func() {
				fieldSelect(c, t, "settings-diff-browse", "浏览方式", &s.diffBrowse,
					diffBinaryOptionIndexes, func(i int) string { return browseLabels[i] },
					false, apply)
			})
		},
		func() {
			settingItem(c, t, "文件列表", "", func() {
				fieldSelect(c, t, "settings-diff-list", "文件列表", &s.diffList,
					diffBinaryOptionIndexes, func(i int) string { return listLabels[i] },
					false, apply)
			})
		},
		func() {
			settingItem(c, t, "自动换行", "", func() {
				ui.Switch(c.Key("settings-diff-wrap"), &s.diffWrap).Label("自动换行").
					OnChange(apply)
			})
		},
	)
}

func boolIndex(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (a *App) cliSetting(c *ui.Context, t *ui.Theme) {
	cli := a.settings.cli
	targetDir := "~/.local/bin"
	if cli.target != "" {
		targetDir = shortPath(filepath.Dir(cli.target))
	}
	desc := "安装 " + tools.CLIBinaryName() + " 到 " + targetDir + "，供系统终端使用"
	switch {
	case !cli.loaded:
		desc = "正在检查命令行工具状态"
	case cli.installed && !cli.inPath:
		desc = "已安装到 " + shortPath(cli.target) + "，请将 " + targetDir + " 加入 PATH 后在终端使用"
	case cli.installed:
		desc = "已安装到 " + shortPath(cli.target)
	case cli.conflict:
		desc = "目标路径已有其他程序：" + shortPath(cli.target)
	case cli.source == "":
		desc = "未找到随应用附带的命令行程序"
	}
	settingItemWith(c.Key("settings-cli"), func() {
		ui.Text(c, "命令行工具").FontSize(uiSize)
		el := ui.Text(c, desc).FontSize(captionSize).TextColor(t.TextMuted)
		if cli.target != "" {
			el.Tooltip(cli.target)
		}
	}, func() {
		if cli.installed {
			uiButton(c, t, btnSecondary, nil, "卸载", cli.busy, a.uninstallCLI)
			return
		}
		disabled := !cli.loaded || cli.busy || cli.source == "" || cli.conflict
		uiButton(c, t, btnSecondary, nil, "安装", disabled, a.installCLI)
	})
}

func (a *App) worktreeDirectorySetting(c *ui.Context, t *ui.Theme) {
	cwd, _ := a.prefs.worktreeDirectory()
	settingItemWith(c.Key("worktree-directory"), func() {
		ui.Text(c, "工作树目录").FontSize(uiSize)
		ui.Text(c, shortPath(cwd)).FontSize(captionSize).TextColor(t.TextMuted).
			SingleLine().Tooltip(cwd)
	}, func() {
		ui.Row(c).Gap(space2).Shrink(0).Children(func() {
			if a.prefs.WorktreeDir != "" {
				uiButton(c, t, btnSecondary, nil, "恢复默认", false, func() {
					a.setWorktreeDirectory("")
				})
			}
			uiButton(c, t, btnSecondary, nil, "更改…", false, a.pickWorktreeDirectory)
		})
	})
}

func (a *App) appearance(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	settingSection(c, t, "主题与配色", func() {
		settingCard(c, t,
			func() {
				settingItem(c, t, "外观模式", "", func() {
					fieldSelect(c, t, "settings-theme", "外观模式", &s.theme, themeOptionIndexes,
						func(i int) string { return themeChoices[i].label },
						false, func() { a.chooseTheme(s.theme) })
				})
			},
			func() {
				settingBlock(c, "配色方案", func() {
					a.paletteCards(c, t)
				})
			},
		)
	})
	settingSection(c, t, "字体", func() {
		settingCard(c, t,
			func() {
				settingItem(c, t, "界面字体", "", func() {
					fieldSelect(c, t, "settings-ui-font", "界面字体", &s.uiFont, s.uiFonts,
						func(v string) string { return v }, false, a.chooseFonts)
				})
			},
			func() {
				settingItem(c, t, "代码字体", "", func() {
					fieldSelect(c, t, "settings-code-font", "代码字体", &s.codeFont,
						s.codeFonts, func(v string) string { return v }, false, a.chooseFonts)
				})
			},
		)
	})
	settingSection(c, t, "效果预览", func() {
		appearancePreview(c, t)
	})
}

func (a *App) instructions(c *ui.Context, t *ui.Theme) {
	g := &a.settings.global
	ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
		ui.Text(c, "保存在 ~/.atlas/AGENTS.md，仅对内置 Atlas 会话生效").
			FontSize(uiSize).TextColor(t.TextMuted).Grow(1).MinWidth(0)
		switch {
		case g.saving:
			ui.Text(c, "保存中…").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		case g.conflict:
			ui.Text(c, "存在外部冲突").FontSize(captionSize).TextColor(t.Warning).SingleLine()
		case g.dirty:
			ui.Text(c, "待保存").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		case g.savedNotice:
			ui.Text(c, "已保存").FontSize(captionSize).TextColor(t.Success).SingleLine()
		}
	})
	if g.conflict {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(space2, space3).Radius(radiusMD).
			Background(bannerBg(t.Warning)).Border(1, t.Warning).Children(func() {
			ui.Text(c, "磁盘上的 ~/.atlas/AGENTS.md 在编辑期间已被修改").FontSize(captionSize).
				TextColor(t.Text).Grow(1).MinWidth(0)
			uiButton(c, t, btnSecondary, nil, "重新载入", false, a.reloadInstructions)
			uiButton(c, t, btnPrimary, nil, "覆盖保存", false, a.overwriteInstructions)
		})
	}
	if !g.ready {
		panelError(c, t, "无法读取全局指令", g.err, "重新读取", a.loadInstructions)
		return
	}
	uiTextArea(c, t, "settings-instructions", &g.text,
		"输入适用于所有会话的指令，例如：始终使用中文回复", g.err != "" && !g.conflict).
		Grow(1).MinHeight(0).OnChange(a.scheduleSaveInstructions)
	if g.err != "" && !g.conflict {
		ui.Text(c, g.err).FontSize(captionSize).TextColor(t.Danger)
	}
}

func appearancePreview(c *ui.Context, t *ui.Theme) {
	tok := schemeTokens(activeScheme, t.Dark)
	ui.Column(c).Gap(space2).Padding(space3, space4).Radius(radiusMD).
		Background(surfaceCode(t)).Border(1, borderSubtle(t)).Children(func() {
		ui.Text(c, "今天想做点什么？ The quick brown fox").FontSize(bodySize)
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			codePart := func(text string, color ui.Color) {
				ui.Text(c, text).Font(codeFont.Family).FontSize(codeSize).
					TextColor(color).SingleLine()
			}
			codePart("return", tok[0])
			codePart(" fmt.", t.Text)
			codePart("Sprintf", tok[3])
			codePart("(", t.Text)
			codePart(`"你好，Atlas %d"`, tok[1])
			codePart(",", t.Text)
			codePart(" 2026", tok[2])
			codePart(")", t.Text)
		})
	})
}
