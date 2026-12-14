package gui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	composerPad    = space1 + 2
	composerButton = controlHeightMD + 2
	thumbSize      = 56
	removeSize     = space5
	composerInset  = composerPad + (composerButton-iconMD)/2
)

var (
	composerActionBaseStyle = s.Of(
		s.Width(composerButton), s.Height(composerButton), s.Padding(0),
		s.Radius(composerButton/2), s.AlignSelf(s.End),
		s.Justify(s.Center), s.Align(s.Center),
	)
	composerSendStyle = s.Of(
		composerActionBaseStyle,
		s.Background(s.Palette.Accent),
		s.Hover(s.Background(s.Palette.AccentHover)),
		s.Pressed(s.Background(s.Palette.AccentPressed)),
	)
	composerSendDisabledStyle = s.Of(
		composerActionBaseStyle,
		s.Background(tokenFillSubtle),
	)
	composerStopStyle = s.Of(
		composerActionBaseStyle,
		s.Background(tokenFillDangerSubtle),
		s.Hover(s.Background(tokenFillDangerHover)),
		s.Pressed(s.Background(tokenFillDangerPressed)),
	)
	composerImageBtnStyle = s.Of(
		composerActionBaseStyle,
	)
	composerImageBtnEnabledStyle = s.Of(
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	thumbRemoveBtnStyle = s.Of(
		s.Position(s.Absolute), s.Top(space1), s.Right(space1),
		s.Width(removeSize), s.Height(removeSize), s.Padding(0),
		s.Radius(radiusMD), s.Justify(s.Center), s.Align(s.Center),
		s.Background(onMediaOverlayBg()),
		s.Opacity(0),
		s.GroupHover(s.Opacity(1)),
		s.GroupFocusWithin(s.Opacity(1)),
	)
)

// composer 把单一上下文提示栏、计划卡片、排队面板、输入框卡片和底部状态栏组织在一起。
func (a *App) composer(ch *chat) {
	ui.Column().Style(s.Gap(space1 + 2)).Children(func() {
		ui.Column().Key("composer-stack").Children(func() {
			a.contextBanner(ch)
			a.planPanel(ch)
			a.promptQueuePanel(ch)
			card := a.composerInput(ch)
			a.completionMenu(ch, card)
		})
		a.statusRow(ch)
	})
}

type bannerKind uint8

const (
	bannerNone bannerKind = iota
	bannerAuth
	bannerDisconnected
	bannerError
	bannerRetry
)

func (a *App) contextBanner(ch *chat) {
	kindFn := func() bannerKind {
		ch.stateRev.Get()
		switch {
		case ch.agentID != "" && ch.auth != nil:
			return bannerAuth
		case ch.agentID != "" && (ch.reconnecting ||
			ch.agentStatus == protocol.AgentDisconnected || ch.agentStatus == protocol.AgentError):
			return bannerDisconnected
		case ch.err != "" && !ch.needsReopen:
			return bannerError
		case ch.retry != "":
			return bannerRetry
		default:
			return bannerNone
		}
	}
	ui.DynamicOn(kindFn, func(k bannerKind) {
		switch k {
		case bannerAuth:
			ui.Dynamic(func() {
				ch.stateRev.Get()
				if ch.auth != nil {
					a.authBanner(ch)
				}
			})
		case bannerDisconnected:
			ui.Dynamic(func() {
				ch.stateRev.Get()
				a.disconnectedBanner(ch)
			})
		case bannerError:
			ui.Row().Key("error-banner").Style(
				s.Align(s.Center), s.Gap(space2), s.Padding(space2, space3),
				s.Margin(0, 0, space2, 0), s.Radius(radiusMD),
				s.Background(bannerBg(s.Palette.Danger)),
				s.BorderWidth(1), s.BorderColor(s.Palette.Danger),
			).Children(func() {
				ui.Text(func() string {
					ch.stateRev.Get()
					return ch.err
				}).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
					s.Grow(1), s.MinWidth(0),
				).Selectable()
				ui.Show(func() bool {
					ch.stateRev.Get()
					return ch.canRetryRun()
				}, func() {
					uiTextButton("重试", "重新发送本轮的首条用户消息", func() bool {
						ch.stateRev.Get()
						return !ch.canSend() || ch.loadingRetry
					}, func() { a.retryFailedRun(ch) })
				})
				iconButton(closeIcon, "关闭错误提示", barButton, func() {
					ch.err = ""
					ch.bump()
				})
			})
		case bannerRetry:
			ui.Row().Key("retry-banner").Style(
				s.Align(s.Center), s.Gap(space2), s.Padding(space2, space3),
				s.Margin(0, 0, space2, 0), s.Radius(radiusMD),
				s.Background(bannerBg(s.Palette.Warning)),
				s.BorderWidth(1), s.BorderColor(s.Palette.Warning),
			).Children(func() {
				loading.Ring(loading.Options{Size: iconSM, Color: s.Palette.Warning}).
					Style(s.NoShrink(true))
				ui.Text(func() string {
					ch.stateRev.Get()
					return ch.retry
				}).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Text),
					s.Grow(1), s.MinWidth(0),
				)
			})
		}
	})
}

