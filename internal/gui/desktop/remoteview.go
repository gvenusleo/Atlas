package desktop

import (
	"fmt"
	"strconv"
	"strings"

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
	st := &a.settings
	statusMemo := ui.NewMemoFunc(func() ws.ServerStatus {
		_ = a.remoteRev.Get()
		return a.remoteStatus()
	}, nil)
	statusFn := statusMemo.Get
	showAdvanced := func() bool {
		return st.remoteOn.Get() || statusFn().Running
	}
	portErr := func() string {
		if !showAdvanced() {
			return ""
		}
		_, msg := parseRemotePort(st.remotePort.Get())
		return msg
	}

	a.remoteSwitchCard(statusFn)
	ui.Show(func() bool { return statusFn().Running }, func() {
		a.remotePairingCard(statusFn)
	})
	a.remoteDevicesCard(statusFn)
	ui.Show(showAdvanced, func() {
		a.remoteAdvancedCard(statusFn, portErr)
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
	st := &a.settings
	subtitle := func() string {
		_ = a.remoteRev.Get()
		srv := statusFn()
		if !srv.Running {
			if st.remoteOn.Get() {
				if a.remoteErr != "" {
					return "未启动，请展开高级设置检查端口"
				}
				return "正在启动远程连接…"
			}
			return "允许局域网内的手机连接并控制这台电脑上的 Atlas"
		}
		if srv.Clients == 0 {
			return "已开启，等待手机连接"
		}
		return fmt.Sprintf("已开启，当前已连接 %d 台设备", srv.Clients)
	}
	settingCard(func() {
		settingItemWith(func() {
			ui.Text("开启远程连接").Style(s.FontSize(uiSize))
			ui.Text(subtitle).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
		}, func() {
			ui.Switch(st.remoteOn, "").Key("settings-remote-on").Label("开启远程连接").
				OnChange(func() { a.setRemoteEnabled(st.remoteOn.Peek()) })
		})
	})
}

func (a *App) remoteAdvancedCard(statusFn func() ws.ServerStatus, portErr func() string) {
	st := &a.settings
	summary := func() string {
		_ = a.settingsRev.Get()
		return fmt.Sprintf("端口 %d", a.prefs.Remote.effectivePort())
	}
	portDirty := func() bool {
		_ = a.settingsRev.Get()
		port, msg := parseRemotePort(st.remotePort.Get())
		return msg == "" && port != a.prefs.Remote.effectivePort()
	}
	settingCollapsibleCard("settings-remote-advanced", st.remoteAdvanced,
		"高级设置", summary, func() {
			remoteAdvancedRow(func() {
				ui.Text("监听端口").Style(s.FontSize(uiSize))
				ui.Text("端口冲突时可修改，修改后需重新配对或重连").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				)
			}, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.NoShrink(true)).Children(func() {
					in := uiTextField("settings-remote-port", st.remotePort,
						strconv.Itoa(ws.DefaultPort), func() bool {
							return portErr() != ""
						})
					in.OnSubmit(a.applyRemotePort)
					in.Style(s.Width(remotePortFieldW))
					uiButton(btnSecondary, nil, "应用", func() bool { return !portDirty() },
						a.applyRemotePort)
				})
			})
			ui.Dynamic(func() {
				srv := statusFn()
				if !srv.Running {
					return
				}
				ui.Divider()
				a.remoteAddressRow(statusFn)
				if srv.Fingerprint != "" {
					ui.Divider()
					a.remoteFingerprintRow(statusFn)
				}
			})
		})
}

func remoteAdvancedRow(label, control func()) {
	ui.Row().Style(s.Align(s.Center), s.Gap(space4)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space1/2)).Children(label)
		control()
	})
}

func (a *App) remoteAddressRow(statusFn func() ws.ServerStatus) {
	primaryURL := func() string {
		if urls := statusFn().URLs; len(urls) > 0 {
			return urls[0]
		}
		return ""
	}
	remoteAdvancedRow(func() {
		ui.Text("连接地址").Style(s.FontSize(uiSize))
		ui.Text(primaryURL).Style(
			s.Font(a.codeFontFamily), s.FontSize(codeSize),
			s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		).Selectable().Tooltip(func() string {
			return strings.Join(statusFn().URLs, "\n")
		})
	}, func() {
		uiButton(btnSecondary, copyIcon, "复制",
			func() bool { return primaryURL() == "" },
			func() {
				if urls := a.remoteStatus().URLs; len(urls) > 0 {
					a.copyRemoteText(urls[0], "已复制连接地址")
				}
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

func (a *App) remotePairingCard(statusFn func() ws.ServerStatus) {
	if a.remoteAuth() == nil {
		return
	}
	ui.Dynamic(func() {
		st := statusFn()
		auth := a.remoteAuth()
		if auth == nil || len(st.URLs) == 0 {
			return
		}
		pairing, active := auth.ActivePairing()
		if !active {
			settingCard(func() {
				settingItem("设备配对", "生成 5 分钟有效的一次性配对二维码与配对码", func() {
					uiButton(btnPrimary, nil, "配对新设备", false, a.startRemotePairing)
				})
			})
			return
		}
		uri := ws.BuildPairingURI(st.URLs[0], st.Fingerprint, pairing.Code)
		code, _ := qr.Encode(uri, qr.M)
		settingCard(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(space4), s.Padding(space4)).Children(func() {
				if code != nil {
					drawPairingQR(code)
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space2)).Children(func() {
					ui.Text("手机扫码或粘贴配对码").Style(
						s.FontSize(uiSize), s.FontWeight(s.Semibold),
					)
					ui.Text(fmt.Sprintf(
						"一次性有效，将于 %s 过期，配对成功后自动作废",
						pairing.ExpiresAt.Local().Format("15:04:05"),
					)).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
					ui.Row().Style(s.Gap(space2), s.Wrap(true)).Children(func() {
						uiButton(btnSecondary, copyIcon, "复制配对码", false, func() {
							a.copyRemoteText(uri, "已复制配对码")
						})
						uiButton(btnSecondary, nil, "刷新配对码", false, a.startRemotePairing)
						uiButton(btnSecondary, nil, "关闭", false, a.cancelRemotePairing)
					})
				})
			})
		})
	})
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

func (a *App) remoteDevicesCard(statusFn func() ws.ServerStatus) {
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
		if len(devices) == 0 {
			settingCard(func() {
				settingItem("已配对设备", "暂无已配对设备，点击上方「配对新设备」添加手机", func() {})
			})
			return
		}
		rows := make([]func(), 0, len(devices))
		for _, dev := range devices {
			online := st.OnlineDevices[dev.ID] > 0
			rows = append(rows, func() {
				sub := "配对于 " + dev.CreatedAt.Local().Format("01-02 15:04")
				if online {
					sub = "在线 · " + sub
				} else if !dev.LastSeenAt.IsZero() {
					sub = "最近活跃 " + dev.LastSeenAt.Local().Format("01-02 15:04")
				}
				settingItem(dev.Name, sub, func() {
					uiButton(btnDangerGhost, nil, "撤销", false, func() {
						a.revokeRemoteDevice(dev.ID)
					})
				})
			})
		}
		settingCard(rows...)
	})
}
