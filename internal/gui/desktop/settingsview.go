package desktop

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/gui/kit"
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
	categoryRemote
)

var settingsCategories = []settingsCategory{
	{"通用", settingsIcon},
	{"外观", paletteIcon},
	{"Git", branchIcon},
	{"模型服务", packageIcon},
	{"全局指令", scrollIcon},
	{"外部 Agent", plugIcon},
	{"远程连接", monitorIcon},
}

var (
	settingsNavTabStyle = s.Of(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
		s.Padding(space1+2, space2), s.Radius(radiusSM),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(tokenFillHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(tokenFillPressed), s.TextColor(s.Palette.Text)),
	)
	settingsCardStyle = s.Of(
		s.Radius(radiusMD), s.Background(tokenFillSubtle),
		s.BorderWidth(1), s.BorderColor(tokenBorderSubtle), s.Overflow(s.Clip),
	)
	settingsCollapsibleTriggerStyle = s.Of(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
		s.Padding(space3, space4), s.MinHeight(formRowMinHeight),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
)

// settingsView 渲染独立设置窗口及其确认对话框。
func (a *App) settingsView() {
	c := ui.Current()
	a.settingsCtx = c
	a.syncWindowTheme(false)

	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if a.settingsDialogOpen() || a.win == nil {
			return
		}
		a.post(func() {
			a.reveal()
			a.openLauncher()
		})
	})

	ui.Row().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
		s.Background(s.Palette.Background),
	).Children(func() {
		a.settingsNav()
		a.settingsContent()
	})

	a.confirmModelSettingsAction()
	a.confirmAgentSettingsAction()
	a.remoteDeviceDialogs()
	a.settingsCloseDialog()
}

func (a *App) settingsDialogOpen() bool {
	st := &a.settings
	return (st.closeConfirmOpen != nil && st.closeConfirmOpen.Peek()) ||
		(st.models.leaveOpen != nil && st.models.leaveOpen.Peek()) ||
		(st.models.deleteOpen != nil && st.models.deleteOpen.Peek()) ||
		(st.agents.leaveOpen != nil && st.agents.leaveOpen.Peek()) ||
		(st.agents.deleteOpen != nil && st.agents.deleteOpen.Peek()) ||
		(st.remote.addURLOpen != nil && st.remote.addURLOpen.Peek()) ||
		(st.remote.renameOpen != nil && st.remote.renameOpen.Peek()) ||
		(st.remote.revokeOpen != nil && st.remote.revokeOpen.Peek())
}