func (a *App) authBanner(ch *chat) {
	msg := ch.auth.Message
	if msg == "" {
		msg = "该外部 Agent 需要完成登录后才能继续"
	}
	busy := ch.authenticating || ch.reconnecting
	ui.Column().Key("auth-banner").Style(
		s.Gap(space2), s.Padding(space2, space3), s.Margin(0, 0, space2, 0),
		s.Radius(radiusMD), s.Background(bannerBg(s.Palette.Warning)),
		s.BorderWidth(1), s.BorderColor(s.Palette.Warning),
	).Children(func() {
		ui.Text(msg).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Text)).Selectable()
		if ch.authErr != "" {
			ui.Text(ch.authErr).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger)).Selectable()
		}
		ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(space2)).Children(func() {
			for _, m := range ch.auth.Methods {
				method := m
				if method.Kind == protocol.AuthMethodTerminal {
					uiButton(btnSecondary, terminalIcon, "打开终端登录", busy,
						func() { a.openAuthTerminal(ch, method) })
				} else {
					uiButton(btnSecondary, nil, method.Name, busy,
						func() { a.authenticateAgent(ch, method.ID) })
				}
			}
			uiTextButton("重试", "重新检查鉴权状态", busy, func() {
				a.reconnectAgent(ch)
			})
		})
	})
}

func (a *App) disconnectedBanner(ch *chat) {
	msg := ch.agentError
	if ch.reconnecting {
		msg = "正在重新连接外部 Agent…"
	} else if msg == "" {
		msg = "外部 Agent 进程已断开连接"
	}
	ui.Column().Key("disconnect-banner").Style(
		s.Gap(space2), s.Padding(space2, space3), s.Margin(0, 0, space2, 0),
		s.Radius(radiusMD), s.Background(bannerBg(s.Palette.Danger)),
		s.BorderWidth(1), s.BorderColor(s.Palette.Danger),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			ui.Text(msg).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
				s.Grow(1), s.MinWidth(0),
			).Selectable()
			if ch.agentStderr != "" {
				label := "查看日志"
				if ch.agentStderrOpen {
					label = "收起日志"
				}
				uiTextButton(label, "查看进程错误输出", false, func() {
					ch.agentStderrOpen = !ch.agentStderrOpen
					ch.bump()
				})
			}
			uiButton(btnSecondary, rotateCCWIcon, "重新连接",
				ch.reconnecting, func() { a.reconnectAgent(ch) })
		})
		if ch.agentStderrOpen && ch.agentStderr != "" {
			ui.ScrollView().Style(s.MaxHeight(120)).Children(func() {
				ui.Text(ch.agentStderr).Style(
					s.Font(func() string { return codeFont.Family }),
					s.FontSize(codeSize), s.TextColor(s.Palette.TextMuted),
				).Selectable()
			})
		}
	})
}

func composerDropHint(files []string) string {
	if len(files) == 0 {
		return "松开以添加文件"
	}
	var imgs, refs int
	for _, p := range files {
		if isImageFile(p) {
			imgs++
		} else {
			refs++
		}
	}
	switch {
	case imgs > 0 && refs > 0:
		return fmt.Sprintf("松开以添加 %d 张图片并引用 %d 个文件", imgs, refs)
	case imgs > 1:
		return fmt.Sprintf("松开以添加 %d 张图片", imgs)
	case imgs == 1:
		return "松开以添加图片"
	case refs > 1:
		return fmt.Sprintf("松开以引用 %d 个文件", refs)
	default:
		return "松开以引用文件"
	}
}

