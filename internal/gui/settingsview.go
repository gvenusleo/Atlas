package gui

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/tools"
)

const (
	settingsNavW        = 180
	settingsContentMaxW = 640
	breadcrumbMinRoom   = 120
	settingsPad         = space5
	settingsGap         = space5
)

type settingsCategory struct {
	name string
	icon *ui.SVG
}

// 设置页左侧各分类的序号，与 settingsCategories 的次序一致。
const (
	categoryGeneral = iota
	categoryAppearance
	categoryGit
	categoryModels
	categoryInstructions
	categoryAgents
)

var settingsCategories = []settingsCategory{
	{"通用", settingsIcon},
	{"外观", paletteIcon},
	{"Git", branchIcon},
	{"模型服务", packageIcon},
	{"全局指令", scrollIcon},
	{"外部 Agent", plugIcon},
}

// settingsView 渲染独立设置窗口及其确认对话框。
func (a *App) settingsView(c *ui.Context) {
	t := a.applyTheme(c)
	if !a.settingsDialogOpen() {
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

func (a *App) settingsDialogOpen() bool {
	s := &a.settings
	return s.closeConfirmOpen || s.models.leaveOpen || s.models.deleteOpen ||
		s.agents.leaveOpen || s.agents.deleteOpen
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
		"放弃未保存的更改？", message, action, true)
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
						color = t.Text
					case tab.Hovered():
						tab.Background(fillHover(t))
						color = t.Text
					}
					tab.Children(func() {
						ui.Icon(c, category.icon).FontSize(iconMD).TextColor(color)
						ui.Text(c, category.name).FontSize(uiSize).TextColor(color).SingleLine()
					})
				}
			})
		})
}

func (a *App) settingsContentScrolled() bool {
	s := &a.settings
	switch s.category {
	case categoryGeneral:
		return s.generalScroll.Y > 0
	case categoryAppearance:
		return s.appearanceScroll.Y > 0
	case categoryGit:
		return s.gitScroll.Y > 0
	case categoryModels:
		switch {
		case s.models.cfg == nil:
			return false
		case s.models.providerForm != nil || s.models.modelForm != nil:
			return s.models.formScroll.Y > 0
		case s.models.provider != "":
			return s.models.modelScroll.Y > 0
		case len(s.models.cfg.Providers) == 0 && s.models.pickModel == "":
			return false
		default:
			return s.models.serviceScroll.Y > 0
		}
	case categoryAgents:
		switch {
		case s.agents.cfg == nil:
			return false
		case s.agents.form != nil:
			return s.agents.formScroll.Y > 0
		case len(s.agents.cfg.Agents) == 0:
			return false
		default:
			return s.agents.scroll.Y > 0
		}
	default:
		return false
	}
}

func (a *App) settingsContent(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		headerBorder := ui.Transparent
		if a.settingsContentScrolled() {
			headerBorder = borderSubtle(t)
		}
		header := ui.Row(c).Height(titleBarHeight(c)).DragWindow().Justify(ui.Center).
			AlignItems(ui.Center).Padding(0, settingsPad).
			BorderWidth(0, 0, 1, 0).BorderColor(headerBorder)
		header.Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).MaxWidth(settingsContentMaxW).AlignItems(ui.Center).
				Children(func() {
					switch s.category {
					case categoryModels:
						a.drawModelSettingsTitle(c)
					case categoryAgents:
						a.drawAgentSettingsTitle(c)
					default:
						ui.Text(c, settingsCategories[s.category].name).FontSize(headingSize).Bold()
					}
				})
		})
		switch s.category {
		case categoryModels:
			a.drawModelSettings(c, t)
		case categoryAgents:
			a.drawAgentSettings(c, t)
		case categoryInstructions:
			ui.Row(c).Grow(1).MinHeight(0).Justify(ui.Center).AlignItems(ui.Stretch).
				Padding(space2, settingsPad, settingsPad).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).MaxWidth(settingsContentMaxW).
					Gap(space3).Children(func() { a.instructions(c, t) })
			})
		case categoryGeneral:
			settingsScroll(c, &s.generalScroll, func() { a.generalSettings(c, t) })
		case categoryAppearance:
			settingsScroll(c, &s.appearanceScroll, func() { a.appearance(c, t) })
		case categoryGit:
			settingsScroll(c, &s.gitScroll, func() { a.gitSettings(c, t) })
		}
	})
}