func (a *App) settingsCloseDialog() {
	st := &a.settings
	confirmed := false
	ui.Watch(st.closeConfirmOpen.Get, func(open, prev bool) {
		if !prev || open {
			return
		}
		quit := st.confirmQuit
		st.confirmQuit = false
		if confirmed {
			confirmed = false
			st.forceClose = true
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
		if st.global.timer == nil {
			a.flushInstructions(false)
		}
	})
	confirmDialog("settings-close-confirm", st.closeConfirmOpen,
		"放弃未保存的更改？",
		func() string {
			_ = a.settingsRev.Get()
			if st.confirmQuit {
				return "退出 Atlas 将放弃设置中尚未保存的修改"
			}
			return "关闭设置窗口将放弃尚未保存的修改"
		},
		func() string {
			_ = a.settingsRev.Get()
			if st.confirmQuit {
				return "放弃设置修改并退出"
			}
			return "放弃并关闭"
		},
		true,
		func() { confirmed = true },
	)
}

func (a *App) settingsNav() {
	c := ui.Current()
	st := &a.settings
	bar := c.TitleBar()
	isCur := ui.NewSelector(st.category)
	ui.Column().Style(
		s.Width(settingsNavW), s.NoShrink(true),
		s.Background(s.Palette.Surface),
		s.BorderColor(tokenBorderSubtle), s.BorderWidth(0, 1, 0, 0),
		s.Padding(0, space2, space3),
	).Children(func() {
		ui.Row().Style(
			titleBarHeightAttr(), s.Align(s.Center), s.Padding(0, space2),
		).DragWindow().Children(func() {
			ui.Show(func() bool { return bar.Get().Left == 0 }, func() {
				ui.Text("设置").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
			})
		})
		tabs := ui.TabsBase(st.navCategory)
		tabs.List.Key("settings-nav").FocusGroup(ui.Vertical).
			Style(s.Direction(s.Vertical), s.Align(s.Stretch), s.Gap(space1/2)).
			Label("设置分类").OnChange(a.chooseSettingsCategory).Children(func() {
			for i, category := range settingsCategories {
				tab := tabs.Tab().
					Style(settingsNavTabStyle, s.When(func() bool { return isCur.Is(i) },
						s.Background(tokenFillSelected), s.TextColor(s.Palette.Text),
						s.Hover(s.Background(tokenFillSelected), s.TextColor(s.Palette.Text)),
						s.Pressed(s.Background(tokenFillSelected), s.TextColor(s.Palette.Text)),
					)).
					Label(category.name)
				tab.Children(func() {
					ui.Icon(category.icon).Style(s.FontSize(iconMD))
					ui.Text(category.name).Style(s.FontSize(uiSize), s.SingleLine(true))
				})
			}
		})
	})
}

func (a *App) settingsContentScrolled() bool {
	_ = a.settingsRev.Get()
	st := &a.settings
	switch st.category.Get() {
	case categoryGeneral:
		return st.generalScroll.Y() > 0
	case categoryAppearance:
		return st.appearanceScroll.Y() > 0
	case categoryGit:
		return st.gitScroll.Y() > 0
	case categoryRemote:
		return st.remoteScroll.Y() > 0
	case categoryModels:
		switch {
		case st.models.cfg == nil:
			return false
		case st.models.providerForm != nil || st.models.modelForm != nil:
			return st.models.formScroll.Y() > 0
		case st.models.provider != "":
			return st.models.modelScroll.Y() > 0
		case len(st.models.cfg.Providers) == 0 && st.models.pickModel == "":
			return false
		default:
			return st.models.serviceScroll.Y() > 0
		}
	case categoryAgents:
		switch {
		case st.agents.cfg == nil:
			return false
		case st.agents.form != nil:
			return st.agents.formScroll.Y() > 0
		case len(st.agents.cfg.Agents) == 0:
			return false
		default:
			return st.agents.scroll.Y() > 0
		}
	default:
		return false
	}
}

func (a *App) settingsContent() {
	st := &a.settings
	ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
		ui.Row().Style(
			titleBarHeightAttr(), s.Justify(s.Center), s.Align(s.Center),
			s.Padding(0, settingsPad), s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Transparent),
			s.When(a.settingsContentScrolled, s.BorderColor(tokenBorderSubtle)),
		).DragWindow().Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.MaxWidth(settingsContentMaxW), s.Align(s.Center),
			).Children(func() {
				ui.DynamicOn(st.category.Get, func(cat int) {
					switch cat {
					case categoryModels:
						a.drawModelSettingsTitle()
					case categoryAgents:
						a.drawAgentSettingsTitle()
					default:
						ui.Text(settingsCategories[cat].name).
							Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
					}
				})
			})
		})
		ui.DynamicOn(st.category.Get, func(cat int) {
			switch cat {
			case categoryModels:
				a.drawModelSettings()
			case categoryAgents:
				a.drawAgentSettings()
			case categoryInstructions:
				ui.Row().Style(
					s.Grow(1), s.MinHeight(0), s.Justify(s.Center), s.Align(s.Stretch),
					s.Padding(space2, settingsPad, settingsPad),
				).Children(func() {
					ui.Column().Style(
						s.Grow(1), s.MinWidth(0), s.MinHeight(0),
						s.MaxWidth(settingsContentMaxW), s.Gap(space3),
					).Children(func() { a.instructions() })
				})
			case categoryGeneral:
				settingsScroll(st.generalScroll, func() { a.generalSettings() })
			case categoryAppearance:
				settingsScroll(st.appearanceScroll, func() { a.appearance() })
			case categoryGit:
				settingsScroll(st.gitScroll, func() { a.gitSettings() })
			case categoryRemote:
				settingsScroll(st.remoteScroll, func() { a.remoteSettings() })
			}
		})
	})
}

