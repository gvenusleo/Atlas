package desktop

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"rsc.io/qr"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	remotePortFieldW = 96
	remoteQRBoxSize  = 164
	remoteQRQuiet    = 2
)

func (a *App) remoteSettings() {
	rm := &a.settings.remote
	statusMemo := ui.NewMemoFunc(func() ws.ServerStatus {
		_ = a.remoteRev.Get()
		return a.remoteStatus()
	}, nil)
	statusFn := statusMemo.Get
	localURLsMemo := ui.NewMemoFunc(func() []string {
		return statusFn().URLs
	}, slices.Equal)
	customURLsMemo := ui.NewMemoFunc(func() []string {
		_ = a.settingsRev.Get()
		_, custom := a.remoteURLGroups(localURLsMemo.Get())
		return custom
	}, slices.Equal)
	urlWatchKey := func() string {
		return strings.Join(localURLsMemo.Get(), "\n") + "\x00" +
			strings.Join(customURLsMemo.Get(), "\n")
	}
	ui.Watch(urlWatchKey, func(_, _ string) {
		a.syncRemotePairURL()
	})
	showAdvanced := func() bool {
		return rm.on.Get() || statusFn().Running
	}
	portErr := func() string {
		if !showAdvanced() {
			return ""
		}
		_, msg := parseRemotePort(rm.port.Get())
		return msg
	}

	a.remoteSwitchCard(statusFn)
	ui.Show(func() bool { return statusFn().Running }, func() {
		a.remotePairingCard(statusFn, localURLsMemo.Get, customURLsMemo.Get)
	})
	a.remoteDevicesSection(statusFn)
	ui.Show(showAdvanced, func() {
		a.remoteAdvancedCard(statusFn, localURLsMemo.Get, customURLsMemo.Get, portErr)
	})

	ui.Show(func() bool {
		_ = a.remoteRev.Get()
		return portErr() != "" || a.remoteErr != ""
	}, func() {
		ui.Text(func() string {
			_ = a.remoteRev.Get()
			if msg := portErr(); msg != "" {
				return msg
			}
			return a.remoteErr
		}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger), s.Padding(0, space1))
	})
}

func (a *App) remoteSwitchCard(statusFn func() ws.ServerStatus) {
	rm := &a.settings.remote
	subtitle := func() string {
		_ = a.remoteRev.Get()
		srv := statusFn()
		if !srv.Running {
			if rm.on.Get() {
				if a.remoteErr != "" {
					return "未启动，请展开高级设置检查端口"
				}
				return "正在启动远程连接…"
			}
			return "允许局域网内的手机连接并控制这台电脑上的 Atlas"
		}
		onlineDevices := len(srv.OnlineDevices)
		if onlineDevices == 0 && srv.Clients > 0 {
			onlineDevices = srv.Clients
		}
		if onlineDevices == 0 {
			return "已开启，等待设备连接"
		}
		if srv.Clients > onlineDevices {
			return fmt.Sprintf("已开启，当前在线 %d 台设备（%d 个连接）", onlineDevices, srv.Clients)
		}
		return fmt.Sprintf("已开启，当前在线 %d 台设备", onlineDevices)
	}
	settingCard(func() {
		settingItemWith(func() {
			ui.Text("开启远程连接").Style(s.FontSize(uiSize))
			ui.Text(subtitle).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
		}, func() {
			ui.Switch(rm.on, "").Key("settings-remote-on").Label("开启远程连接").
				OnChange(func() { a.setRemoteEnabled(rm.on.Peek()) })
		})
	})
}

