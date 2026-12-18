package mobile

import (
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

const pairCodePlaceholder = "粘贴配对码"

var themeOptions = []struct {
	label  string
	source mygo.ThemeSource
}{
	{"跟随系统", mygo.ThemeSystem},
	{"浅色", mygo.ThemeLight},
	{"深色", mygo.ThemeDark},
}

// settingsPageOverlay 渲染移动端独立全屏设置页，包含「远程连接」与「外观」两大分组。
func (a *App) settingsPageOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	ui.Show(a.connectOpen, func() {
		ui.Overlay(func() {
			ui.Column().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Background(s.Palette.Background),
			).Children(func() {
				ui.Box().Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Height(safe.Get().Top), s.NoShrink(true))
				}))
				a.settingsTopBar()
				ui.Divider()
				ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
					ui.Column().Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Width(s.Fill), s.Gap(kit.Space5),
							s.Padding(kit.Space4, kit.Space4, max(kit.Space6, safe.Get().Bottom+kit.Space4), kit.Space4),
						)
					})).Children(func() {
						a.settingsRemoteGroup()
						a.settingsAppearanceGroup()
					})
				})
			})
		})
	})
}

func (a *App) settingsTopBar() {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true),
		s.Background(s.Palette.Background),
	).Children(func() {
		ui.ButtonBase().Label("返回").OnClick(func() { a.connectOpen.Set(false) }).
			Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.ChevronLeftIcon).Style(
				s.FontSize(mIconLG), s.TextColor(s.Palette.Text),
			)
		})
		ui.Text("设置").Style(
			s.Grow(1), s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
		)
	})
}

func (a *App) settingsRemoteGroup() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Padding(0, kit.Space1),
			s.Align(s.Center), s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Text("远程连接").Style(
				s.FontSize(mCaptionSize), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
			)
			a.connStatusPill()
		})
		ui.Column().Style(
			s.Width(s.Fill), s.Radius(kit.RadiusLG), s.Background(s.Palette.Surface),
			s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
			s.Padding(kit.Space4), s.Gap(kit.Space3),
		).Children(func() {
			a.connectionStatusActions()
			a.pairingControls()
		})
	})
}

func (a *App) pairingControls() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		ui.Dynamic(func() {
			a.connRev.Get()
			busy := a.pairing || a.connState == connConnecting
			ui.PrimaryButton("扫码配对").
				Disabled(busy).
				OnClick(a.openScanner).
				Style(s.Width(s.Fill), s.Height(mButtonHeight), s.FontSize(mUISize))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			ui.TextInput(a.pairInput).
				Placeholder(pairCodePlaceholder).
				OnSubmit(func() { a.pairWithURI(a.pairInput.Peek()) }).
				Style(s.Grow(1), s.MinWidth(0), s.Height(mButtonHeight), s.FontSize(mUISize))
			ui.Dynamic(func() {
				a.connRev.Get()
				busy := a.pairing || a.connState == connConnecting
				label := "配对"
				if a.pairing {
					label = "配对中…"
				}
				ui.Button(label).
					Disabled(busy).
					OnClick(func() { a.pairWithURI(a.pairInput.Peek()) }).
					Style(s.Height(mButtonHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize), s.NoShrink(true))
			})
		})
		ui.Dynamic(func() {
			a.connRev.Get()
			if a.pairErr != "" {
				ui.Text(a.pairErr).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
				)
			}
		})
	})
}

func (a *App) connectionStatusActions() {
	ui.Dynamic(func() {
		a.connRev.Get()
		if a.connErr != "" {
			ui.Text(a.connErr).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
			)
		}
		if a.serverURL == "" {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
			ui.Text(a.serverURL).Style(
				s.Font(kit.MonoFamily), s.FontSize(mCodeSize),
				s.TextColor(s.Palette.TextMuted), s.MaxLines(2),
			)
			ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true)).Children(func() {
				if a.connState == connConnected || a.connState == connConnecting {
					ui.Button("断开").OnClick(a.disconnect).
						Style(s.Height(mSegmentHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize))
				} else if !a.authRevoked {
					ui.Button("重新连接").OnClick(a.connectCurrent).
						Style(s.Height(mSegmentHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize))
				}
				ui.Button("清除配对").OnClick(a.clearPairing).Style(
					s.Height(mSegmentHeight), s.Padding(0, kit.Space4),
					s.FontSize(mUISize), s.TextColor(s.Palette.Danger),
				)
			})
			ui.Divider()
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
					ui.Text("扫描配对二维码").Style(
						s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
						s.TextColor(kit.OnMediaOverlayFg()),
					)
					ui.Button("取消").OnClick(a.closeScanner).
						Style(s.Height(38), s.FontSize(mUISize))
				})
			})
		})
	})
}