func settingsScroll(scroll *ui.ScrollState, draw func()) {
	pane := ui.ScrollView().Style(s.Grow(1), s.MinHeight(0))
	if scroll != nil {
		pane.TrackScroll(scroll)
	}
	pane.Children(func() {
		ui.Row().Style(
			s.Justify(s.Center), s.Padding(space2, settingsPad, settingsPad),
		).Children(func() {
			ui.Column().Style(
				s.Grow(1), s.MinWidth(0), s.MaxWidth(settingsContentMaxW), s.Gap(settingsGap),
			).Children(draw)
		})
	})
}

func settingsBreadcrumbRoom(c *ui.Context) float32 {
	width := c.Size().Get().Width
	return max(min(width-settingsNavW-2*settingsPad, settingsContentMaxW)/2, breadcrumbMinRoom)
}

// fitBreadcrumb 为固定标题留出空间，避免长名称挤掉相邻层级。
func fitBreadcrumb(c *ui.Context, name string, room float32) string {
	attr := s.Of(s.Font(c.Theme().Font), s.FontSize(headingSize), s.FontWeight(s.Bold))
	if ui.ShapeText(name, attr, 0).Width <= room {
		return name
	}
	runes := []rune(name)
	keep := sort.Search(len(runes), func(n int) bool {
		return ui.ShapeText(string(runes[:n+1])+"…", attr, 0).Width > room
	})
	return string(runes[:keep]) + "…"
}

func settingsSubTitle(
	key, label string, path func() []string, tip func() string, onCrumb func(int),
) {
	c := ui.Current()
	ui.Dynamic(func() {
		items := path()
		if len(items) == 1 {
			ui.Text(items[0]).Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
			return
		}
		// 抵消 MyGo 面包屑首项的内边距，让一级文字与总览标题共用左边线。
		el := ui.Breadcrumbs(items, onCrumb).Key(key).Style(
			s.MarginStart(func() float32 { return -c.Theme().Space(1.5) }),
			s.FontSize(headingSize), s.FontWeight(s.Bold),
		).Label(label)
		if tip != nil {
			if t := tip(); t != "" {
				el.Tooltip(t)
			}
		}
	})
}

func settingSection(title string, body func()) {
	settingSectionWith(title, nil, body)
}

func settingSectionWith(title string, trail func(), body func()) {
	ui.Column().Style(s.Gap(space2)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.Padding(0, space1)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.Grow(1), s.MinWidth(0),
			)
			if trail != nil {
				trail()
			}
		})
		body()
	})
}

func settingCard(rows ...func()) {
	settingCardList(len(rows), nil, func(i int) { rows[i]() })
}

func settingCardList(n int, key func(i int) any, row func(i int)) {
	ui.Column().Style(settingsCardStyle).Children(func() {
		for i := range n {
			wrap := ui.Column()
			if key != nil {
				wrap.Key(key(i))
			}
			if i > 0 {
				wrap.Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(tokenBorderSubtle))
			}
			wrap.Children(func() { row(i) })
		}
	})
}

func settingCollapsibleCard[S ui.StringValue](
	key string, open *ui.Signal[bool], title string, summary S, body func(),
) {
	settingCard(func() {
		parts := ui.CollapsibleBase(open)
		parts.Trigger.Key(key).Style(settingsCollapsibleTriggerStyle).Label(title).
			Children(func() {
				ui.Text(title).Style(s.FontSize(uiSize), s.Grow(1), s.MinWidth(0))
				ui.Show(func() bool { return !open.Get() && evalString(summary) != "" }, func() {
					ui.Text(summary).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.MinWidth(0),
					)
				})
				ui.Icon(chevronIcon).Style(
					s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted),
					s.NoShrink(true), chevronAnimAttr,
					s.Rotate(func() float32 {
						if open.Get() {
							return 90
						}
						return 0
					}),
				)
			})
		parts.Panel(func(panel ui.Element) {
			panel.Style(
				s.BorderColor(tokenBorderSubtle), s.BorderWidth(1, 0, 0, 0),
				s.Padding(space3, space4), s.Gap(space3),
				collapsiblePanelAttr,
			)
			body()
		})
	})
}