func (a *App) remoteAdvancedCard(
	statusFn func() ws.ServerStatus,
	localFn, customFn func() []string,
	portErr func() string,
) {
	rm := &a.settings.remote
	summary := func() string {
		_ = a.settingsRev.Get()
		return fmt.Sprintf("端口 %d", a.prefs.Remote.effectivePort())
	}
	portDirty := func() bool {
		_ = a.settingsRev.Get()
		port, msg := parseRemotePort(rm.port.Get())
		return msg == "" && port != a.prefs.Remote.effectivePort()
	}
	settingCollapsibleCard("settings-remote-advanced", rm.advanced,
		"高级设置", summary, func() {
			remoteAdvancedRow(func() {
				ui.Text("监听端口").Style(s.FontSize(uiSize))
				ui.Text("端口冲突时可修改，修改后需重新配对或重连").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				)
			}, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.NoShrink(true)).Children(func() {
					in := uiTextField("settings-remote-port", rm.port,
						strconv.Itoa(ws.DefaultPort), func() bool {
							return portErr() != ""
						})
					in.OnSubmit(a.applyRemotePort)
					in.Style(s.Width(remotePortFieldW))
					uiButton(btnSecondary, nil, "应用", func() bool { return !portDirty() },
						a.applyRemotePort)
				})
			})
			ui.Show(func() bool { return statusFn().Running }, func() {
				ui.Divider()
				a.remoteAddressRow(localFn, customFn)
				ui.Show(func() bool { return statusFn().Fingerprint != "" }, func() {
					ui.Divider()
					a.remoteFingerprintRow(statusFn)
				})
			})
		})
}

func remoteAdvancedRow(label, control func()) {
	ui.Row().Style(s.Align(s.Center), s.Gap(space4)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space1/2)).Children(label)
		control()
	})
}

func (a *App) remoteAddressRow(localFn, customFn func() []string) {
	rm := &a.settings.remote
	activeURL := func() string {
		return resolveSelectedRemoteURL(localFn(), customFn(), rm.pairURL.Get())
	}
	remoteAdvancedRow(func() {
		ui.Text("连接地址").Style(s.FontSize(uiSize))
		ui.Text(activeURL).Style(
			s.Font(a.codeFontFamily), s.FontSize(codeSize),
			s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		).Selectable().Tooltip(func() string {
			all := append(slices.Clone(localFn()), customFn()...)
			return strings.Join(all, "\n")
		})
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.NoShrink(true)).Children(func() {
			a.remoteAddressPicker("settings-remote-adv-url", "连接地址", localFn, customFn)
			uiButton(btnSecondary, copyIcon, "复制",
				func() bool { return activeURL() == "" },
				func() {
					u := resolveSelectedRemoteURL(localFn(), customFn(), peekSig(rm.pairURL))
					if u != "" {
						a.copyRemoteText(u, "已复制连接地址")
					}
				})
		})
	})
}

func (a *App) remoteFingerprintRow(statusFn func() ws.ServerStatus) {
	fpDisplay := func() string {
		return ws.FormatFingerprint(statusFn().Fingerprint)
	}
	remoteAdvancedRow(func() {
		ui.Text("TLS 证书指纹（SHA-256）").Style(s.FontSize(uiSize))
		ui.Text(fpDisplay).Style(
			s.Font(a.codeFontFamily), s.FontSize(codeSize),
			s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		).Selectable()
	}, func() {
		uiButton(btnSecondary, copyIcon, "复制指纹",
			func() bool { return statusFn().Fingerprint == "" },
			func() { a.copyRemoteText(a.remoteStatus().Fingerprint, "已复制证书指纹") })
	})
}

type pairingCardKey struct {
	hasURL    bool
	active    bool
	code      string
	expiresAt int64
}

func (a *App) remotePairingCard(
	statusFn func() ws.ServerStatus, localFn, customFn func() []string,
) {
	if a.remoteAuth() == nil {
		return
	}
	cardKey := func() pairingCardKey {
		auth := a.remoteAuth()
		if auth == nil || (len(localFn()) == 0 && len(customFn()) == 0) {
			return pairingCardKey{}
		}
		_ = a.remoteRev.Get()
		p, active := auth.ActivePairing()
		if !active {
			return pairingCardKey{hasURL: true}
		}
		return pairingCardKey{
			hasURL:    true,
			active:    true,
			code:      p.Code,
			expiresAt: p.ExpiresAt.UnixNano(),
		}
	}
	ui.DynamicOn(cardKey, func(k pairingCardKey) {
		if !k.hasURL {
			return
		}
		if !k.active {
			settingCard(func() {
				settingItem("设备配对", "生成 5 分钟有效的一次性配对二维码与配对码", func() {
					uiButton(btnPrimary, nil, "配对新设备", false, a.startRemotePairing)
				})
			})
			return
		}
		a.remotePairingActiveCard(statusFn, localFn, customFn, k)
	})
}

