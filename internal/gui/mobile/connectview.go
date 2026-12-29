package mobile

import (
	"net/url"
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
				s.FontSize(mIconMD), s.TextColor(s.Palette.Text),
			)
		})
		ui.Text("设置").Style(
			s.Grow(1), s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
		)
	})
}

func (a *App) settingsRemoteGroup() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		ui.Text("远程连接").Style(mSectionTitleStyle)
		a.remoteConnectionCard(false)
	})
}

// remoteConnectionCard 为设置页与未连接首页提供统一的远程连接卡片：
// 已配对时展示主机状态、等宽操作与折叠详情；未配对时展示精简配对表单（首页附带欢迎引导头）。
func (a *App) remoteConnectionCard(showLandingHeader bool) {
	paired := func() bool {
		a.connRev.Get()
		return a.serverURL != ""
	}
	ui.Column().Style(mCardGroupStyle).Children(func() {
		ui.DynamicOn(paired, func(isPaired bool) {
			if isPaired {
				a.pairedRemoteCard()
				return
			}
			a.unpairedRemoteCard(showLandingHeader)
		})
	})
}

func (a *App) unpairedRemoteCard(showLandingHeader bool) {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(kit.Space4), s.Gap(kit.Space3), mPageFadeAttr,
	).Children(func() {
		if showLandingHeader {
			ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
					ui.Icon(kit.PlugIcon).Style(
						s.FontSize(mIconLG), s.TextColor(s.Palette.Accent),
					)
					ui.Text("连接桌面端").Style(
						s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
					)
				})
				ui.Text("扫描桌面端二维码，或粘贴配对码").Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				)
			})
		}
		a.remoteConnErrorBanner()
		a.pairingControls()
	})
}

func (a *App) pairedRemoteCard() {
	hasServerName := func() bool {
		a.connRev.Get()
		return a.serverName != ""
	}
	ui.Column().Style(s.Width(s.Fill), mPageFadeAttr).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space4), s.Gap(kit.Space3),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1/2)).Children(func() {
					ui.DynamicOn(hasServerName, func(named bool) {
						if named {
							ui.Text(func() string {
								a.connRev.Get()
								return a.serverName
							}).Style(
								s.FontSize(mBodySize), s.FontWeight(s.Semibold), s.SingleLine(true),
							)
							ui.Text(func() string {
								a.connRev.Get()
								return remoteHostLabel(a.serverURL)
							}).Style(
								s.Font(mCodeFontFamily), s.FontSize(mCaptionSize),
								s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
							)
							return
						}
						ui.Text(func() string {
							a.connRev.Get()
							return remoteHostLabel(a.serverURL)
						}).Style(
							s.Font(mCodeFontFamily), s.FontSize(mBodySize),
							s.FontWeight(s.Medium), s.SingleLine(true),
						)
					})
				})
				a.connStatusPill()
			})
			a.remoteConnErrorBanner()
			a.pairedRemoteActions()
		})
		ui.Show(a.repairOpen, func() {
			ui.Column().Style(
				s.Width(s.Fill), s.NoShrink(true), kit.CollapsiblePanelAttr,
			).Children(func() {
				ui.Divider()
				ui.Column().Style(
					s.Width(s.Fill), s.Padding(kit.Space4), s.Gap(kit.Space3),
				).Children(a.pairingControls)
			})
		})
		ui.Divider()
		a.pairedRemoteDetails()
		ui.Divider()
		a.clearPairingActionRow()
	})
}

func (a *App) remoteConnErrorBanner() {
	hasErr := func() bool {
		a.connRev.Get()
		return a.connErr != ""
	}
	ui.Show(hasErr, func() {
		ui.Box().Style(kit.BannerStyle(s.Palette.Danger, 0)).Children(func() {
			ui.Text(func() string {
				a.connRev.Get()
				return a.connErr
			}).Selectable().Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger))
		})
	})
}