func settingItemWith(label, control func()) {
	ui.Row().Style(s.Align(s.Center), s.Gap(space4), s.Padding(space3, space4)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space1/2)).Children(label)
		control()
	})
}

func settingItem(title, desc string, control func()) {
	settingItemWith(func() {
		ui.Text(title).Style(s.FontSize(uiSize))
		if desc != "" {
			ui.Text(desc).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
		}
	}, control)
}

func settingBlock(title string, body func()) {
	ui.Column().Style(s.Gap(space2), s.Padding(space3, space4)).Children(func() {
		ui.Text(title).Style(s.FontSize(uiSize))
		body()
	})
}

func settingFormField[E ui.StringValue](label string, errMsg E, control func()) {
	ui.Column().Style(s.Gap(space1 / 2)).Children(func() {
		uiFormRow(label, control)
		settingFormError(errMsg)
	})
}

func settingFormFieldTop[E ui.StringValue](label string, errMsg E, control func()) {
	ui.Column().Style(s.Gap(space1 / 2)).Children(func() {
		uiFormRowTop(label, control)
		settingFormError(errMsg)
	})
}

func settingFormError[E ui.StringValue](errMsg E) {
	ui.Show(func() bool { return evalString(errMsg) != "" }, func() {
		ui.Row().Style(s.Gap(space3)).Children(func() {
			ui.Box().Style(s.Width(formLabelWidth), s.NoShrink(true))
			ui.Text(errMsg).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0),
			)
		})
	})
}

// settingsFormActions 画设置子表单底部的统一操作栏：错误信息独立成行，左侧危险删除，右侧取消与保存。
func settingsFormActions[S, D, E ui.StringValue, B ui.BoolValue](
	saveLabel S, deleteLabel D, errMsg E, saveDisabled B,
	remove, cancel, save func(),
) {
	ui.Row().Key("form-actions").Style(
		s.NoShrink(true), s.Justify(s.Center), s.Padding(space3, settingsPad),
		s.BorderColor(tokenBorderSubtle), s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		ui.Column().Style(
			s.Grow(1), s.MinWidth(0), s.MaxWidth(settingsContentMaxW), s.Gap(space2),
		).Children(func() {
			ui.Show(func() bool { return evalString(errMsg) != "" }, func() {
				ui.Text(errMsg).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger)).
					Selectable()
			})
			ui.Row().Style(s.Gap(space2), s.Align(s.Center)).Children(func() {
				if remove != nil {
					uiButton(btnDangerGhost, trashIcon, deleteLabel, false, remove)
				}
				ui.Spacer()
				uiButton(btnSecondary, nil, "取消", false, cancel)
				uiButton(btnPrimary, nil, saveLabel, saveDisabled, save)
			})
		})
	})
}