func (a *App) remotePairingActiveCard(
	statusFn func() ws.ServerStatus,
	localFn, customFn func() []string,
	k pairingCardKey,
) {
	rm := &a.settings.remote
	uriMemo := ui.NewMemo(func() string {
		activeURL := resolveSelectedRemoteURL(localFn(), customFn(), rm.pairURL.Get())
		return ws.BuildPairingURI(activeURL, statusFn().Fingerprint, k.code)
	})
	expText := fmt.Sprintf(
		"一次性有效，将于 %s 过期，配对成功后自动作废",
		time.Unix(0, k.expiresAt).Local().Format("15:04:05"),
	)
	settingCard(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space4), s.Padding(space4)).Children(func() {
			ui.DynamicOn(uriMemo.Get, func(uri string) {
				if code, err := qr.Encode(uri, qr.M); err == nil && code != nil {
					drawPairingQR(code)
				}
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space2)).Children(func() {
				ui.Text("手机扫码或粘贴配对码").Style(
					s.FontSize(uiSize), s.FontWeight(s.Semibold),
				)
				ui.Text(expText).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				)
				ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
					ui.Text("配对地址").Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
						s.NoShrink(true),
					)
					a.remoteAddressPicker("settings-remote-pair-url", "配对地址", localFn, customFn)
				})
				ui.Row().Style(s.Gap(space2), s.Wrap(true)).Children(func() {
					uiButton(btnSecondary, copyIcon, "复制配对码", false, func() {
						a.copyRemoteText(uriMemo.Get(), "已复制配对码")
					})
					uiButton(btnSecondary, nil, "刷新配对码", false, a.startRemotePairing)
					uiButton(btnSecondary, nil, "关闭", false, a.cancelRemotePairing)
				})
			})
		})
	})
}

func (a *App) remoteAddressPicker(
	key, label string, localFn, customFn func() []string,
) {
	rm := &a.settings.remote
	open := ui.NewSignal(false)
	activeURL := func() string {
		return resolveSelectedRemoteURL(localFn(), customFn(), rm.pairURL.Get())
	}
	btn := ui.ButtonBase().Key(key)
	styleSelectTrigger(btn, label, nil, func() string {
		return formatRemoteURLHost(activeURL())
	}, true, false).Tooltip(activeURL)
	btn.OnClick(func() { open.Set(!open.Peek()) })

	btnSize := btn.Size()
	ui.PopoverBase(btn, open, func(panel ui.Element) {
		popupPanel(panel).Style(
			s.MinWidth(func() s.Length { return s.Px(max(btnSize.Get().Width, 240)) }),
			s.MaxWidth(340),
		)
		a.remoteAddressMenuItems(open, localFn, customFn)
	}, ui.Placement{Offset: space1})
}

func (a *App) remoteAddressMenuItems(
	open *ui.Signal[bool], localFn, customFn func() []string,
) {
	rm := &a.settings.remote
	isCur := ui.NewSelector(rm.pairURL)
	ui.Dynamic(func() {
		local, custom := localFn(), customFn()
		for _, item := range local {
			a.remoteAddressOptionRow(item, false, isCur, open)
		}
		if len(custom) > 0 {
			if len(local) > 0 {
				ui.Divider().Style(s.Margin(space1, space2))
			}
			for _, item := range custom {
				a.remoteAddressOptionRow(item, true, isCur, open)
			}
		}
	})
	ui.Divider().Style(s.Margin(space1, space1))
	addBtn := popupHoverItem(ui.ButtonBase().Key("add-remote-url")).Style(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	).Label("添加自定义地址…").OnClick(func() {
		open.Set(false)
		a.openAddRemoteURL()
	})
	addBtn.Children(func() {
		ui.Icon(plusIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Accent))
		ui.Text("添加自定义地址…").Style(s.FontSize(uiSize), s.TextColor(s.Palette.Accent))
	})
}

