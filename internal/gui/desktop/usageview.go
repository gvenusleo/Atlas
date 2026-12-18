package desktop

import (
	"cmp"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

var usageBtnStyle = s.Of(
	s.Width(controlHeightSM), s.Height(controlHeightSM),
	s.Radius(controlHeightSM/2), s.Justify(s.Center), s.Align(s.Center),
	s.Hover(s.Background(tokenFillHover)),
	s.Pressed(s.Background(tokenFillPressed)),
)

// contextUsageButton 绘制底栏右端的上下文占用圆环按钮，点击向上弹出上下文与订阅用量浮层。
func (a *App) contextUsageButton(ch *chat) {
	hasContext := func() bool {
		ch.stateRev.Get()
		return ch.usage.ContextWindow > 0
	}
	hasQuota := func() bool {
		ch.stateRev.Get()
		a.agentsRev.Get()
		return a.supportsQuota(ch)
	}
	show := func() bool { return hasContext() || hasQuota() }
	ui.Watch(show, func(v, _ bool) {
		if !v && ch.usageOpen.Peek() {
			ch.usageOpen.Set(false)
		}
	})
	ui.Show(show, func() {
		label := func() string {
			ch.stateRev.Get()
			if ch.usage.ContextWindow > 0 {
				return fmt.Sprintf("上下文已用 %.0f%%", kit.UsageRatio(ch.usage)*100)
			}
			return "上下文与用量详情"
		}
		btn := ui.ButtonBase().Key("usage-btn").Style(usageBtnStyle).
			Style(s.When(ch.usageOpen, selectedFillStyle)).
			Label(label).
			OnClick(func() {
				next := !ch.usageOpen.Peek()
				ch.usageOpen.Set(next)
				if next && a.supportsQuota(ch) {
					a.ensureAgentQuota(ch.agentID)
				}
			})
		btn.Children(func() {
			kit.UsageRing(iconMD, func() { ch.stateRev.Get() }, func() protocol.Usage {
				return ch.usage
			}, a.themeCfg)
		})
		ui.PopoverBase(btn, ch.usageOpen, func(panel ui.Element) {
			upwardPopupPanel(panel).Style(
				s.Width(usagePopoverW), s.Padding(space3), s.Gap(space3),
			).Children(func() {
				a.drawUsagePopover(ch, hasContext, hasQuota)
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: space2})
	})
}

func (a *App) supportsQuota(ch *chat) bool {
	if ch.agentID == "" {
		return false
	}
	if a.agentsLoaded {
		return a.agentSupportsQuota(ch.agentID)
	}
	return ch.caps.Quota
}

func (a *App) agentSupportsQuota(agentID string) bool {
	if agentID == "" {
		return false
	}
	ag, ok := a.agentInfo(agentID)
	return ok && ag.Capabilities.Quota
}

func (a *App) isQuotaPopoverVisible(agentID string) bool {
	return !a.showTasks && a.current != nil &&
		a.current.agentID == agentID && peekSig(a.current.usageOpen)
}

func (a *App) drawUsagePopover(ch *chat, hasContext, hasQuota func() bool) {
	ui.Show(hasContext, func() {
		kit.ContextUsageSection(
			func() { ch.stateRev.Get() },
			func() protocol.Usage { return ch.usage },
			a.peekScheme, a.themeCfg, uiSize, captionSize,
		)
	})
	ui.Show(func() bool { return hasContext() && hasQuota() }, func() {
		ui.Divider().Key("usage-sep")
	})
	ui.Show(hasQuota, func() {
		a.drawQuotaSection(ch.agentID)
	})
}

func (a *App) drawQuotaSection(agentID string) {
	kit.QuotaSection(kit.QuotaSectionOptions{
		Store:   a.quotas,
		AgentID: agentID,
		Title: func() string {
			a.agentsRev.Get()
			ag, _ := a.agentInfo(agentID)
			return cmp.Or(ag.Subscription, "订阅剩余额度")
		},
		ThemeCfg:        a.themeCfg,
		OnRefresh:       func() { a.loadAgentQuota(agentID, true) },
		HeaderFont:      uiSize,
		CaptionFont:     captionSize,
		SectionGap:      space2,
		GroupGap:        space3,
		ActionSlotSize:  actionButton,
		ActionIconSize:  iconXS,
		LoadingIconSize: iconSM,
		ScrollMaxHeight: quotaListMaxHeight,
		RenderRetry: func(onClick func()) {
			ui.Row().Style(s.Justify(s.End)).Children(func() {
				uiButton(btnSecondary, rotateCCWIcon, "重试", false, onClick)
			})
		},
	})
}

func (a *App) quotaFetcher() kit.QuotaFetcher {
	if a.service == nil || !a.canPost() {
		return nil
	}
	return a.service.GetAgentQuota
}

func (a *App) ensureAgentQuota(agentID string) {
	a.quotas.Ensure(agentID, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaPopoverVisible(agentID)
	})
}

func (a *App) onAgentReadyForQuota(agentID string) {
	if !a.agentSupportsQuota(agentID) {
		return
	}
	a.quotas.OnAgentReady(agentID, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaPopoverVisible(agentID)
	})
}

func (a *App) markAgentQuotaDirty(agentID string) {
	if !a.agentSupportsQuota(agentID) {
		return
	}
	a.quotas.MarkDirty(agentID, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaPopoverVisible(agentID)
	})
}

func (a *App) loadAgentQuota(agentID string, refresh bool) {
	a.quotas.Load(agentID, refresh, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaPopoverVisible(agentID)
	})
}