func (a *App) generalSettings() {
	st := &a.settings
	settingSection("应用", func() {
		settingCard(
			func() {
				settingItem("登录时打开", "", func() {
					ui.Switch(st.loginOn, "").Key("settings-login").Label("登录时打开").
						OnChange(func() { a.setOpenAtLogin(st.loginOn.Peek()) })
				})
			},
			func() {
				settingItem("在菜单栏显示图标", "", func() {
					ui.Switch(st.menuBar, "").Key("settings-menubar").Label("在菜单栏显示图标").
						OnChange(func() {
							p := a.prefs
							p.HideTray = !st.menuBar.Peek()
							a.setPrefs(p)
						})
				})
			},
		)
		ui.Show(func() bool {
			_ = a.settingsRev.Get()
			return st.loginErr != ""
		}, func() {
			ui.Text(func() string {
				_ = a.settingsRev.Get()
				return st.loginErr
			}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger), s.Padding(0, space1))
		})
	})
	settingSection("命令行工具", func() {
		settingCard(func() { a.cliSetting() })
		ui.Show(func() bool {
			_ = a.settingsRev.Get()
			return st.cli.err != ""
		}, func() {
			ui.Text(func() string {
				_ = a.settingsRev.Get()
				return st.cli.err
			}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger), s.Padding(0, space1))
		})
	})
	settingSection("关于", func() {
		a.aboutSettings()
	})
}

func (a *App) gitSettings() {
	settingSection("工作树", func() {
		settingCard(func() { a.worktreeDirectorySetting() })
	})
	settingSection("更改面板", func() {
		a.diffDefaultSettings()
	})
}

func (a *App) aboutSettings() {
	version := strings.TrimSpace("Atlas " + mygo.App.Version())
	dirLabel := "~/.atlas"
	dirTip := ""
	if dir, err := config.Dir(); err == nil {
		dirLabel, dirTip = shortPath(dir), dir
	}
	settingCard(
		func() {
			settingItem("版本", version, func() {
				uiButton(btnSecondary, nil, "检查更新…", false, updater.CheckForUpdates)
			})
		},
		func() {
			settingItemWith(func() {
				ui.Text("配置目录").Style(s.FontSize(uiSize))
				el := ui.Text(dirLabel).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
				if dirTip != "" {
					el.Tooltip(dirTip)
				}
			}, func() {
				uiButton(btnSecondary, folderIcon, revealLabel(), false, a.revealConfigDir)
			})
		},
	)
}