func (a *App) composerInput(ch *chat) ui.Element {
	dragHint := ui.NewSignal("")
	lockedFn := func() bool {
		ch.stateRev.Get()
		return ch.queueEditing != nil && ch.queueEditing.saving
	}
	editingFn := func() bool {
		ch.stateRev.Get()
		return ch.queueEditing != nil
	}
	dropOpts := transfer.DropOptions{
		Formats:    []transfer.Format{transfer.FileList},
		Operations: transfer.Copy | transfer.Move,
	}
	card := ui.Column().Key("composer-card").Style(
		s.Radius(radiusLG), s.Background(s.Palette.Background),
		s.BorderWidth(1), cardShadowAttr,
		s.BorderColor(func() s.Color {
			if dragHint.Get() != "" && !lockedFn() && !ch.loading {
				return s.Palette.Accent
			}
			return s.Palette.Border
		}),
	).OnDataDragOver(func(offer transfer.Offer, over bool) {
		if !over || ch.loading || (ch.queueEditing != nil && ch.queueEditing.saving) {
			dragHint.Set("")
			return
		}
		dragHint.Set(composerDropHint(offer.Files))
	}).OnDataDrop(dropOpts, func(drop transfer.Drop) {
		dragHint.Set("")
		if ch.loading || (ch.queueEditing != nil && ch.queueEditing.saving) {
			return
		}
		files, err := drop.Data.Files()
		if err != nil || len(files) == 0 {
			return
		}
		if paths := a.dropFiles(ch, files); len(paths) > 0 && ch.composerEl != nil {
			insertFileMentions(ch, ch.composerEl, paths)
		}
	})
	card.Children(func() {
		a.queueEditActions(ch)
		a.imageStrip(ch, lockedFn)
		ui.Row().Key("composer-row").Style(
			s.Gap(space1+2), s.Align(s.Center), s.Padding(composerPad),
		).Children(func() {
			a.imageButton(ch, lockedFn)
			// 草稿与待发编辑使用独立的 TextArea 实例，隔离两者的撤销栈。
			ui.DynamicOn(editingFn, func(isEdit bool) {
				a.composerText(ch, isEdit, lockedFn, dragHint)
			})
			a.sendButton(ch)
		})
	})
	return card
}

func (a *App) composerText(
	ch *chat, isEdit bool, lockedFn func() bool, dragHint *ui.Signal[string],
) *ui.TextAreaElement {
	input := ui.TextAreaBase(ch.inputSig).
		Placeholder(func() string {
			if h := dragHint.Get(); h != "" && !lockedFn() && !ch.loading {
				return h
			}
			ch.stateRev.Get()
			ch.runSig.Get()
			return composerHint(ch)
		}).
		Lines(1, 10).
		ReadOnly(lockedFn).
		OnPaste(func(text string) bool {
			return !(ch.queueEditing != nil && ch.queueEditing.saving) && a.pasteImages(ch, text)
		}).
		OnTextKey(func(k ui.TextKey) bool { return a.composerKey(ch, k) }).
		OnChange(func() {
			ch.input = ch.inputSig.Peek()
			bump(ch.menu.rev)
		})
	ch.composerEl = input
	ui.OnCleanup(func() {
		if ch.composerEl == input {
			ch.composerEl = nil
		}
	})
	key := "input-" + ch.key
	if isEdit {
		key = "queue-edit-" + ch.key
	}
	input.Key(key).FocusRing(false).
		Style(s.Grow(1), s.Padding(space1+1, 0)).
		Disabled(func() bool {
			ch.stateRev.Get()
			return ch.loading
		}).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress || ev.Kind == ui.PointerRelease {
				bump(ch.menu.rev)
			}
		}).
		OnKey(func(_ ui.KeyEvent) bool {
			bump(ch.menu.rev)
			return false
		})
	if !a.sidebarKeyNav() && !a.inspectorFocused() && !ch.panelOpen(termPanel) && !ch.loading {
		input.AutoFocus()
	}
	ui.Watch(func() bool {
		ch.stateRev.Get()
		return a.currentSig.Get() == ch && !a.showTasksSig.Get() && !ch.loading
	}, func(active, prev bool) {
		if active && !prev && !a.sidebarKeyNav() && !a.inspectorFocused() &&
			!ch.panelOpen(termPanel) {
			input.Focus()
		}
	})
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
		ch.setInput("")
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

