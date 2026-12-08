package gui

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	composerPad    = space1 + 2
	composerButton = controlHeightMD + 2
	thumbSize      = 56
	removeSize     = space5
	runBarHeight   = 18         // 运行状态一行的高度
	runTopGap      = space1 / 2 // 运行状态上方的留白（2 DIP）
	runBottomGap   = space1     // 运行状态下方的留白（4 DIP）
	runDotsSize    = iconXS
	composerInset  = composerPad + (composerButton-iconMD)/2
)

// composer 把单一上下文提示栏、计划卡片、排队面板、输入框卡片和底部状态栏组织在一起。
func (a *App) composer(c *ui.Context, t *ui.Theme, ch *chat) {
	ui.Column(c).Gap(space1 + 2).Children(func() {
		ui.Column(c.Key("composer-stack")).Children(func() {
			a.contextBanner(c, t, ch)
			a.planPanel(c, t, ch)
			a.promptQueuePanel(c, t, ch)
			card, input := a.composerInput(c, t, ch)
			a.completionMenu(c, t, ch, card, input)
		})
		a.statusRow(c, t, ch)
	})
}

func (a *App) contextBanner(c *ui.Context, t *ui.Theme, ch *chat) {
	switch {
	case ch.agentID != "" && ch.auth != nil:
		a.authBanner(c, t, ch)
	case ch.agentID != "" && (ch.reconnecting ||
		ch.agentStatus == protocol.AgentDisconnected || ch.agentStatus == protocol.AgentError):
		a.disconnectedBanner(c, t, ch)
	case ch.err != "" && !ch.needsReopen:
		ui.Row(c.Key("error-banner")).AlignItems(ui.Center).Gap(space2).
			Padding(space2, space3).Margin(0, 0, space2, 0).Radius(radiusMD).
			Background(bannerBg(t.Danger)).Border(1, t.Danger).Children(func() {
			ui.Text(c, ch.err).FontSize(captionSize).TextColor(t.Danger).
				Grow(1).MinWidth(0).Selectable()
			if ch.canRetryRun() {
				uiTextButton(c.Key("retry-run"), t, "重试", "重新发送本轮的首条用户消息",
					!ch.canSend() || ch.loadingRetry, func() { a.retryFailedRun(ch) })
			}
			iconButton(c.Key("dismiss-err"), t, closeIcon, "关闭错误提示", barButton, func() {
				ch.err = ""
			})
		})
	case ch.retry != "":
		ui.Row(c.Key("retry-banner")).AlignItems(ui.Center).Gap(space2).
			Padding(space2, space3).Margin(0, 0, space2, 0).Radius(radiusMD).
			Background(bannerBg(t.Warning)).Border(1, t.Warning).Children(func() {
			loading.Ring(c, loading.Options{Size: iconSM, Color: t.Warning}).Shrink(0)
			ui.Text(c, ch.retry).FontSize(captionSize).TextColor(t.Text).
				Grow(1).MinWidth(0)
		})
	}
}

func (a *App) authBanner(c *ui.Context, t *ui.Theme, ch *chat) {
	msg := ch.auth.Message
	if msg == "" {
		msg = "该外部 Agent 需要完成登录后才能继续"
	}
	busy := ch.authenticating || ch.reconnecting
	ui.Column(c.Key("auth-banner")).Gap(space2).
		Padding(space2, space3).Margin(0, 0, space2, 0).Radius(radiusMD).
		Background(bannerBg(t.Warning)).Border(1, t.Warning).Children(func() {
		ui.Text(c, msg).FontSize(captionSize).TextColor(t.Text).Selectable()
		if ch.authErr != "" {
			ui.Text(c, ch.authErr).FontSize(captionSize).TextColor(t.Danger).Selectable()
		}
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(space2).Children(func() {
			for i, m := range ch.auth.Methods {
				method := m
				if method.Kind == protocol.AuthMethodTerminal {
					uiButton(c.Key(fmt.Sprintf("auth-term-%d", i)), t, btnSecondary,
						terminalIcon, "打开终端登录", busy,
						func() { a.openAuthTerminal(ch, method) })
				} else {
					uiButton(c.Key(fmt.Sprintf("auth-method-%d", i)), t, btnSecondary, nil,
						method.Name, busy, func() { a.authenticateAgent(ch, method.ID) })
				}
			}
			uiTextButton(c.Key("auth-retry"), t, "重试", "重新检查鉴权状态", busy, func() {
				a.reconnectAgent(ch)
			})
		})
	})
}