func (a *App) diffDefaultSettings() {
	st := &a.settings
	apply := func() {
		p := a.prefs
		p.Diff = diffPrefs{
			Split:    st.diffLayout.Peek() == 1,
			AllFiles: st.diffBrowse.Peek() == 1,
			FlatList: st.diffList.Peek() == 1,
			NoWrap:   !st.diffWrap.Peek(),
		}
		a.setPrefs(p)
	}
	layoutLabels := [2]string{"合并", "并排"}
	browseLabels := [2]string{"单文件", "连续滚动"}
	listLabels := [2]string{"目录树", "平铺"}
	textSeg := func(key, label string, selected *ui.Signal[int], labels [2]string) {
		segmented(key, label, selected, len(labels), 0, apply,
			func(i int) {
				ui.Text(labels[i]).Style(s.FontSize(uiSize), s.SingleLine(true))
			},
			func(i int) string { return labels[i] })
	}
	settingCard(
		func() {
			settingItem("对比布局", "", func() {
				textSeg("settings-diff-layout", "对比布局", st.diffLayout, layoutLabels)
			})
		},
		func() {
			settingItem("浏览方式", "", func() {
				textSeg("settings-diff-browse", "浏览方式", st.diffBrowse, browseLabels)
			})
		},
		func() {
			settingItem("文件列表", "", func() {
				textSeg("settings-diff-list", "文件列表", st.diffList, listLabels)
			})
		},
		func() {
			settingItem("自动换行", "", func() {
				ui.Switch(st.diffWrap, "").Key("settings-diff-wrap").Label("自动换行").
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

func (a *App) cliSetting() {
	cliFn := func() cliInstallState {
		_ = a.settingsRev.Get()
		return a.settings.cli
	}
	descFn := func() string {
		cli := cliFn()
		targetDir := "~/.local/bin"
		if cli.target != "" {
			targetDir = shortPath(filepath.Dir(cli.target))
		}
		switch {
		case !cli.loaded:
			return "正在检查命令行工具状态"
		case cli.external:
			return "用户 PATH 已包含 " + targetDir + "，由用户自行管理"
		case cli.userPath && cli.target == "" && cli.source != "":
			return "无法检查用户 PATH"
		case cli.userPath && cli.installed:
			return "已将 " + targetDir + " 加入用户 PATH，重启终端后生效"
		case cli.userPath && cli.source != "":
			return "将 " + targetDir + " 加入用户 PATH，供系统终端使用"
		case cli.installed && !cli.inPath:
			return "已安装到 " + shortPath(cli.target) + "，请将 " + targetDir + " 加入 PATH 后在终端使用"
		case cli.installed:
			return "已安装到 " + shortPath(cli.target)
		case cli.conflict:
			return "目标路径已有其他程序：" + shortPath(cli.target)
		case cli.source == "":
			return "未找到随应用附带的命令行程序"
		default:
			return "安装 " + tools.CLIBinaryName() + " 到 " + targetDir + "，供系统终端使用"
		}
	}
	settingItemWith(func() {
		ui.Text(tools.CLIBinaryName() + " 命令行工具").Style(s.FontSize(uiSize))
		ui.Text(descFn).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted)).
			Tooltip(func() string { return cliFn().target })
	}, func() {
		ui.Show(func() bool { return !cliFn().external }, func() {
			label := func() string {
				if cliFn().installed {
					return "卸载"
				}
				return "安装"
			}
			disabled := func() bool {
				cli := cliFn()
				if cli.installed {
					return cli.busy
				}
				return !cli.loaded || cli.busy || cli.source == "" || cli.conflict || cli.target == ""
			}
			uiButton(btnSecondary, nil, label, disabled, a.toggleCLI)
		})
	})
}

func (a *App) worktreeDirectorySetting() {
	settingItemWith(func() {
		ui.Text("工作树目录").Style(s.FontSize(uiSize))
		ui.Text(func() string {
			_ = a.settingsRev.Get()
			cwd, _ := a.prefs.worktreeDirectory()
			return shortPath(cwd)
		}).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		).Tooltip(func() string {
			_ = a.settingsRev.Get()
			cwd, _ := a.prefs.worktreeDirectory()
			return cwd
		})
	}, func() {
		ui.Row().Style(s.Gap(space2), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool {
				_ = a.settingsRev.Get()
				return a.prefs.WorktreeDir != ""
			}, func() {
				uiButton(btnSecondary, nil, "恢复默认", false, func() {
					a.setWorktreeDirectory("")
				})
			})
			uiButton(btnSecondary, nil, "更改…", false, a.pickWorktreeDirectory)
		})
	})
}

func (a *App) appearance() {
	st := &a.settings
	settingSection("主题", func() {
		settingCard(
			func() {
				settingItem("外观模式", "", func() {
					segmented("settings-theme", "外观模式", st.theme, len(kit.ThemeChoices), 0,
						func() { a.chooseTheme(st.theme.Peek()) },
						func(i int) {
							ui.Icon(kit.ThemeChoices[i].Icon).Style(s.FontSize(iconSM))
							ui.Text(kit.ThemeChoices[i].Label).Style(
								s.FontSize(uiSize), s.SingleLine(true),
							)
						},
						func(i int) string { return kit.ThemeChoices[i].Label })
				})
			},
			func() {
				settingBlock("配色方案", func() {
					a.paletteCards()
				})
			},
		)
	})
	settingSectionWith("字体", func() {
		ui.Show(func() bool {
			return st.uiFont.Get() != defaultFont || st.codeFont.Get() != defaultFont
		}, func() {
			textButton("恢复默认", "将界面与代码字体恢复为跟随系统", a.resetFonts)
		})
	}, func() {
		settingCard(
			func() {
				settingItem("界面字体", "", func() {
					fieldSelect("settings-ui-font", "界面字体", st.uiFont,
						func() []string {
							_ = a.settingsRev.Get()
							return st.uiFonts
						},
						func(v string) string { return v }, false, a.chooseFonts)
				})
			},
			func() {
				settingItem("代码字体", "", func() {
					fieldSelect("settings-code-font", "代码字体", st.codeFont,
						func() []string {
							_ = a.settingsRev.Get()
							return st.codeFonts
						},
						func(v string) string { return v }, false, a.chooseFonts)
				})
			},
		)
	})
	settingSection("效果预览", func() {
		a.appearancePreview()
	})
}