func (a *App) remoteAddressOptionRow(
	item string, custom bool, isCur *ui.Selector[string], open *ui.Signal[bool],
) {
	label := formatRemoteURLHost(item)
	checked := func() bool { return isCur.Is(item) }
	if !custom {
		row := popupHoverItem(ui.ButtonBase()).Style(
			s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
		).Label(label).Tooltip(item).OnClick(func() {
			open.Set(false)
			a.chooseRemoteURL(item)
		})
		row.Children(func() {
			menuChoiceText(label, checked)
			menuCheckSlot(checked)
		})
		return
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(space1)).Children(func() {
		row := popupHoverItem(ui.ButtonBase()).Style(
			s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
			s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
		).Label(label).Tooltip(item).OnClick(func() {
			open.Set(false)
			a.chooseRemoteURL(item)
		})
		row.Children(func() {
			menuChoiceText(label, checked)
			menuCheckSlot(checked)
		})
		iconButton(trashIcon, "移除自定义地址 "+label, controlHeightSM, func() {
			a.removeCustomRemoteURL(item)
		})
	})
}

func formatRemoteURLHost(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func drawPairingQR(code *qr.Code) {
	box := ui.Box().Role(ui.RoleImage).Label("远程配对二维码").Style(
		s.Width(remoteQRBoxSize), s.Height(remoteQRBoxSize),
		s.Radius(radiusSM), s.NoShrink(true),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, kit.OnMediaOverlayFg(), radiusSM)
		total := float32(code.Size + remoteQRQuiet*2)
		cell := min(r.W, r.H) / total
		ox := r.X + (r.W-cell*total)/2
		oy := r.Y + (r.H-cell*total)/2
		fg := kit.MaskOpaqueColor()
		for y := range code.Size {
			for x := range code.Size {
				if code.Black(x, y) {
					p.Fill(ui.Rect{
						X: ox + float32(x+remoteQRQuiet)*cell,
						Y: oy + float32(y+remoteQRQuiet)*cell,
						W: cell + 0.2,
						H: cell + 0.2,
					}, fg, 0)
				}
			}
		}
	})
}

func (a *App) remoteDevicesSection(statusFn func() ws.ServerStatus) {
	if a.remoteAuth() == nil {
		return
	}
	ui.Dynamic(func() {
		st := statusFn()
		auth := a.remoteAuth()
		if auth == nil {
			return
		}
		devices := auth.ListDevices()
		if len(devices) == 0 && !st.Running {
			return
		}
		settingSection("已配对设备", func() {
			if len(devices) == 0 {
				settingCard(func() {
					settingItem("暂无已配对设备", "点击上方「配对新设备」添加手机或平板", func() {})
				})
				return
			}
			connsByDev := groupConnectionsByDevice(st.Connections)
			sortRemoteDevices(devices, connsByDev)
			settingCardList(len(devices), func(i int) any { return devices[i].ID }, func(i int) {
				dev := devices[i]
				a.remoteDeviceRow(dev, connsByDev[dev.ID])
			})
		})
	})
}

func groupConnectionsByDevice(conns []ws.ConnectedClient) map[string][]ws.ConnectedClient {
	if len(conns) == 0 {
		return nil
	}
	out := make(map[string][]ws.ConnectedClient)
	for _, c := range conns {
		if c.DeviceID == "" {
			continue
		}
		out[c.DeviceID] = append(out[c.DeviceID], c)
	}
	return out
}

func sortRemoteDevices(devices []ws.PairedDevice, conns map[string][]ws.ConnectedClient) {
	slices.SortFunc(devices, func(a, b ws.PairedDevice) int {
		aOnline, bOnline := len(conns[a.ID]) > 0, len(conns[b.ID]) > 0
		if aOnline != bOnline {
			if aOnline {
				return -1
			}
			return 1
		}
		if aOnline {
			return cmp.Or(
				conns[b.ID][0].ConnectedAt.Compare(conns[a.ID][0].ConnectedAt),
				cmp.Compare(a.ID, b.ID),
			)
		}
		aTime := a.LastSeenAt
		if aTime.IsZero() {
			aTime = a.CreatedAt
		}
		bTime := b.LastSeenAt
		if bTime.IsZero() {
			bTime = b.CreatedAt
		}
		return cmp.Or(bTime.Compare(aTime), cmp.Compare(a.ID, b.ID))
	})
}

