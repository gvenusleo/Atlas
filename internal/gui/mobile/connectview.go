package mobile

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

var themeOptions = []struct {
	label  string
	source mygo.ThemeSource
}{
	{"跟随系统", mygo.ThemeSystem},
	{"浅色", mygo.ThemeLight},
	{"深色", mygo.ThemeDark},
}

func (a *App) connectSheet() {
	uimobile.Sheet(a.connectOpen, uimobile.SheetOptions{
		Detents: []float32{0.68, 0.92},
		Label:   "远程连接与外观",
	}, func() {
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(
				s.Padding(kit.Space3, kit.Space4, kit.Space5, kit.Space4), s.Gap(kit.Space4),
			).Children(func() {
				a.connectSection()
				ui.Divider()
				a.appearanceSection()
			})
		})
	})
}

func (a *App) connectSection() {
	ui.Column().Style(s.Gap(kit.Space3)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("远程连接").Style(s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold))
			a.connStatusPill()
		})
		ui.Text("在桌面端「设置 → 通用 → 远程访问」开启后，填入 WebSocket 地址即可远程控制").Style(
			s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
		)
		ui.TextInput(a.urlInput).
			Placeholder("ws://192.168.1.10:3791/ws").
			OnSubmit(func() { a.connect(a.urlInput.Peek()) }).
			Style(s.Width(s.Fill))

		ui.Dynamic(func() {
			a.connRev.Get()
			if a.connErr != "" {
				ui.Text(a.connErr).Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
				)
			}
			ui.Row().Style(s.Gap(kit.Space2)).Children(func() {
				label := "连接"
				if a.connState == connConnecting {
					label = "连接中…"
				} else if a.connState == connConnected {
					label = "重新连接"
				}
				ui.PrimaryButton(label).
					Disabled(a.connState == connConnecting).
					OnClick(func() { a.connect(a.urlInput.Peek()) }).
					Style(s.Grow(1), s.NoShrink(false), s.Shrink(1))
				if a.connState == connConnected || a.connState == connConnecting {
					ui.Button("断开").
						OnClick(a.disconnect).
						Style(s.NoShrink(true))
				}
			})
		})
	})
}

func (a *App) appearanceSection() {
	ui.Column().Style(s.Gap(kit.Space3)).Children(func() {
		ui.Text("外观").Style(s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold))
		ui.Row().Style(s.Gap(kit.Space2)).Children(func() {
			for _, opt := range themeOptions {
				active := func() bool { return a.themeSrc.Get() == opt.source }
				ui.ButtonBase().OnClick(func() { a.setThemeSource(opt.source) }).
					Label(opt.label).
					Style(s.Dynamic(func() s.Attr {
						st := s.Of(
							s.Grow(1), s.NoShrink(false), s.Shrink(1),
							s.Height(36), s.Radius(kit.RadiusSM),
							s.Align(s.Center), s.Justify(s.Center),
							s.BorderWidth(1), s.BorderColor(s.Palette.Border),
						)
						if active() {
							return s.Of(st, s.Background(kit.TokenFillActive),
								s.BorderColor(s.Palette.Accent))
						}
						return s.Of(st, s.Background(s.Palette.Surface))
					})).Children(func() {
					ui.Text(opt.label).Style(s.FontSize(kit.UISize))
				})
			}
		})
		ui.Text("配色方案").Style(s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(
			s.Background(s.Palette.Surface), s.Radius(kit.RadiusMD), s.Overflow(s.Clip),
		).Children(func() {
			for i, sc := range kit.SchemeChoices {
				if i > 0 {
					ui.Divider()
				}
				uimobile.ListRow(uimobile.RowOptions{
					Title: sc.Name,
					Trailing: func() {
						ui.Show(func() bool {
							return a.themeCfg.Get().Palette == sc.ID
						}, func() {
							ui.Icon(kit.CheckIcon).Style(
								s.FontSize(kit.IconMD), s.TextColor(s.Palette.Accent),
							)
						})
					},
				}).OnClick(func() { a.setPalette(sc.ID) })
			}
		})
	})
}

func (a *App) connStatusPill() {
	ui.Dynamic(func() {
		a.connRev.Get()
		dotColor := s.Palette.TextMuted
		switch a.connState {
		case connConnected:
			dotColor = s.Palette.Success
		case connConnecting:
			dotColor = s.Palette.Warning
		case connError:
			dotColor = s.Palette.Danger
		}
		ui.Row().Style(
			s.Align(s.Center), s.Gap(kit.Space1+2), s.Padding(3, kit.Space2),
			s.Radius(kit.RadiusLG), s.Background(kit.PillBg(dotColor)),
		).Children(func() {
			ui.Box().Style(
				s.Width(kit.StatusDotSize), s.Height(kit.StatusDotSize),
				s.Radius(kit.StatusDotSize/2), s.Background(dotColor),
			)
			ui.Text(a.connStatusText()).Style(
				s.FontSize(kit.CaptionSize), s.TextColor(dotColor), s.NoWrap(true),
			)
		})
	})
}