func (a *App) pairedRemoteActions() {
	type actionMode struct {
		connected   bool
		authRevoked bool
	}
	mode := func() actionMode {
		a.connRev.Get()
		return actionMode{
			connected:   a.connState == connConnected,
			authRevoked: a.authRevoked,
		}
	}
	connecting := func() bool {
		a.connRev.Get()
		return a.connState == connConnecting
	}
	reconnectLabel := func() string {
		if connecting() {
			return "连接中…"
		}
		return "重新连接"
	}
	repairLabel := func() string {
		if a.repairOpen.Get() {
			return "收起配对"
		}
		return "重新配对"
	}
	toggleRepair := func() { a.repairOpen.Set(!a.repairOpen.Peek()) }
	equalHalf := s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(false), s.Shrink(1))

	ui.DynamicOn(mode, func(m actionMode) {
		if m.authRevoked {
			mButton(kit.BtnPrimary, nil, repairLabel, false, toggleRepair).
				Style(s.Width(s.Fill))
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
			if m.connected {
				mButton(kit.BtnSecondary, nil, "断开", false, a.disconnect).
					Style(equalHalf)
			} else {
				mButton(
					kit.BtnPrimary, kit.RotateCCWIcon, reconnectLabel, connecting, a.connectCurrent,
				).Style(equalHalf)
			}
			mButton(kit.BtnSecondary, nil, repairLabel, false, toggleRepair).
				Style(equalHalf)
		})
	})
}

func (a *App) pairedRemoteDetails() {
	co := ui.CollapsibleBase(a.connDetailsOpen)
	co.Trigger.Label("连接详情").Style(
		s.Width(s.Fill), s.MinHeight(mRowHeight), s.Padding(kit.Space2, kit.Space4),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space2),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		ui.Text("连接详情").Style(s.Grow(1), s.MinWidth(0), s.FontSize(mUISize))
		ui.Icon(kit.ChevronIcon).Style(
			s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
			kit.ChevronAnimAttr,
			s.Rotate(func() float32 {
				if a.connDetailsOpen.Get() {
					return 90
				}
				return 0
			}),
		)
	})
	type detailsKey struct {
		url    string
		fp     string
		device string
	}
	details := func() detailsKey {
		a.connRev.Get()
		return detailsKey{
			url:    a.serverURL,
			fp:     a.fingerprint,
			device: formatLocalDeviceLabel(a.localDevice),
		}
	}
	co.Panel(func(panel ui.Element) {
		panel.Style(s.Width(s.Fill), s.NoShrink(true), kit.CollapsiblePanelAttr)
		ui.Column().Style(
			s.Width(s.Fill), s.Gap(kit.Space3),
			s.Padding(kit.Space2, kit.Space4, kit.Space3, kit.Space4),
		).Children(func() {
			ui.DynamicOn(details, func(d detailsKey) {
				if d.device != "" {
					a.readonlyMetaRow("本机设备", d.device)
				}
				if d.url != "" {
					a.copyableMetaRow("连接地址", d.url, d.url)
				}
				if d.fp != "" {
					a.copyableMetaRow(
						"TLS 证书指纹", ws.FormatFingerprint(d.fp), d.fp,
					)
				}
			})
		})
	})
}

func formatLocalDeviceLabel(d ws.DeviceInfo) string {
	var parts []string
	if d.Name != "" {
		parts = append(parts, d.Name)
	}
	osPart := strings.TrimSpace(strings.Join(
		[]string{d.Platform, d.OSVersion}, " ",
	))
	if osPart != "" {
		parts = append(parts, osPart)
	}
	return strings.Join(parts, " · ")
}

func (a *App) readonlyMetaRow(label, display string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space1)).Children(func() {
		ui.Text(label).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted))
		ui.Text(display).Selectable().Style(
			s.FontSize(mUISize), s.TextColor(s.Palette.Text), s.MaxLines(2),
		)
	})
}

