package desktop

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/ws"
)

const remotePortFieldW = 96

func (a *App) remoteSettings() {
	st := &a.settings
	scopeLabels := [2]string{"仅本机", "局域网"}
	statusFn := func() ws.ServerStatus {
		_ = a.remoteRev.Get()
		return a.remoteStatus()
	}
	portErr := func() string {
		_, msg := parseRemotePort(st.remotePort.Get())
		return msg
	}
	portDirty := func() bool {
		_ = a.settingsRev.Get()
		port, msg := parseRemotePort(st.remotePort.Get())
		return msg == "" && port != a.prefs.Remote.effectivePort()
	}

	settingCard(
		func() {
			settingItem("开启远程访问", "未加密调试链路，仅限本机或可信局域网使用", func() {
				ui.Switch(st.remoteOn, "").Key("settings-remote-on").Label("开启远程访问").
					OnChange(func() { a.setRemoteEnabled(st.remoteOn.Peek()) })
			})
		},
		func() {
			settingItem("监听范围", "局域网模式会绑定全部网卡，便于手机直连", func() {
				segmented("settings-remote-scope", "监听范围", st.remoteScope, len(scopeLabels), 0,
					func() { a.setRemoteScope(st.remoteScope.Peek()) },
					func(i int) {
						ui.Text(scopeLabels[i]).Style(s.FontSize(uiSize), s.SingleLine(true))
					},
					func(i int) string { return scopeLabels[i] })
			})
		},
		func() {
			settingItem("监听端口", "", func() {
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
		},
	)

	ui.Show(func() bool { return statusFn().Running }, func() {
		a.remoteAddressCard(statusFn)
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

func (a *App) remoteAddressCard(statusFn func() ws.ServerStatus) {
	primaryURL := func() string {
		if urls := statusFn().URLs; len(urls) > 0 {
			return urls[0]
		}
		return ""
	}
	clientSummary := func() string {
		n := statusFn().Clients
		if n == 0 {
			return "等待连接"
		}
		return fmt.Sprintf("已连接 %d 台设备", n)
	}
	settingCard(func() {
		settingItemWith(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
				ui.Text("连接地址").Style(s.FontSize(uiSize))
				ui.Text(clientSummary).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				)
			})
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
						a.copyRemoteURL(urls[0])
					}
				})
		})
	})
}