func (a *App) remoteDeviceRow(dev ws.PairedDevice, conns []ws.ConnectedClient) {
	online := len(conns) > 0
	dotColor := s.Palette.TextMuted
	if online {
		dotColor = s.Palette.Success
	}
	summary := formatRemoteDeviceSummary(dev, conns)
	tip := formatRemoteDeviceTooltip(dev, conns)

	settingItemWith(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.MinWidth(0)).Children(func() {
			kit.InlineStatusDot(dotColor)
			ui.Text(dev.Name).Style(
				s.FontSize(uiSize), s.FontWeight(s.Medium), s.SingleLine(true),
				s.MinWidth(0), s.Shrink(1),
			)
			if online {
				tag := "在线"
				if len(conns) > 1 {
					tag = fmt.Sprintf("在线 · %d 个连接", len(conns))
				}
				ui.Text(tag).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Success),
					s.NoWrap(true), s.NoShrink(true),
				)
			}
		})
		ui.Text(summary).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		).Tooltip(tip)
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space1), s.NoShrink(true)).Children(func() {
			iconButton(pencilIcon, "重命名设备…", controlHeightMD, func() {
				a.openRenameRemoteDevice(dev)
			})
			if online {
				uiButton(btnSecondary, nil, "断开", false, func() {
					a.disconnectRemoteDevice(dev.ID)
				})
			}
			uiButton(btnDangerGhost, nil, "撤销…", false, func() {
				a.askRevokeRemoteDevice(dev)
			})
		})
	})
}

func formatRemoteDeviceSummary(dev ws.PairedDevice, conns []ws.ConnectedClient) string {
	var parts []string
	if spec := formatDeviceSpec(dev); spec != "" {
		parts = append(parts, spec)
	}
	if len(conns) > 0 {
		if ip := formatOnlineIPs(conns); ip != "" {
			parts = append(parts, ip)
		}
		if !conns[0].ConnectedAt.IsZero() {
			parts = append(parts, "连于 "+formatLocalTimeShort(conns[0].ConnectedAt))
		}
	} else {
		if dev.LastIP != "" {
			parts = append(parts, dev.LastIP)
		}
		if !dev.LastSeenAt.IsZero() {
			parts = append(parts, "最近活跃 "+formatLocalTimeShort(dev.LastSeenAt))
		} else if !dev.CreatedAt.IsZero() {
			parts = append(parts, "配对于 "+dev.CreatedAt.Local().Format("01-02 15:04"))
		}
	}
	return strings.Join(parts, " · ")
}

func formatDeviceSpec(dev ws.PairedDevice) string {
	var parts []string
	if dev.Model != "" && !strings.EqualFold(dev.Model, dev.Name) {
		parts = append(parts, dev.Model)
	}
	osPart := strings.TrimSpace(strings.Join([]string{dev.Platform, dev.OSVersion}, " "))
	if osPart != "" {
		parts = append(parts, osPart)
	}
	if dev.AppVersion != "" {
		parts = append(parts, "Atlas "+dev.AppVersion)
	}
	return strings.Join(parts, " · ")
}

func formatOnlineIPs(conns []ws.ConnectedClient) string {
	var ips []string
	for _, c := range conns {
		if c.RemoteIP != "" && !slices.Contains(ips, c.RemoteIP) {
			ips = append(ips, c.RemoteIP)
		}
	}
	if len(ips) == 0 {
		return ""
	}
	if len(ips) == 1 {
		return ips[0]
	}
	return fmt.Sprintf("%s 等 %d 个地址", ips[0], len(ips))
}

func formatLocalTimeShort(t time.Time) string {
	local := t.Local()
	now := time.Now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("01-02 15:04")
}

