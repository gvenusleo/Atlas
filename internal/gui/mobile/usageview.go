package mobile

import (
	"cmp"
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) agentInfo(id string) (protocol.AgentInfo, bool) {
	for _, ag := range a.agents {
		if ag.ID == id {
			return ag, true
		}
	}
	return protocol.AgentInfo{}, false
}

func (a *App) supportsQuota(ch *chatSession) bool {
	if ch == nil || ch.agentID == "" {
		return false
	}
	if ag, ok := a.agentInfo(ch.agentID); ok {
		return ag.Capabilities.Quota
	}
	return ch.caps.Quota
}

func (a *App) isQuotaVisible(agentID string) bool {
	return a.usageOpen.Peek() && a.current != nil &&
		a.current.agentID == agentID && a.supportsQuota(a.current)
}

func (a *App) quotaFetcher() kit.QuotaFetcher {
	cli := a.client
	if cli == nil {
		return nil
	}
	return func(_ context.Context, req protocol.GetAgentQuotaRequest) (
		protocol.GetAgentQuotaResponse, error,
	) {
		ctx, cancel := withTimeout()
		defer cancel()
		return cli.GetAgentQuota(ctx, req)
	}
}

func (a *App) openUsageSheet(ch *chatSession) {
	if ch == nil {
		return
	}
	a.usageOpen.Set(true)
	if a.supportsQuota(ch) {
		a.ensureAgentQuota(ch.agentID)
	}
}

func (a *App) ensureAgentQuota(agentID string) {
	a.quotas.Ensure(agentID, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaVisible(agentID)
	})
}

func (a *App) onAgentReadyForQuota(agentID string) {
	ag, ok := a.agentInfo(agentID)
	if !ok || !ag.Capabilities.Quota {
		return
	}
	a.quotas.OnAgentReady(agentID, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaVisible(agentID)
	})
}

func (a *App) markAgentQuotaDirty(agentID string) {
	a.quotas.MarkDirty(agentID, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaVisible(agentID)
	})
}

func (a *App) loadAgentQuota(agentID string, refresh bool) {
	a.quotas.Load(agentID, refresh, a.quotaFetcher(), a.post, func() bool {
		return a.isQuotaVisible(agentID)
	})
}

// usageSheet 复用 kit 上下文分段条、图例与订阅额度区块，以移动端 Sheet 呈现。
func (a *App) usageSheet() {
	uimobile.Sheet(a.usageOpen, uimobile.SheetOptions{
		Detents: []float32{0.52, 0.82},
		Label:   "上下文与用量",
	}, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space4, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space4),
			).Children(func() {
				ui.Text("上下文与用量").Style(
					s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
				)
				ui.DynamicOn(a.currentSig.Get, a.usageSheetContent)
			})
		})
	})
}

func (a *App) usageSheetContent(ch *chatSession) {
	if ch == nil {
		return
	}
	hasCtx := func() bool {
		ch.rev.Get()
		return ch.usage.ContextWindow > 0
	}
	hasQuota := func() bool {
		ch.rev.Get()
		a.sessionsRev.Get()
		return a.supportsQuota(ch)
	}
	ui.Show(hasCtx, func() {
		kit.ContextUsageSection(
			func() { ch.rev.Get() },
			func() protocol.Usage { return ch.usage },
			a.peekScheme, a.themeCfg, mUISize, mCaptionSize,
		)
	})
	ui.Show(func() bool { return hasCtx() && hasQuota() }, func() {
		ui.Divider()
	})
	ui.Show(hasQuota, func() {
		a.drawMobileQuotaSection(ch.agentID)
	})
}

func (a *App) drawMobileQuotaSection(agentID string) {
	kit.QuotaSection(kit.QuotaSectionOptions{
		Store:   a.quotas,
		AgentID: agentID,
		Title: func() string {
			a.sessionsRev.Get()
			ag, _ := a.agentInfo(agentID)
			return cmp.Or(ag.Subscription, "订阅剩余额度")
		},
		ThemeCfg:        a.themeCfg,
		OnRefresh:       func() { a.loadAgentQuota(agentID, true) },
		HeaderFont:      mUISize,
		CaptionFont:     mCaptionSize,
		SectionGap:      kit.Space3,
		GroupGap:        kit.Space3,
		ActionSlotSize:  mCompactBtnH,
		ActionIconSize:  mIconSM,
		LoadingIconSize: mIconSM,
		RenderRetry: func(onClick func()) {
			ui.Button("重试").OnClick(onClick).
				Style(s.Height(mInputHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize))
		},
	})
}
