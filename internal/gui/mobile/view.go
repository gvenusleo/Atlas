package mobile

import (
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

	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			a.router.View(func(r *ui.Route) {
				switch {
				case r.Match("/"):
					r.Title("Atlas")
					a.sessionsView()
				case r.Match("/chat/{id}"):
					r.Title("会话")
					a.chatView(r.Param("id"))
				default:
					a.sessionsView()
				}
			}).Style(s.Width(s.Fill), s.Height(s.Fill))

			a.connectSheet()
			a.newSessionSheet()
			a.renameSheet()
			a.chatOptionsSheet()
			a.selectTextSheet()
			a.mermaidSheet()
			a.scannerOverlay()
			a.toastOverlay()
		})
}

func (a *App) toastOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	ui.Show(func() bool { return a.toastSig.Get() != "" }, func() {
		ui.Box().Style(s.Dynamic(func() s.Attr {
			return s.Of(
				s.Position(s.Absolute), s.Left(kit.Space4), s.Right(kit.Space4),
				s.Top(safe.Get().Top+52), s.Align(s.Center),
			)
		})).Children(func() {
			ui.Box().Style(
				s.Padding(kit.Space2, kit.Space4), s.Radius(kit.RadiusLG),
				s.Background(s.Palette.Inverse), kit.PopoverShadowAttr,
			).Children(func() {
				ui.Text(a.toastSig).Style(
					s.FontSize(kit.UISize), s.TextColor(s.Palette.InverseText),
				)
			})
		})
	})
}