func themeOptionIndex(src mygo.ThemeSource) int {
	for i, opt := range themeOptions {
		if opt.source == src {
			return i
		}
	}
	return 0
}

var mPaletteCardBaseStyle = s.Of(
	s.Grow(1), s.MinWidth(0), s.Height(mButtonHeight),
	s.Padding(0, kit.Space3), s.Radius(kit.RadiusMD),
	s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
	s.Background(s.Palette.Surface), s.TextColor(s.Palette.TextMuted),
	s.Hover(s.Background(kit.TokenFillHover), s.TextColor(s.Palette.Text)),
	s.Pressed(s.Background(kit.TokenFillPressed), s.TextColor(s.Palette.Text)),
	s.Checked(
		s.Background(kit.TokenSurfaceElevated),
		s.BorderColor(s.Palette.Focus), s.TextColor(s.Palette.Text),
	),
)

func (a *App) settingsAppearanceGroup() {
	themeIdx := ui.NewSignal(themeOptionIndex(a.themeSrc.Peek()))
	ui.Watch(a.themeSrc.Get, func(src, _ mygo.ThemeSource) {
		idx := themeOptionIndex(src)
		if themeIdx.Peek() != idx {
			themeIdx.Set(idx)
		}
	})
	paletteSig := ui.NewSignal(a.themeCfg.Peek().Palette)
	ui.Watch(func() string { return a.themeCfg.Get().Palette }, func(id, _ string) {
		if paletteSig.Peek() != id {
			paletteSig.Set(id)
		}
	})
	isPicked := ui.NewSelector(paletteSig)

	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		ui.Text("外观").Style(
			s.Padding(0, kit.Space1), s.FontSize(mCaptionSize),
			s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
		)
		kit.Segmented(
			"m-settings-theme", "外观", themeIdx, len(themeOptions),
			kit.SegmentedFill, mSegmentHeight,
			func() {
				if idx := themeIdx.Peek(); idx >= 0 && idx < len(themeOptions) {
					a.setThemeSource(themeOptions[idx].source)
				}
			},
			func(i int) {
				ui.Text(themeOptions[i].label).Style(s.FontSize(mUISize), s.FontWeight(s.Medium))
			},
			func(i int) string { return themeOptions[i].label },
		)
		ui.Text("配色方案").Style(
			s.Padding(kit.Space1, kit.Space1, 0, kit.Space1),
			s.FontSize(mCaptionSize), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
		)
		ui.RadioGroup(func() {
			for row := range slices.Chunk(kit.SchemeChoices, 2) {
				ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
					for _, sc := range row {
						a.mobilePaletteCard(sc, paletteSig, isPicked)
					}
					for range 2 - len(row) {
						ui.Row().Style(s.Grow(1), s.MinWidth(0))
					}
				})
			}
		}).Key("m-settings-palette").Style(s.Width(s.Fill), s.Gap(kit.Space2)).Label("配色方案")
	})
}

func (a *App) mobilePaletteCard(
	sc kit.SchemeChoice, paletteSig *ui.Signal[string], isPicked *ui.Selector[string],
) {
	card := ui.RadioBase(paletteSig, sc.ID).Key("m-palette-" + sc.ID).
		Style(mPaletteCardBaseStyle).Label(sc.Name)
	card.OnChange(func() { a.setPalette(paletteSig.Peek()) })
	card.Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(kit.Space2+2),
		).Children(func() {
			kit.PaletteRingSwatch(sc.Scheme)
			ui.Text(sc.Name).Style(
				s.FontSize(mUISize), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Show(func() bool { return isPicked.Is(sc.ID) }, func() {
				ui.Icon(kit.CheckIcon).Style(
					s.FontSize(mIconSM), s.TextColor(s.Palette.Accent), s.NoShrink(true),
				)
			})
		})
	})
}

func (a *App) connStatusDotColor() s.Color {
	switch a.connState {
	case connConnected:
		return s.Palette.Success
	case connConnecting:
		return s.Palette.Warning
	case connError:
		return s.Palette.Danger
	default:
		return s.Palette.TextMuted
	}
}

func (a *App) connStatusPill() {
	ui.Dynamic(func() {
		a.connRev.Get()
		dotColor := a.connStatusDotColor()
		ui.Row().Style(
			s.Align(s.Center), s.Gap(kit.Space1+2), s.Padding(kit.Space1, kit.Space2+2),
			s.Radius(kit.RadiusLG), s.Background(kit.PillBg(dotColor)),
		).Children(func() {
			ui.Box().Style(
				s.Width(kit.StatusDotSize+1), s.Height(kit.StatusDotSize+1),
				s.Radius((kit.StatusDotSize+1)/2), s.Background(dotColor),
			)
			ui.Text(a.connStatusText()).Style(
				s.FontSize(mCaptionSize), s.TextColor(dotColor), s.NoWrap(true),
			)
		})
	})
}