func (a *App) disconnectedBanner(c *ui.Context, t *ui.Theme, ch *chat) {
	msg := ch.agentError
	if ch.reconnecting {
		msg = "正在重新连接外部 Agent…"
	} else if msg == "" {
		msg = "外部 Agent 进程已断开连接"
	}
	ui.Column(c.Key("disconnect-banner")).Gap(space2).
		Padding(space2, space3).Margin(0, 0, space2, 0).Radius(radiusMD).
		Background(bannerBg(t.Danger)).Border(1, t.Danger).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			ui.Text(c, msg).FontSize(captionSize).TextColor(t.Danger).
				Grow(1).MinWidth(0).Selectable()
			if ch.agentStderr != "" {
				label := "查看日志"
				if ch.agentStderrOpen {
					label = "收起日志"
				}
				uiTextButton(c.Key("toggle-stderr"), t, label, "查看进程错误输出", false, func() {
					ch.agentStderrOpen = !ch.agentStderrOpen
				})
			}
			uiButton(c.Key("reconnect-agent"), t, btnSecondary, rotateCCWIcon, "重新连接",
				ch.reconnecting, func() { a.reconnectAgent(ch) })
		})
		if ch.agentStderrOpen && ch.agentStderr != "" {
			ui.Scroll(c).MaxHeight(120).Children(func() {
				ui.Text(c, ch.agentStderr).Font(codeFont.Family).FontSize(codeSize).
					TextColor(t.TextMuted).Selectable()
			})
		}
	})
}

func (a *App) composerInput(c *ui.Context, t *ui.Theme, ch *chat) (ui.Element, ui.Element) {
	locked := ch.queueEditing != nil && ch.queueEditing.saving
	card := applyCardShadow(
		ui.Column(c.Key("composer-card")).Radius(radiusLG).Background(surfaceCanvas(t)),
		t,
	)
	border := borderDefault(t)
	var paths []string
	if !locked && !ch.loading {
		if files := card.DroppedFiles(); len(files) > 0 {
			paths = a.dropFiles(ch, files)
		}
		if card.FileDragOver() {
			border = t.Accent
		}
	}
	card.Border(1, border)
	var input ui.Element
	card.Children(func() {
		a.queueEditActions(c, t, ch)
		a.imageStrip(c, t, ch, locked)
		ui.Row(c.Key("composer-row")).Gap(space1 + 2).AlignItems(ui.Center).
			Padding(composerPad).Children(func() {
			a.imageButton(c, t, ch, locked)
			input = a.composerText(c, ch, locked)
			if len(paths) > 0 {
				insertFileMentions(ch, input, paths)
			}
			a.sendButton(c, t, ch)
		})
	})
	return card, input
}

func (a *App) composerText(c *ui.Context, ch *chat, locked bool) ui.Element {
	draftKey := "input-" + ch.key
	var input ui.Element
	if edit := ch.queueEditing; edit != nil {
		ui.TextAreaBase(c.Key(draftKey), &edit.original.input).Hidden(true)
		input = ui.TextAreaBase(c.Key(edit), &ch.input)
	} else {
		input = ui.TextAreaBase(c.Key(draftKey), &ch.input)
	}
	input.FocusRing(false).
		Placeholder(composerHint(ch)).Lines(1, 10).Grow(1).Padding(space1+1, 0).
		Disabled(ch.loading).ReadOnly(locked).
		OnPaste(func(text string) bool { return !locked && a.pasteImages(ch, text) }).
		OnTextKey(func(k ui.TextKey) bool { return a.composerKey(ch, k) })
	ch.menu.placeCaret(input)
	switch {
	case ch.focusInput && !ch.loading:
		input.Focus()
		ch.focusInput = false
	case !a.nav.keyNav && !a.sideFocused && !ch.panelOpen(termPanel):
		input.AutoFocus()
	}
	return input
}

