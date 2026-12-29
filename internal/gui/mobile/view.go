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

	a.mountToastViewport()
	a.startBootGrace(c)

	showLanding := ui.NewMemo(func() bool {
		a.connRev.Get()
		return !a.booting && a.currentSig.Get() == nil && a.connState != connConnected
	})
	showWorkspace := ui.NewMemo(func() bool {
		a.connRev.Get()
		return !a.booting && (a.currentSig.Get() != nil || a.connState == connConnected)
	})

	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			a.routerView(showLanding, showWorkspace)
			a.drawerOverlay()
			a.inspectorDrawerOverlay()
			a.workspaceSheet()
			a.agentPickerSheet()
			a.modelPickerSheet()
			a.configPickerSheet()
			a.changeScopeSheet()
			a.changeOptionsSheet()
			a.fileActionsSheet()
			a.usageSheet()
			a.sideChatSheet()
			a.subagentPickerSheet()
			a.sidebarSheet()
			a.actionMenuSheet()
			a.groupFormSheet()
			a.renameSheet()
			a.deleteConfirmSheet()
			a.imagePreviewOverlay()
			a.mermaidSheet()
			a.clearPairingConfirmSheet()
			a.scannerOverlay()
		})
}

func (a *App) routerView(showLanding, showWorkspace *ui.Memo[bool]) {
	layerStyle := s.Of(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		mPageCrossfadeAttr,
	)
	a.router.View(func(r *ui.Route) {
		switch {
		case r.Match("/settings"):
			r.Title("设置")
			a.settingsPage()
		case r.Match("/search"):
			r.Title("搜索会话")
			r.KeepAlive(false)
			a.searchPage()
		case r.Match("/subagent"):
			r.Title("子代理")
			r.KeepAlive(false)
			a.subagentPage()
		default:
			r.Title("Atlas")
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Show(showLanding, func() {
					ui.Box().Style(layerStyle).Children(a.disconnectedLanding)
				})
				ui.Show(showWorkspace, func() {
					c := ui.Current()
					ui.Box().Style(layerStyle).
						DragAxis(s.Horizontal).
						OnPointer(a.workspaceSwipeHandler(c)).
						Children(func() {
							ui.DynamicOn(a.currentSig.Get, a.workspaceView)
						})
				})
			})
		}
	}).Style(s.Width(s.Fill), s.Height(s.Fill))
}

// mountToastViewport 使用 MyGo 原生 layerTop 承接 Toast，天然位于抽屉与底部 Sheet 之上并自带淡入淡出与读屏播报。
func (a *App) mountToastViewport() {
	c := ui.Current()
	safe := c.SafeArea()
	ui.ToastViewportBase(func(v ui.Element) {
		v.PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(kit.Space4), s.Right(kit.Space4),
			s.Top(func() float32 { return safe.Get().Top + mTopBarHeight + kit.Space2 }),
			s.Align(s.Center), s.Gap(kit.Space2),
		)
	}, func(t ui.ToastParts) {
		bg, fg := s.Palette.Inverse, s.Palette.InverseText
		if t.Type == "error" {
			bg, fg = s.Palette.Danger, kit.OnMediaOverlayFg()
		}
		t.Root.Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space3),
			s.Padding(kit.Space2, kit.Space4), s.Radius(kit.RadiusLG),
			s.Background(bg), kit.PopoverShadowAttr, mToastAnimAttr,
		)
		ui.Text(t.Title).Style(
			s.FontSize(mCaptionSize), s.TextColor(fg), s.Shrink(1), s.MinWidth(0),
		)
		if t.Action != "" {
			t.ActionButton().Style(
				s.Height(mPillHeight), s.Padding(0, kit.Space3), s.Radius(kit.RadiusSM),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				kit.ToastActionBgStyle(fg),
			).Children(func() {
				ui.Text(t.Action).Style(
					s.FontSize(mCaptionSize), s.FontWeight(s.Medium), s.TextColor(fg),
				)
			})
		}
	})
}