func (a *App) instructions() {
	g := &a.settings.global
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if !g.ready || a.settingsDialogOpen() {
			return
		}
		if g.dirty {
			a.flushInstructions(false)
		} else if !g.saving && !g.conflict {
			g.savedNotice = true
			a.bumpSettings()
		}
	})
	ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
		ui.Text("保存在 ~/.atlas/AGENTS.md，仅对内置 Atlas 会话生效").Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0),
		)
		ui.Dynamic(func() {
			_ = a.settingsRev.Get()
			switch {
			case g.saving:
				ui.Text("保存中…").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			case g.conflict:
				ui.Text("存在外部冲突").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Warning), s.SingleLine(true),
				)
			case g.dirty:
				ui.Text("待保存").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			case g.savedNotice:
				ui.Text("已保存").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Success), s.SingleLine(true),
				)
			}
		})
		iconButton(folderIcon, revealLabel(), barButton, a.revealInstructions)
	})
	ui.Show(func() bool {
		_ = a.settingsRev.Get()
		return g.conflict
	}, func() {
		ui.Row().Style(
			s.Align(s.Center), s.Gap(space2), s.Padding(space2, space3), s.Radius(radiusMD),
			s.Background(bannerBg(s.Palette.Warning)),
			s.BorderWidth(1), s.BorderColor(s.Palette.Warning),
		).Children(func() {
			ui.Text("磁盘上的 ~/.atlas/AGENTS.md 在编辑期间已被修改").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
			)
			uiButton(btnSecondary, nil, "重新载入", false, a.reloadInstructions)
			uiButton(btnPrimary, nil, "覆盖保存", false, a.overwriteInstructions)
		})
	})
	ui.Show(func() bool {
		_ = a.settingsRev.Get()
		return !g.ready
	}, func() {
		panelError("无法读取全局指令", func() string {
			_ = a.settingsRev.Get()
			return g.err
		}, "重新读取", a.loadInstructions)
	}, func() {
		uiTextArea("settings-instructions", g.text, "例如：始终使用中文回复", func() bool {
			_ = a.settingsRev.Get()
			return g.err != "" && !g.conflict
		}).Style(s.Grow(1), s.MinHeight(0)).OnChange(a.scheduleSaveInstructions)
		ui.Show(func() bool {
			_ = a.settingsRev.Get()
			return g.err != "" && !g.conflict
		}, func() {
			ui.Text(func() string {
				_ = a.settingsRev.Get()
				return g.err
			}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
		})
	})
}

func (a *App) appearancePreview() {
	ui.Dynamic(func() {
		cfg := a.themeCfg.Get()
		sc := schemeByID(cfg.Palette)
		tok := func(i int) s.Color { return s.LightDark(sc.LightTokens[i], sc.DarkTokens[i]) }
		ui.Column().Style(
			s.Gap(space2), s.Padding(space3, space4), s.Radius(radiusMD),
			s.Background(tokenSurfaceCode), s.BorderWidth(1), s.BorderColor(tokenBorderSubtle),
		).Children(func() {
			ui.Text("今天想做点什么？ The quick brown fox").Style(s.FontSize(bodySize))
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				codePart := func(text string, color s.Color) {
					ui.Text(text).Style(
						s.Font(cfg.CodeFont), s.FontSize(codeSize),
						s.TextColor(color), s.SingleLine(true),
					)
				}
				codePart("return", tok(0))
				codePart(" fmt.", s.Palette.Text)
				codePart("Sprintf", tok(3))
				codePart("(", s.Palette.Text)
				codePart(`"你好，Atlas %d"`, tok(1))
				codePart(",", s.Palette.Text)
				codePart(" 2026", tok(2))
				codePart(")", s.Palette.Text)
			})
		})
	})
}