func (a *App) clearPairingActionRow() {
	ui.ButtonBase().Label("清除配对…").OnClick(func() {
		a.clearPairOpen.Set(true)
	}).Style(
		s.Width(s.Fill), s.MinHeight(mRowHeight), s.Padding(kit.Space2, kit.Space4),
		s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(kit.TokenFillDangerHover)),
		s.Pressed(s.Background(kit.TokenFillDangerPressed)),
	).Children(func() {
		ui.Text("清除配对…").Style(
			s.FontSize(mUISize), s.FontWeight(s.Medium), s.TextColor(s.Palette.Danger),
		)
	})
}

func (a *App) pairingControls() {
	busyFn := func() bool {
		a.connRev.Get()
		return a.pairing || a.readingQR || a.connState == connConnecting
	}
	actionLabel := func() string {
		a.connRev.Get()
		if a.pairing {
			return "配对中…"
		}
		if strings.TrimSpace(a.pairInput.Get()) == "" {
			return "粘贴"
		}
		return "配对"
	}
	hasPairErr := func() bool {
		a.connRev.Get()
		return a.pairErr != ""
	}
	equalHalf := s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(false), s.Shrink(1))
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
			mButton(kit.BtnPrimary, nil, "扫码配对", busyFn, a.openScanner).Style(equalHalf)
			mButton(kit.BtnSecondary, nil, "相册识别", busyFn, a.pickPairingQRImage).
				Style(equalHalf)
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space3)).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(kit.TokenBorderSubtle))
			ui.Text("或使用配对码").Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.NoWrap(true),
			)
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(kit.TokenBorderSubtle))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			mTextField("m-pair-input", a.pairInput, pairCodePlaceholder, hasPairErr).
				Keyboard(ui.KeyboardURL).
				Autocorrect(false).
				Capitalize(ui.CapitalizeNone).
				ReturnKey(ui.ReturnGo).
				OnSubmit(func() { a.pairWithURI(a.pairInput.Peek()) }).
				Style(s.Grow(1), s.MinWidth(0))
			mButton(kit.BtnSecondary, nil, actionLabel, busyFn, func() {
				if strings.TrimSpace(a.pairInput.Peek()) == "" {
					a.pastePairingCode()
					return
				}
				a.pairWithURI(a.pairInput.Peek())
			}).Style(s.NoShrink(true))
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

func remoteHostLabel(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		return u.Host
	}
	return rawURL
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
			Style(mCompactIconBtnStyle).Children(func() {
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
			s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4, kit.Space6, kit.Space4),
			s.Gap(kit.Space3),
		).Children(func() {
			ui.Text("清除配对信息？").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
			ui.Text("将断开当前连接并删除本机保存的令牌与证书指纹，之后需重新扫码或粘贴配对码").Style(
				s.FontSize(mBodySize), s.TextColor(s.Palette.TextMuted),
			)
			ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
				equalHalf := s.Of(
					s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
				)
				mButton(kit.BtnSecondary, nil, "取消", false, func() {
					a.clearPairOpen.Set(false)
				}).AutoFocus().Style(equalHalf)
				mButton(kit.BtnDanger, nil, "确认清除", false, a.clearPairing).
					Style(equalHalf)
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
						s.Padding(safe.Get().Top+kit.Space2, kit.Space4, kit.Space2, kit.Space4),
						s.Align(s.Center), s.Justify(s.SpaceBetween),
						s.Background(kit.OnMediaOverlayBg()),
					)
				})).Children(func() {
					ui.Text("扫描配对二维码").Style(
						s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
						s.TextColor(kit.OnMediaOverlayFg()),
					)
					ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
						mMediaButton("相册", a.pickPairingQRImage)
						mMediaButton("取消", a.closeScanner)
					})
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

type connStatusKey struct {
	state   connState
	pairing bool
	revoked bool
}

func (a *App) currentConnStatusKey() connStatusKey {
	a.connRev.Get()
	return connStatusKey{
		state:   a.connState,
		pairing: a.pairing,
		revoked: a.authRevoked,
	}
}

func (a *App) connStatusPill() {
	ui.DynamicOn(a.currentConnStatusKey, func(connStatusKey) {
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
