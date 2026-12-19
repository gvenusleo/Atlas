package mobile

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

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

// settingsPage 渲染移动端独立全屏设置页，由 ui.Router 承载滑入滑出与返回手势。
func (a *App) settingsPage() {
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		a.settingsTopBar()
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Gap(kit.Space5),
				s.Padding(kit.Space3, kit.Space4, kit.Space6, kit.Space4),
			).Children(func() {
				a.settingsRemoteGroup()
				a.settingsAppearanceGroup()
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
		ui.ButtonBase().Label("返回").OnClick(a.closeSettings).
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
				s.FontSize(mCaptionSize), s.FontWeight(s.Semibold),
				s.TextColor(s.Palette.TextMuted),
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
	busyFn := func() bool {
		a.connRev.Get()
		return a.pairing || a.connState == connConnecting
	}
	pairLabel := func() string {
		a.connRev.Get()
		if a.pairing {
			return "配对中…"
		}
		return "配对"
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		ui.PrimaryButton("扫码配对").
			Disabled(busyFn).
			OnClick(a.openScanner).
			Style(s.Width(s.Fill), s.Height(mButtonHeight), s.FontSize(mUISize))
		ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			ui.TextInput(a.pairInput).
				Placeholder(pairCodePlaceholder).
				OnSubmit(func() { a.pairWithURI(a.pairInput.Peek()) }).
				Style(s.Grow(1), s.MinWidth(0), s.Height(mButtonHeight), s.FontSize(mUISize))
			ui.Button(pairLabel).
				Disabled(busyFn).
				OnClick(func() { a.pairWithURI(a.pairInput.Peek()) }).
				Style(
					s.Height(mButtonHeight), s.Padding(0, kit.Space4),
					s.FontSize(mUISize), s.NoShrink(true),
				)
		})
		ui.Show(func() bool {
			a.connRev.Get()
			return a.pairErr != ""
		}, func() {
			ui.Text(func() string {
				a.connRev.Get()
				return a.pairErr
			}).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger))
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
					ui.Button("断开").OnClick(a.disconnect).Style(
						s.Height(mSegmentHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize),
					)
				} else if !a.authRevoked {
					ui.Button("重新连接").OnClick(a.connectCurrent).Style(
						s.Height(mSegmentHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize),
					)
				}
				ui.Button("清除配对").OnClick(func() { a.clearPairOpen.Set(true) }).Style(
					s.Height(mSegmentHeight), s.Padding(0, kit.Space4),
					s.FontSize(mUISize), s.TextColor(s.Palette.Danger),
				)
			})
			ui.Divider()
		})
	})
}

func (a *App) clearPairingConfirmSheet() {
	uimobile.Sheet(a.clearPairOpen, uimobile.SheetOptions{
		Detents: []float32{0.34},
		Label:   "确认清除配对",
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space4, kit.Space4, kit.Space6, kit.Space4),
			s.Gap(kit.Space3),
		).Children(func() {
			ui.Text("清除配对信息？").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
			ui.Text("将断开当前连接并删除本机保存的令牌与证书指纹，之后需重新扫码或粘贴配对码").Style(
				s.FontSize(mBodySize), s.TextColor(s.Palette.TextMuted),
			)
			ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
				ui.Button("取消").OnClick(func() { a.clearPairOpen.Set(false) }).Style(
					s.Grow(1), s.NoShrink(false), s.Shrink(1),
					s.Height(mButtonHeight), s.FontSize(mUISize),
				)
				ui.Button("确认清除").OnClick(a.clearPairing).Style(
					s.Grow(1), s.NoShrink(false), s.Shrink(1),
					s.Height(mButtonHeight), s.FontSize(mUISize),
					s.Background(kit.TokenFillDangerSubtle), s.TextColor(s.Palette.Danger),
				)
			})
		})
	})
}

func (a *App) scannerOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	alpha := ui.AnimateTo(func() float32 {
		if a.scannerOpen.Get() {
			return 1
		}
		return 0
	}, mOverlayFadeAnim)
	visible := ui.NewMemo(func() bool {
		return a.scannerOpen.Get() || alpha.Get() > 0
	})
	ui.Show(visible, func() {
		ui.Overlay(func() {
			ui.Box().
				IgnoreInput(func() bool { return !a.scannerOpen.Get() }).
				AccessHidden(func() bool { return !a.scannerOpen.Get() }).
				OverlayShortcut(0, ui.KeyEscape, a.closeScanner).
				Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
					s.Background(kit.MaskOpaqueColor()), ui.LiveOpacity(alpha),
				).Children(func() {
				ui.Box().Hidden(func() bool { return !a.scannerOpen.Get() }).Modal()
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
						Style(s.Height(mInputHeight), s.FontSize(mUISize))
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

var mPaletteCardExtraStyle = s.Of(
	s.BorderColor(kit.TokenBorderSubtle),
	s.Background(s.Palette.Surface),
)

func (a *App) settingsAppearanceGroup() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		ui.Text("外观").Style(
			s.Padding(0, kit.Space1), s.FontSize(mCaptionSize),
			s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
		)
		kit.Segmented(
			"m-settings-theme", "外观", a.themeIdx, len(themeOptions),
			kit.SegmentedFill, mSegmentHeight,
			func() {
				if idx := a.themeIdx.Peek(); idx >= 0 && idx < len(themeOptions) {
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
		kit.PaletteGrid("m-settings-palette", "配色方案", a.paletteSig, a.setPalette,
			kit.PaletteGridOptions{
				Columns:    2,
				ItemHeight: mButtonHeight,
				FontSize:   mUISize,
				IconSize:   mIconSM,
				Radius:     kit.RadiusMD,
				Gap:        kit.Space2,
				CardPadX:   kit.Space3,
				InnerGap:   kit.Space2 + 2,
				CardStyle:  mPaletteCardExtraStyle,
				KeyPrefix:  "m-palette-",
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