func formatRemoteDeviceTooltip(dev ws.PairedDevice, conns []ws.ConnectedClient) string {
	lines := []string{"设备名称：" + dev.Name}
	if dev.Model != "" {
		lines = append(lines, "设备型号："+dev.Model)
	}
	if osPart := strings.TrimSpace(strings.Join(
		[]string{dev.Platform, dev.OSVersion}, " ",
	)); osPart != "" {
		lines = append(lines, "系统版本："+osPart)
	}
	if dev.AppVersion != "" {
		lines = append(lines, "应用版本：Atlas "+dev.AppVersion)
	}
	if len(conns) > 0 {
		for i, c := range conns {
			prefix := "当前连接"
			if len(conns) > 1 {
				prefix = fmt.Sprintf("当前连接 %d", i+1)
			}
			detail := cmp.Or(c.RemoteIP, "未知地址")
			if !c.ConnectedAt.IsZero() {
				detail += "（连于 " + c.ConnectedAt.Local().Format("01-02 15:04:05") + "）"
			}
			lines = append(lines, prefix+"："+detail)
		}
	} else {
		if dev.LastIP != "" {
			lines = append(lines, "上次地址："+dev.LastIP)
		}
		if !dev.LastSeenAt.IsZero() {
			lines = append(lines, "最近活跃："+dev.LastSeenAt.Local().Format("2006-01-02 15:04"))
		}
	}
	if !dev.CreatedAt.IsZero() {
		lines = append(lines, "配对时间："+dev.CreatedAt.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(lines, "\n")
}

func (a *App) remoteDeviceDialogs() {
	rm := &a.settings.remote
	a.remoteAddURLDialog()
	compactModal("remote-rename-device", rm.renameOpen, func(_ ui.Element) {
		ui.Text("重命名设备").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		in := uiTextField("remote-rename-input", rm.renameText, "输入设备名称", func() bool {
			return rm.renameErr.Get() != ""
		}).OnChange(func() {
			if peekSig(rm.renameErr) != "" {
				setSig(rm.renameErr, "")
			}
		}).OnSubmit(a.saveRenameRemoteDevice)
		in.AutoFocus().Style(s.Width(320))
		ui.Show(func() bool { return rm.renameErr.Get() != "" }, func() {
			ui.Text(rm.renameErr).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
			)
		})
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, a.closeRenameRemoteDevice)
			uiButton(btnPrimary, nil, "保存", rm.renameBusy, a.saveRenameRemoteDevice)
		})
	})

	confirmDialog("remote-revoke-device", rm.revokeOpen,
		func() string {
			if name := rm.revokeName.Get(); name != "" {
				return fmt.Sprintf("撤销「%s」的授权？", name)
			}
			return "撤销该设备的授权？"
		},
		"将立即断开该设备连接并撤销访问权限，之后需重新配对",
		"撤销授权",
		true,
		func() { a.revokeRemoteDevice(rm.revokeID) },
	)
}

func (a *App) remoteAddURLDialog() {
	rm := &a.settings.remote
	compactModal("remote-add-url", rm.addURLOpen, func(_ ui.Element) {
		ui.Text("添加自定义地址").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		ui.Text("适用于 frp 等端口转发场景，自动使用 wss:// 加密连接与本机证书指纹").Style(
			s.Width(340), s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
		)
		in := uiTextField("remote-add-url-input", rm.addURLText,
			"例如 frp.example.com:19527", func() bool {
				return rm.addURLErr.Get() != ""
			}).OnChange(func() {
			if peekSig(rm.addURLErr) != "" {
				setSig(rm.addURLErr, "")
			}
		}).OnSubmit(a.saveAddRemoteURL)
		in.Label("自定义地址").AutoFocus().Style(s.Width(340))
		ui.Show(func() bool { return rm.addURLErr.Get() != "" }, func() {
			ui.Text(rm.addURLErr).Style(
				s.Width(340), s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
			)
		})
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, a.closeAddRemoteURL)
			uiButton(btnPrimary, nil, "添加", false, a.saveAddRemoteURL)
		})
	})
}