func (a *App) composerKey(ch *chat, k ui.TextKey) bool {
	if a.completionKey(ch, k) {
		return true
	}
	if edit := ch.queueEditing; edit != nil {
		switch {
		case k.Key == ui.KeyEscape && k.Mods == 0:
			if !edit.saving && ch.preparing == 0 {
				ch.closeQueueEdit()
			}
			return true
		case k.Key == ui.KeyEnter && (k.Mods == 0 || k.Mods == ui.Cmd):
			a.saveQueueEdit(ch, k.Text())
			return true
		default:
			return false
		}
	}
	if k.Key != ui.KeyEnter || (k.Mods != 0 && k.Mods != ui.Cmd) {
		return false
	}
	nextTurn := false
	if ch.run.Running {
		inTurnOK := ch.agentID == "" || ch.caps.InTurnQueue
		nextTurn = ch.run.Kind == protocol.RunCompaction || !inTurnOK || k.Mods != ui.Cmd
	}
	if a.send(ch, k.Text(), nextTurn) {
		k.SetText("")
	}
	return true
}

func composerHint(ch *chat) string {
	switch {
	case ch.queueEditing != nil:
		return "编辑待发消息"
	case !ch.run.Running:
		return "/ 调用技能 · @ 引用文件 · 拖入图片或文件"
	case ch.run.Kind == protocol.RunCompaction || ch.agentID != "" && !ch.caps.InTurnQueue:
		return "Enter 下一轮发送"
	default:
		return "Enter 下一轮发送 · ⌘Enter 插入本轮"
	}
}

// drawRunStatus 在消息列表外保留固定高度，避免运行开始或结束时列表内容跳动。
// 时间每秒变一次，所以在下一个整秒再画一帧。
func (a *App) drawRunStatus(c *ui.Context, t *ui.Theme, ch *chat) {
	row := ui.Row(c.Key("run-status")).Height(runBarHeight).
		Margin(runTopGap, 0, runBottomGap, 0).
		AlignItems(ui.Center).Gap(space2).Padding(0, 0, 0, composerInset)
	if !ch.run.Running {
		return
	}
	d := time.Since(ch.run.Since)
	c.After(time.Second - d%time.Second)
	row.Children(func() {
		dots := loading.Options{Size: runDotsSize, Color: t.TextMuted}
		loading.Eclipse(c, dots).Label("运行中")
		ui.Text(c, runTime(d)).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
	})
}

func runTime(d time.Duration) string {
	switch s := int(d.Seconds()); {
	case s < 60:
		return fmt.Sprintf("%d 秒", s)
	case s < 3600:
		return fmt.Sprintf("%d 分 %02d 秒", s/60, s%60)
	default:
		return fmt.Sprintf("%d 小时 %02d 分", s/3600, s%3600/60)
	}
}

func (a *App) sendButton(c *ui.Context, t *ui.Theme, ch *chat) {
	if ch.queueEditing == nil && (!ch.run.Running || ch.hasDraft()) {
		label := "发送"
		nextTurn := ch.run.Running
		if ch.run.Running {
			label = "下一轮发送"
		}
		disabled := !ch.hasDraft() || !ch.canSend()
		composerAction(c.Key("send"), t, sendIcon, label, label, false, disabled, func() {
			if a.send(ch, ch.input, nextTurn) {
				ch.input = ""
			}
		})
	}
	if ch.run.Running {
		composerAction(c.Key("stop"), t, stopIcon, "停止当前轮", "停止当前轮 (⌘.)", true, false,
			func() { a.cancelTurn(ch) })
	}
}

