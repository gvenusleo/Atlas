package mobile

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

func (a *App) view() {
	c := ui.Current()
	a.mainCtx = c
	a.mermaid.Update = a.post
	ui.Effect(func() {
		cfg := a.themeCfg.Get()
		sc := kit.SchemeByID(cfg.Palette)
		c.SetThemes(kit.BuildTheme(sc, false, cfg.UIFont), kit.BuildTheme(sc, true, cfg.UIFont))
	})

	// 每分钟刷新相对时间（抽屉会话与消息操作栏）。
	var cancelTick func()
	var tick func()
	tick = func() {
		a.clockTick.Set(a.clockTick.Peek() + 1)
		cancelTick = c.After(time.Minute, tick)
	}
	cancelTick = c.After(time.Minute, tick)
	ui.OnCleanup(func() {
		if cancelTick != nil {
			cancelTick()
		}
	})

	showLanding := ui.NewMemo(func() bool {
		a.connRev.Get()
		return a.currentSig.Get() == nil && a.connState != connConnected
	})

	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			ui.Show(showLanding, a.disconnectedLanding, func() {
				ui.DynamicOn(a.currentSig.Get, a.workspaceView)
			})

			a.drawerOverlay()
			a.workspaceSheet()
			a.chatOptionsSheet()
			a.usageSheet()
			a.renameSheet()
			a.deleteConfirmSheet()
			a.selectTextSheet()
			a.imagePreviewOverlay()
			a.mermaidSheet()
			a.settingsPageOverlay()
			a.clearPairingConfirmSheet()
			a.scannerOverlay()
			a.toastOverlay()
		})
}

func (a *App) toastOverlay() {
	ui.Show(func() bool { return a.toastSig.Get() != "" }, func() {
		ui.Box().PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(kit.Space4), s.Right(kit.Space4),
			s.Top(mTopBarHeight+kit.Space2), s.Align(s.Center),
		).Children(func() {
			ui.Box().Style(
				s.Padding(kit.Space2+2, kit.Space4), s.Radius(kit.RadiusLG),
				s.Background(s.Palette.Inverse), kit.PopoverShadowAttr,
			).Children(func() {
				ui.Text(a.toastSig).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.InverseText),
				)
			})
		})
	})
}