func settingsScroll(c *ui.Context, scroll *ui.ScrollState, draw func()) {
	pane := ui.Scroll(c).Grow(1).MinHeight(0)
	if scroll != nil {
		pane.TrackScroll(scroll)
	}
	pane.Children(func() {
		ui.Row(c).Justify(ui.Center).Padding(space2, settingsPad, settingsPad).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).MaxWidth(settingsContentMaxW).Gap(settingsGap).
				Children(draw)
		})
	})
}

func settingsBreadcrumbRoom(c *ui.Context) float32 {
	width, _ := c.Size()
	return max(min(width-settingsNavW-2*settingsPad, settingsContentMaxW)/2, breadcrumbMinRoom)
}

// fitBreadcrumb 为固定标题留出空间，避免长名称挤掉相邻层级。
func fitBreadcrumb(c *ui.Context, name string, room float32) string {
	span := ui.Span{Text: name, Size: headingSize, Weight: 700}
	if width, _ := c.MeasureText(0, span); width <= room {
		return name
	}
	runes := []rune(name)
	keep := sort.Search(len(runes), func(n int) bool {
		span.Text = string(runes[:n+1]) + "…"
		width, _ := c.MeasureText(0, span)
		return width > room
	})
	return string(runes[:keep]) + "…"
}

func settingsSubTitle(
	c *ui.Context, key, label string, path []string, tip string, crumb *int, onCrumb func(),
) {
	if len(path) == 1 {
		ui.Text(c, path[0]).FontSize(headingSize).Bold()
		return
	}
	// 抵消 MyGo 面包屑首项的内边距，让一级文字与总览标题共用左边线。
	el := ui.Breadcrumbs(c.Key(key), path, crumb).MarginStart(-c.Theme().Space(1.5)).
		Label(label).FontSize(headingSize).Bold().OnChange(onCrumb)
	if tip != "" {
		el.Tooltip(tip)
	}
}

func settingSection(c *ui.Context, t *ui.Theme, title string, body func()) {
	settingSectionWith(c, t, title, nil, body)
}

func settingSectionWith(
	c *ui.Context, t *ui.Theme, title string, trail func(), body func(),
) {
	ui.Column(c).Gap(space2).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(0, space1).Children(func() {
			ui.Text(c, title).FontSize(captionSize).TextColor(t.TextMuted).Grow(1).MinWidth(0)
			if trail != nil {
				trail()
			}
		})
		body()
	})
}

func settingCard(c *ui.Context, t *ui.Theme, rows ...func()) {
	settingCardList(c, t, len(rows), nil, func(i int) { rows[i]() })
}

func settingCardList(c *ui.Context, t *ui.Theme, n int, key func(i int) any, row func(i int)) {
	ui.Column(c).Radius(radiusMD).Background(fillSubtle(t)).Border(1, borderSubtle(t)).Clip().
		Children(func() {
			for i := range n {
				ctx := c
				if key != nil {
					ctx = c.Key(key(i))
				}
				wrap := ui.Column(ctx)
				if i > 0 {
					wrap.BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t))
				}
				wrap.Children(func() { row(i) })
			}
		})
}

func settingCollapsibleCard(
	c *ui.Context, t *ui.Theme, key string, open *bool, title, summary string, body func(),
) {
	settingCard(c.Key(key+"-card"), t, func() {
		parts := ui.CollapsibleBase(c.Key(key), open)
		tr := parts.Trigger.AlignItems(ui.Center).Gap(space2).Padding(space3, space4).
			MinHeight(formRowMinHeight).Label(title)
		switch {
		case tr.Pressed():
			tr.Background(fillPressed(t))
		case tr.Hovered():
			tr.Background(fillHover(t))
		}
		tr.Children(func() {
			ui.Text(c, title).FontSize(uiSize).Grow(1).MinWidth(0)
			if !*open && summary != "" {
				ui.Text(c, summary).FontSize(captionSize).TextColor(t.TextMuted).
					SingleLine().MinWidth(0)
			}
			ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).
				Rotate(90 * parts.Progress()).Shrink(0)
		})
		parts.Panel(func() {
			ui.Column(c).BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t)).
				Padding(space3, space4).Gap(space3).Children(body)
		})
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

