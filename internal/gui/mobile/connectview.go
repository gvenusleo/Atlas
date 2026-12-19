package mobile

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

const pairCodePlaceholder = "粘贴配对码"

// settingsPage 渲染移动端独立全屏设置页，由 ui.Router 承载滑入滑出与返回手势。
// 顶栏静止无横线，列表向下滚动离开顶部时显现 1px 细底边，与桌面端设置窗口一致。
func (a *App) settingsPage() {
	scroll := ui.NewScrollState()
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		a.settingsTopBar(scroll)
		ui.ScrollView().TrackScroll(scroll).
			Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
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

func (a *App) settingsTopBar(scroll *ui.ScrollState) {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true),
		s.Background(s.Palette.Background),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(func() s.Color {
			if scroll.Y() > 0 {
				return kit.TokenBorderSubtle
			}
			return s.Transparent
		}),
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
	pairDisabled := func() bool {
		return busyFn() || strings.TrimSpace(a.pairInput.Get()) == ""
	}
	pairLabel := func() string {
		a.connRev.Get()
		if a.pairing {
			return "配对中…"
		}
		return "配对"
	}
	hasPairErr := func() bool {
		a.connRev.Get()
		return a.pairErr != ""
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		mButton(kit.BtnPrimary, nil, "扫码配对", busyFn, a.openScanner).Style(s.Width(s.Fill))
		ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			mTextField("m-pair-input", a.pairInput, pairCodePlaceholder, hasPairErr).
				Keyboard(ui.KeyboardURL).
				Autocorrect(false).
				Capitalize(ui.CapitalizeNone).
				ReturnKey(ui.ReturnGo).
				OnSubmit(func() { a.pairWithURI(a.pairInput.Peek()) }).
				Style(s.Grow(1), s.MinWidth(0))
			mButton(kit.BtnSecondary, nil, pairLabel, pairDisabled, func() {
				a.pairWithURI(a.pairInput.Peek())
			}).Style(s.NoShrink(true))
		})
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Text("也可在桌面端设置中复制配对码后一键粘贴").Style(
				s.Grow(1), s.MinWidth(0),
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
			)
			mCompactButton(kit.BtnGhost, kit.CopyIcon, "粘贴配对码", busyFn, a.pastePairingCode).
				Style(s.NoShrink(true))
		})
		ui.Show(hasPairErr, func() {
			ui.Text(func() string {
				a.connRev.Get()
				return a.pairErr
			}).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger))
		})
	})
}

func (a *App) pastePairingCode() {
	raw := strings.TrimSpace(mygo.Clipboard.ReadText())
	if raw == "" {
		a.showToast("剪贴板为空")
		return
	}
	a.pairInput.Set(raw)
	if _, err := ws.ParsePairingURI(raw); err == nil {
		a.pairWithURI(raw)
		return
	}
	a.showToast("已填入剪贴板内容")
}

func (a *App) connectionStatusActions() {
	ui.Dynamic(func() {
		a.connRev.Get()
		if a.connErr != "" {
			ui.Text(a.connErr).Selectable().Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
			)
		}
		if a.serverURL == "" {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
			a.copyableMetaRow("连接地址", a.serverURL, a.serverURL)
			if a.fingerprint != "" {
				a.copyableMetaRow("TLS 证书指纹", ws.FormatFingerprint(a.fingerprint), a.fingerprint)
			}
			ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true)).Children(func() {
				if a.connState == connConnected || a.connState == connConnecting {
					mSegmentButton(kit.BtnSecondary, nil, "断开", false, a.disconnect)
				} else if !a.authRevoked {
					mSegmentButton(
						kit.BtnSecondary, kit.RotateCCWIcon, "重新连接", false, a.connectCurrent,
					)
				}
				mSegmentButton(kit.BtnDangerGhost, nil, "清除配对…", false, func() {
					a.clearPairOpen.Set(true)
				})
			})
			ui.Divider()
		})
	})
}

func (a *App) copyableMetaRow(label, display, raw string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1)).Children(func() {
			ui.Text(label).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted))
			ui.Text(display).Selectable().Style(
				s.Font(mCodeFontFamily), s.FontSize(mCodeSize),
				s.TextColor(s.Palette.Text), s.MaxLines(2),
			)
		})
		ui.ButtonBase().Label("复制" + label).OnClick(func() { a.copyText(raw) }).
			Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.CopyIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
			)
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
				mButton(kit.BtnSecondary, nil, "取消", false, func() {
					a.clearPairOpen.Set(false)
				}).AutoFocus().Style(s.Grow(1), s.NoShrink(false), s.Shrink(1))
				mButton(kit.BtnDanger, nil, "确认清除", false, a.clearPairing).
					Style(s.Grow(1), s.NoShrink(false), s.Shrink(1))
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
					mMediaButton("取消", a.closeScanner)
				})
			})
		})
	})
}

func (a *App) settingsAppearanceGroup() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		ui.Text("外观").Style(mSectionTitleStyle)
		kit.Segmented(
			"m-settings-theme", "外观模式", a.themeIdx, len(kit.ThemeChoices),
			kit.SegmentedFill, mSegmentHeight,
			func() {
				if idx := a.themeIdx.Peek(); idx >= 0 && idx < len(kit.ThemeChoices) {
					a.setThemeSource(kit.ThemeChoices[idx].Source)
				}
			},
			func(i int) {
				ui.Icon(kit.ThemeChoices[i].Icon).Style(s.FontSize(mIconSM), s.NoShrink(true))
				ui.Text(kit.ThemeChoices[i].Label).Style(
					s.FontSize(mUISize), s.FontWeight(s.Medium), s.SingleLine(true),
				)
			},
			func(i int) string { return kit.ThemeChoices[i].Label },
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
				InnerGap:   kit.Space2,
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
			s.Align(s.Center), s.Gap(kit.Space2), s.Padding(kit.Space1, kit.Space3),
			s.Radius(kit.RadiusLG), s.Background(kit.PillBg(dotColor)),
		).Children(func() {
			kit.InlineStatusDot(dotColor)
			ui.Text(a.connStatusText()).Style(
				s.FontSize(mCaptionSize), s.TextColor(dotColor), s.NoWrap(true),
			)
		})
	})
}
