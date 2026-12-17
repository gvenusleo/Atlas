package mobile

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

const (
	pairCodePlaceholder  = "粘贴桌面端配对码 atlas-pair://v1?…"
	manualURLPlaceholder = "wss://192.168.1.10:9527/ws"
	manualFPPlaceholder  = "可选：64 位 TLS 证书 SHA-256 指纹"
	manualTokPlaceholder = "可选：设备 Bearer 令牌"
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
		Detents: []float32{0.75, 0.92},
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
		a.pairingControls()
		a.connectionStatusActions()
		a.manualConnectCollapsible()
	})
}

func (a *App) pairingControls() {
	ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
		ui.Text("在桌面端「设置 → 通用 → 远程访问」点击「配对新设备」，扫码或粘贴配对码即可加密接入").Style(
			s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
		)
		ui.TextInput(a.pairInput).
			Placeholder(pairCodePlaceholder).
			OnSubmit(func() { a.pairWithURI(a.pairInput.Peek()) }).
			Style(s.Width(s.Fill))
		ui.Dynamic(func() {
			a.connRev.Get()
			if a.pairErr != "" {
				ui.Text(a.pairErr).Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
				)
			}
			busy := a.pairing || a.connState == connConnecting
			ui.Row().Style(s.Gap(kit.Space2)).Children(func() {
				label := "配对并连接"
				if a.pairing {
					label = "配对中…"
				}
				ui.PrimaryButton(label).
					Disabled(busy).
					OnClick(func() { a.pairWithURI(a.pairInput.Peek()) }).
					Style(s.Grow(1), s.NoShrink(false), s.Shrink(1))
				ui.Button("扫码配对").
					Disabled(busy).
					OnClick(a.openScanner).
					Style(s.NoShrink(true))
			})
		})
	})
}

func (a *App) connectionStatusActions() {
	ui.Dynamic(func() {
		a.connRev.Get()
		if a.connErr != "" {
			ui.Text(a.connErr).Style(
				s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
			)
		}
		if a.serverURL == "" {
			return
		}
		ui.Column().Style(
			s.Padding(kit.Space3), s.Radius(kit.RadiusMD), s.Background(s.Palette.Surface),
			s.Gap(kit.Space2),
		).Children(func() {
			ui.Text(a.serverURL).Style(
				s.Font(kit.MonoFamily), s.FontSize(kit.CodeSize), s.MaxLines(2),
			)
			if a.fingerprint != "" || a.token != "" {
				ui.Text("已启用 TLS 证书指纹钉扎与设备令牌认证").Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Success),
				)
			}
			ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true)).Children(func() {
				if a.connState == connConnected || a.connState == connConnecting {
					ui.Button("断开").OnClick(a.disconnect)
				} else if !a.authRevoked {
					ui.Button("重新连接").OnClick(a.connectCurrent)
				}
				ui.Button("清除配对").OnClick(a.clearPairing).
					Style(s.TextColor(s.Palette.Danger))
			})
		})
	})
}

func (a *App) manualConnectCollapsible() {
	ui.Column().Style(
		s.Width(s.Fill), s.Radius(kit.RadiusMD),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	).Children(func() {
		p := ui.CollapsibleBase(a.manualOpen)
		p.Trigger.Label("手动连接").Style(
			s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Text("手动填写连接参数").Style(
				s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted),
			)
			ui.Icon(kit.ChevronDownIcon).Style(
				s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
			)
		})
		p.Panel(func(panel ui.Element) {
			panel.Style(kit.CollapsiblePanelAttr, s.Padding(0, kit.Space3, kit.Space3, kit.Space3))
			ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
				ui.TextInput(a.urlInput).
					Placeholder(manualURLPlaceholder).
					OnSubmit(a.connectManual).
					Style(s.Width(s.Fill))
				ui.TextInput(a.fpInput).
					Placeholder(manualFPPlaceholder).
					Style(s.Width(s.Fill))
				ui.TextInput(a.tokenInput).
					Password(true).
					Placeholder(manualTokPlaceholder).
					OnSubmit(a.connectManual).
					Style(s.Width(s.Fill))
				ui.Dynamic(func() {
					a.connRev.Get()
					label := "手动连接"
					if a.connState == connConnecting && !a.pairing {
						label = "连接中…"
					}
					ui.Button(label).
						Disabled(a.connState == connConnecting).
						OnClick(a.connectManual).
						Style(s.Width(s.Fill))
				})
			})
		})
	})
}

func (a *App) scannerOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	ui.Show(a.scannerOpen, func() {
		ui.Overlay(func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Background(kit.MaskOpaqueColor()),
			).Children(func() {
				ui.Dynamic(func() {
					if cam := a.scannerCam.Get(); cam != nil {
						ui.WebView(cam).Style(s.Width(s.Fill), s.Height(s.Fill))
					}
				})
				ui.Row().Style(s.Dynamic(func() s.Attr {
					return s.Of(
						s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0),
						s.Padding(safe.Get().Top+kit.Space3, kit.Space4, kit.Space3, kit.Space4),
						s.Align(s.Center), s.Justify(s.SpaceBetween),
						s.Background(kit.OnMediaOverlayBg()),
					)
				})).Children(func() {
					ui.Text("扫描桌面端配对二维码").Style(
						s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold),
						s.TextColor(kit.OnMediaOverlayFg()),
					)
					ui.Button("取消").OnClick(a.closeScanner)
				})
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