func settingFormField(c *ui.Context, t *ui.Theme, label, errMsg string, control func()) {
	ui.Column(c).Gap(space1 / 2).Children(func() {
		uiFormRow(c, label, control)
		settingFormError(c, t, errMsg)
	})
}

func settingFormFieldTop(c *ui.Context, t *ui.Theme, label, errMsg string, control func()) {
	ui.Column(c).Gap(space1 / 2).Children(func() {
		uiFormRowTop(c, label, control)
		settingFormError(c, t, errMsg)
	})
}

func settingFormError(c *ui.Context, t *ui.Theme, errMsg string) {
	if errMsg == "" {
		return
	}
	ui.Row(c).Gap(space3).Children(func() {
		ui.Box(c).Width(formLabelWidth).Shrink(0)
		ui.Text(c, errMsg).FontSize(captionSize).TextColor(t.Danger).Grow(1).MinWidth(0)
	})
}

// settingsFormActions 画设置子表单底部的统一操作栏：错误信息独立成行，左侧危险删除，右侧取消与保存。
func settingsFormActions(
	c *ui.Context, t *ui.Theme, saveLabel, deleteLabel, errMsg string, saveDisabled bool,
	remove, cancel, save func(),
) {
	ui.Row(c.Key("form-actions")).Shrink(0).Justify(ui.Center).Padding(space3, settingsPad).
		BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t)).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).MaxWidth(settingsContentMaxW).Gap(space2).Children(func() {
			if errMsg != "" {
				ui.Text(c, errMsg).FontSize(captionSize).TextColor(t.Danger).Selectable()
			}
			ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
				if remove != nil {
					uiButton(c.Key("delete"), t, btnDangerGhost, trashIcon, deleteLabel, false,
						remove)
				}
				ui.Spacer(c)
				uiButton(c.Key("cancel"), t, btnSecondary, nil, "取消", false, cancel)
				uiButton(c.Key("save"), t, btnPrimary, nil, saveLabel, saveDisabled, save)
			})
		})
	})
}

