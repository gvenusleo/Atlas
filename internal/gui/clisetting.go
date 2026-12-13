package gui

type cliInstallState struct {
	loaded    bool
	source    string
	target    string
	installed bool
	inPath    bool
	userPath  bool // Windows 通过用户 PATH 直接使用随包 CLI
	external  bool // 用户自行加入 PATH 的目录不由 Atlas 卸载
	conflict  bool
	busy      bool
	err       string
}

func (a *App) refreshCLIStatus(gen int) {
	win := a.win
	go func() {
		state := detectCLIInstall()
		win.Update(func() { a.finishCLIAction(gen, state) })
	}()
}

func (a *App) toggleCLI() {
	cli, gen, win := a.settings.cli, a.settings.gen, a.win
	if cli.busy || !cli.loaded || cli.conflict || cli.external || cli.target == "" ||
		(!cli.installed && cli.source == "") {
		return
	}
	a.settings.cli.busy, a.settings.cli.err = true, ""
	go func() {
		err := cli.setInstalled(!cli.installed)
		next := detectCLIInstall()
		if err != nil {
			action := "安装"
			if cli.installed {
				action = "卸载"
			}
			next.err = action + "命令行工具失败：" + err.Error()
		}
		win.Update(func() { a.finishCLIAction(gen, next) })
	}()
}

func (a *App) finishCLIAction(gen int, next cliInstallState) {
	if a.settings.gen != gen {
		return
	}
	a.settings.cli = next
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}
