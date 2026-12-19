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
			a.routerView(showLanding)
			a.drawerOverlay()
			a.workspaceSheet()
			a.agentPickerSheet()
			a.modelPickerSheet()
			a.configPickerSheet()
			a.usageSheet()
			a.actionMenuSheet()
			a.renameSheet()
			a.deleteConfirmSheet()
			a.imagePreviewOverlay()
			a.mermaidSheet()
			a.clearPairingConfirmSheet()
			a.scannerOverlay()
			a.toastOverlay()
		})
}

func (a *App) routerView(showLanding *ui.Memo[bool]) {
	a.router.View(func(r *ui.Route) {
		switch {
		case r.Match("/settings"):
			r.Title("设置")
			a.settingsPage()
		case r.Match("/search"):
			r.Title("搜索会话")
			r.KeepAlive(false)
			a.searchPage()
		default:
			r.Title("Atlas")
			ui.Show(showLanding, func() {
				ui.Box().Style(
					s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr,
				).Children(a.disconnectedLanding)
			}, func() {
				ui.Box().Style(
					s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr,
				).Children(func() {
					ui.DynamicOn(a.currentSig.Get, a.workspaceView)
				})
			})
		}
	}).Style(s.Width(s.Fill), s.Height(s.Fill))
}

// toastOverlay 放在最末层的 ui.Overlay，避免被抽屉或底部 Sheet 遮挡操作反馈。
func (a *App) toastOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	ui.Show(func() bool { return a.toastSig.Get() != "" }, func() {
		ui.Overlay(func() {
			ui.Box().PassThrough(true).IgnoreInput(true).Style(
				s.Position(s.Absolute), s.Left(kit.Space4), s.Right(kit.Space4),
				s.Top(func() float32 { return safe.Get().Top + mTopBarHeight + kit.Space2 }),
				s.Align(s.Center),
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
	})
}