func (a *App) generalSettings(c *ui.Context, t *ui.Theme) {
	s := &a.settings
	settingSection(c, t, "应用", func() {
		settingCard(c, t,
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
		if s.loginErr != "" {
			ui.Text(c, s.loginErr).FontSize(captionSize).TextColor(t.Danger).Padding(0, space1)
		}
	})
	settingSection(c, t, "命令行工具", func() {
		settingCard(c, t, func() { a.cliSetting(c, t) })
		if s.cli.err != "" {
			ui.Text(c, s.cli.err).FontSize(captionSize).TextColor(t.Danger).Padding(0, space1)
		}
	})
	settingSection(c, t, "关于", func() {
		a.aboutSettings(c, t)
	})
}

func (a *App) gitSettings(c *ui.Context, t *ui.Theme) {
	settingSection(c, t, "工作树", func() {
		settingCard(c, t, func() { a.worktreeDirectorySetting(c, t) })
	})
	settingSection(c, t, "更改面板", func() {
		a.diffDefaultSettings(c, t)
	})
}

func (a *App) aboutSettings(c *ui.Context, t *ui.Theme) {
	version := strings.TrimSpace("Atlas " + mygo.App.Version())
	dirLabel := "~/.atlas"
	dirTip := ""
	if dir, err := config.Dir(); err == nil {
		dirLabel, dirTip = shortPath(dir), dir
	}
	settingCard(c, t,
		func() {
			settingItem(c, t, "版本", version, func() {
				uiButton(c, t, btnSecondary, nil, "检查更新…", false, updater.CheckForUpdates)
			})
		},
		func() {
			settingItemWith(c.Key("settings-config-dir"), func() {
				ui.Text(c, "配置目录").FontSize(uiSize)
				el := ui.Text(c, dirLabel).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
				if dirTip != "" {
					el.Tooltip(dirTip)
				}
			}, func() {
				uiButton(c.Key("reveal-config-dir"), t, btnSecondary, folderIcon,
					revealLabel(), false, a.revealConfigDir)
			})
		},
	)
}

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
	browseLabels := [2]string{"单文件", "连续滚动"}
	listLabels := [2]string{"目录树", "平铺"}
	textSeg := func(key, label string, selected *int, labels [2]string) {
		segmented(c, t, key, label, selected, len(labels), 0, apply,
			func(i int, color ui.Color) {
				ui.Text(c, labels[i]).FontSize(uiSize).TextColor(color).SingleLine()
			},
			func(i int) string { return labels[i] })
	}
	settingCard(c, t,
		func() {
			settingItem(c, t, "对比布局", "", func() {
				textSeg("settings-diff-layout", "对比布局", &s.diffLayout, layoutLabels)
			})
		},
		func() {
			settingItem(c, t, "浏览方式", "", func() {
				textSeg("settings-diff-browse", "浏览方式", &s.diffBrowse, browseLabels)
			})
		},
		func() {
			settingItem(c, t, "文件列表", "", func() {
				textSeg("settings-diff-list", "文件列表", &s.diffList, listLabels)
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
	case cli.external:
		desc = "用户 PATH 已包含 " + targetDir + "，由用户自行管理"
	case cli.userPath && cli.target == "" && cli.source != "":
		desc = "无法检查用户 PATH"
	case cli.userPath && cli.installed:
		desc = "已将 " + targetDir + " 加入用户 PATH，重启终端后生效"
	case cli.userPath && cli.source != "":
		desc = "将 " + targetDir + " 加入用户 PATH，供系统终端使用"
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
		ui.Text(c, tools.CLIBinaryName()+" 命令行工具").FontSize(uiSize)
		el := ui.Text(c, desc).FontSize(captionSize).TextColor(t.TextMuted)
		if cli.target != "" {
			el.Tooltip(cli.target)
		}
	}, func() {
		if cli.external {
			return
		}
		if cli.installed {
			uiButton(c, t, btnSecondary, nil, "卸载", cli.busy, a.toggleCLI)
			return
		}
		disabled := !cli.loaded || cli.busy || cli.source == "" || cli.conflict || cli.target == ""
		uiButton(c, t, btnSecondary, nil, "安装", disabled, a.toggleCLI)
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
	settingSection(c, t, "主题", func() {
		settingCard(c, t,
			func() {
				settingItem(c, t, "外观模式", "", func() {
					segmented(c, t, "settings-theme", "外观模式", &s.theme, len(themeChoices), 0,
						func() { a.chooseTheme(s.theme) },
						func(i int, color ui.Color) {
							ui.Icon(c, themeChoices[i].icon).FontSize(iconSM).TextColor(color)
							ui.Text(c, themeChoices[i].label).FontSize(uiSize).TextColor(color).
								SingleLine()
						},
						func(i int) string { return themeChoices[i].label })
				})
			},
			func() {
				settingBlock(c, "配色方案", func() {
					a.paletteCards(c, t)
				})
			},
		)
	})
	var resetFontsTrail func()
	if s.uiFont != defaultFont || s.codeFont != defaultFont {
		resetFontsTrail = func() {
			textButton(c.Key("reset-fonts"), t, "恢复默认", "将界面与代码字体恢复为跟随系统",
				a.resetFonts)
		}
	}
	settingSectionWith(c, t, "字体", resetFontsTrail, func() {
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
	if g.ready && !a.settingsDialogOpen() {
		c.OnWindowShortcut(ui.Cmd, ui.KeyS, func() {
			if g.dirty {
				a.flushInstructions(false)
			} else if !g.saving && !g.conflict {
				g.savedNotice = true
			}
		})
	}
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
		iconButton(c.Key("reveal-instructions"), t, folderIcon, revealLabel(), barButton,
			a.revealInstructions)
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
	uiTextArea(c, t, "settings-instructions", &g.text, "例如：始终使用中文回复",
		g.err != "" && !g.conflict).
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