func composerAction(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, label, tip string, danger, disabled bool,
	click func(),
) {
	btn := ui.ButtonBase(c).Size(composerButton, composerButton).Padding(0).
		Radius(composerButton / 2).
		AlignSelf(ui.End).Justify(ui.Center).AlignItems(ui.Center).
		Label(label).Tooltip(tip).Disabled(disabled)
	fg := t.AccentText
	if danger {
		switch {
		case btn.Pressed():
			btn.Background(fillDangerPressed(t))
		case btn.Hovered():
			btn.Background(fillDangerHover(t))
		default:
			btn.Background(fillDangerSubtle(t))
		}
		fg = t.Danger
	} else if disabled {
		btn.Background(fillSubtle(t))
		fg = t.TextMuted
	} else {
		switch {
		case btn.Pressed():
			btn.Background(t.AccentPressed)
		case btn.Hovered():
			btn.Background(t.AccentHover)
		default:
			btn.Background(t.Accent)
		}
	}
	if !disabled {
		btn.OnClick(click)
	}
	btn.Children(func() { ui.Icon(c, glyph).FontSize(iconMD).TextColor(fg) })
}

func (a *App) imageButton(c *ui.Context, t *ui.Theme, ch *chat, locked bool) {
	can := ch.acceptsImages()
	label := "添加图片"
	if !can {
		if ch.agentID != "" {
			label = "当前外部 Agent 不接受图片"
		} else {
			label = "当前模型不接受图片"
		}
	}
	btn := ui.ButtonBase(c).Size(composerButton, composerButton).Padding(0).
		Radius(composerButton / 2).AlignSelf(ui.End).Justify(ui.Center).AlignItems(ui.Center).
		Label("添加图片").Tooltip(label).Disabled(locked)
	if !can {
		btn.Opacity(disabledAlpha)
	} else if btn.Pressed() {
		btn.Background(fillPressed(t))
	} else if btn.Hovered() {
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() {
		if can {
			a.pickImages(ch)
		} else {
			a.toast = ch.noImagesHint()
		}
	})
	btn.Children(func() {
		ui.Icon(c, plusIcon).FontSize(iconMD).TextColor(t.TextMuted)
	})
}

func (a *App) imageStrip(c *ui.Context, t *ui.Theme, ch *chat, locked bool) {
	if len(ch.attachments) == 0 && ch.preparing == 0 {
		return
	}
	ui.Row(c).Wrap().Gap(space2).Padding(space2+2, space2+2, 0, composerInset).Children(func() {
		for _, f := range ch.attachments {
			a.thumbnail(c, t, ch, f, locked)
		}
		for range ch.preparing {
			ui.Row(c).Size(thumbSize, thumbSize).Justify(ui.Center).AlignItems(ui.Center).
				Radius(radiusMD).Background(fillSubtle(t)).Children(func() {
				loading.Ring(c, loading.Options{Size: iconMD})
			})
		}
	})
}

func (a *App) thumbnail(c *ui.Context, t *ui.Theme, ch *chat, f *attachment, locked bool) {
	tile := ui.Column(c.Key(f.id)).Size(thumbSize, thumbSize).Radius(radiusMD).
		Background(fillSubtle(t)).Tooltip(f.name)
	hovered := tile.Hovered()
	tile.Children(func() {
		if f.bitmap != nil {
			ui.Image(c, f.bitmap).Size(thumbSize, thumbSize).Fit(ui.Cover).Radius(radiusMD)
		}
		if locked {
			return
		}
		remove := ui.ButtonBase(c.Key("remove")).Absolute().Top(space1).Right(space1).
			Size(removeSize, removeSize).Padding(0).Radius(radiusMD).
			Justify(ui.Center).AlignItems(ui.Center).
			Background(onMediaOverlayBg()).Label("移除图片 " + f.name).Tooltip("移除图片")
		if !hovered && !remove.Focused() {
			remove.Opacity(0)
		}
		remove.OnClick(func() {
			ch.attachments = slices.DeleteFunc(ch.attachments, func(p *attachment) bool {
				return p == f
			})
		})
		remove.Children(func() {
			ui.Icon(c, closeIcon).FontSize(iconSM).TextColor(onMediaOverlayFg())
		})
	})
}