func (a *App) sendButton(ch *chat) {
	showSend := func() bool {
		ch.stateRev.Get()
		ch.inputSig.Get()
		running := ch.runSig.Get().Running
		return ch.queueEditing == nil && (!running || ch.hasDraft())
	}
	ui.Show(showSend, func() {
		label := func() string {
			if ch.runSig.Get().Running {
				return "下一轮发送"
			}
			return "发送"
		}
		disabled := func() bool {
			ch.stateRev.Get()
			ch.inputSig.Get()
			ch.runSig.Get()
			return !ch.hasDraft() || !ch.canSend()
		}
		ui.ButtonBase().Key("send-btn").
			Style(s.Dynamic(func() s.Attr {
				if disabled() {
					return composerSendDisabledStyle
				}
				return composerSendStyle
			})).
			Label(label).Tooltip(label).Disabled(disabled).
			OnClick(func() {
				if disabled() {
					return
				}
				if a.send(ch, ch.inputText(), ch.run.Running) {
					ch.setInput("")
				}
			}).Children(func() {
			ui.Icon(sendIcon).Style(s.FontSize(iconMD), s.TextColor(func() s.Color {
				if disabled() {
					return s.Palette.TextMuted
				}
				return s.Palette.AccentText
			}))
		})
	})
	ui.Show(func() bool { return ch.runSig.Get().Running }, func() {
		ui.ButtonBase().Key("stop-btn").Style(composerStopStyle).
			Label("停止当前轮").Tooltip("停止当前轮 (⌘.)").
			OnClick(func() { a.cancelTurn(ch) }).Children(func() {
			ui.Icon(stopIcon).Style(s.FontSize(iconMD), s.TextColor(s.Palette.Danger))
		})
	})
}

func (a *App) imageButton(ch *chat, lockedFn func() bool) {
	canFn := func() bool {
		ch.stateRev.Get()
		return ch.acceptsImages()
	}
	tipFn := func() string {
		if canFn() {
			return "添加图片"
		}
		if ch.agentID != "" {
			return "当前外部 Agent 不接受图片"
		}
		return "当前模型不接受图片"
	}
	ui.ButtonBase().Key("add-image-btn").
		Style(composerImageBtnStyle, s.Dynamic(func() s.Attr {
			if !canFn() {
				return s.Opacity(disabledAlpha)
			}
			return composerImageBtnEnabledStyle
		})).
		Label("添加图片").Tooltip(tipFn).Disabled(lockedFn).
		OnClick(func() {
			if ch.acceptsImages() {
				a.pickImages(ch)
			} else {
				a.showToast(ch.noImagesHint())
			}
		}).Children(func() {
		ui.Icon(plusIcon).Style(s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *App) imageStrip(ch *chat, lockedFn func() bool) {
	type stripState struct {
		attachments []*attachment
		preparing   int
		locked      bool
	}
	stateMemo := ui.NewMemoFunc(func() stripState {
		ch.stateRev.Get()
		return stripState{
			attachments: slices.Clone(ch.attachments),
			preparing:   ch.preparing,
			locked:      lockedFn(),
		}
	}, func(a, b stripState) bool {
		return a.preparing == b.preparing && a.locked == b.locked &&
			slices.Equal(a.attachments, b.attachments)
	})
	hasImages := func() bool {
		st := stateMemo.Get()
		return len(st.attachments) > 0 || st.preparing > 0
	}
	ui.Show(hasImages, func() {
		ui.Row().Style(
			s.Wrap(true), s.Gap(space2), s.Padding(space2+2, space2+2, 0, composerInset),
		).Children(func() {
			ui.Dynamic(func() {
				st := stateMemo.Get()
				for _, f := range st.attachments {
					a.thumbnail(ch, f, st.locked)
				}
				for i := range st.preparing {
					ui.Row().Key(i).Style(
						s.Width(thumbSize), s.Height(thumbSize),
						s.Justify(s.Center), s.Align(s.Center),
						s.Radius(radiusMD), s.Background(tokenFillSubtle),
					).Children(func() {
						loading.Ring(loading.Options{Size: iconMD})
					})
				}
			})
		})
	})
}

func (a *App) thumbnail(ch *chat, f *attachment, locked bool) {
	ui.Column().Key(f.id).Group().Style(
		s.Width(thumbSize), s.Height(thumbSize), s.Radius(radiusMD), s.Background(tokenFillSubtle),
	).Tooltip(f.name).Children(func() {
		if f.bitmap != nil {
			ui.Image(f.bitmap).Fit(ui.Cover).Style(
				s.Width(thumbSize), s.Height(thumbSize), s.Radius(radiusMD),
			)
		}
		if locked {
			return
		}
		ui.ButtonBase().Key("remove").Style(thumbRemoveBtnStyle).
			Label("移除图片 " + f.name).Tooltip("移除图片").
			OnClick(func() {
				ch.attachments = slices.DeleteFunc(ch.attachments, func(p *attachment) bool {
					return p == f
				})
				ch.bump()
			}).Children(func() {
			ui.Icon(closeIcon).Style(s.FontSize(iconSM), s.TextColor(onMediaOverlayFg()))
		})
	})
}
