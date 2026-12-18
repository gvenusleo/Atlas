package mobile

import (
	"cmp"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const quotaFreshTTL = 60 * time.Second

type mobileQuotaState struct {
	groups      []protocol.QuotaGroup
	fetchedAt   time.Time
	loading     bool
	gen         uint64
	cachedGen   uint64
	inFlightGen uint64
	err         string
	seq         int
}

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
	st := a.quotas[agentID]
	if st != nil && len(st.groups) > 0 && st.cachedGen == st.gen &&
		time.Since(st.fetchedAt) < quotaFreshTTL {
		return
	}
	a.loadAgentQuota(agentID, false)
}

func (a *App) markAgentQuotaDirty(agentID string) {
	if agentID == "" {
		return
	}
	if st := a.quotas[agentID]; st != nil {
		st.gen++
	}
	if a.usageOpen.Peek() && a.current != nil && a.current.agentID == agentID &&
		a.supportsQuota(a.current) {
		a.loadAgentQuota(agentID, false)
	}
}

func (a *App) loadAgentQuota(agentID string, refresh bool) {
	cli := a.client
	if cli == nil || agentID == "" {
		return
	}
	if a.quotas == nil {
		a.quotas = make(map[string]*mobileQuotaState)
	}
	st := a.quotas[agentID]
	if st == nil {
		st = &mobileQuotaState{}
		a.quotas[agentID] = st
	}
	if st.loading && !refresh && st.inFlightGen == st.gen {
		return
	}
	if refresh {
		st.gen++
	}
	st.loading = true
	st.err = ""
	st.seq++
	st.inFlightGen = st.gen
	bump(a.quotaRev)

	seq, startGen, cgen := st.seq, st.gen, a.connGen
	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.GetAgentQuota(ctx, protocol.GetAgentQuotaRequest{
			AgentID: agentID,
			Refresh: refresh,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen {
				return
			}
			cur := a.quotas[agentID]
			if cur != st || cur.seq != seq {
				return
			}
			cur.loading = false
			if err != nil {
				cur.err = err.Error()
				bump(a.quotaRev)
				return
			}
			cur.groups = resp.Groups
			cur.fetchedAt = resp.FetchedAt
			cur.cachedGen = startGen
			cur.err = ""
			bump(a.quotaRev)
		})
	}()
}

// usageSheet 复用 kit 上下文分段条与图例，以移动端 Sheet 呈现与桌面浮层一致的用量与订阅额度。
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
				ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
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
							a.peekScheme,
							a.themeCfg,
							mUISize,
							mCaptionSize,
						)
					})
					ui.Show(func() bool { return hasCtx() && hasQuota() }, func() {
						ui.Divider()
					})
					ui.Show(hasQuota, func() {
						a.drawMobileQuotaSection(ch.agentID)
					})
				})
			})
		})
	})
}

func (a *App) drawMobileQuotaSection(agentID string) {
	c := ui.Current()
	tick := ui.NewSignal(0)
	ui.Effect(func() {
		a.quotaRev.Get()
		tick.Get()
		st := a.quotas[agentID]
		if st == nil || len(st.groups) == 0 {
			return
		}
		delay := kit.NextQuotaResetTick(st.groups, time.Now())
		if delay <= 0 {
			return
		}
		cancel := c.After(delay, func() { tick.Set(tick.Peek() + 1) })
		ui.OnCleanup(cancel)
	})

	titleFn := func() string {
		a.sessionsRev.Get()
		ag, _ := a.agentInfo(agentID)
		return cmp.Or(ag.Subscription, "订阅剩余额度")
	}

	ui.Column().Key("m-usage-quota").Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
			ui.Text(titleFn).Style(
				s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Dynamic(func() {
				a.quotaRev.Get()
				st := a.quotas[agentID]
				if st != nil && st.loading {
					loading.Ring(loading.Options{Size: mIconSM, Color: s.Palette.TextMuted})
					return
				}
				ui.ButtonBase().Label("刷新额度").OnClick(func() {
					a.loadAgentQuota(agentID, true)
				}).Style(
					s.Width(36), s.Height(36), s.Radius(kit.RadiusMD),
					s.Align(s.Center), s.Justify(s.Center),
					s.Hover(s.Background(kit.TokenFillHover)),
					s.Pressed(s.Background(kit.TokenFillPressed)),
				).Children(func() {
					ui.Icon(kit.RotateCCWIcon).Style(
						s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
					)
				})
			})
		})
		ui.Dynamic(func() {
			a.quotaRev.Get()
			st := a.quotas[agentID]
			switch {
			case st == nil || (st.loading && len(st.groups) == 0):
				ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
					loading.Ring(loading.Options{Size: mIconSM, Color: s.Palette.TextMuted})
					ui.Text("正在获取订阅额度…").Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					)
				})
			case !st.loading && st.err != "" && len(st.groups) == 0:
				ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
					ui.Text(st.err).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger))
					ui.Button("重试").OnClick(func() { a.loadAgentQuota(agentID, true) }).
						Style(s.Height(38), s.Padding(0, kit.Space4), s.FontSize(mUISize))
				})
			case len(st.groups) == 0:
				ui.Text("暂无可用的订阅额度信息").Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				)
			default:
				if st.err != "" {
					ui.Text("刷新失败："+st.err).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
					)
				}
				for i, g := range st.groups {
					a.drawMobileQuotaGroup(agentID, i, g, tick)
				}
			}
		})
	})
}

func (a *App) drawMobileQuotaGroup(
	agentID string, groupIdx int, g protocol.QuotaGroup, tick *ui.Signal[int],
) {
	ui.Column().Key("mq-grp-"+strconv.Itoa(groupIdx)).Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		if g.Name != "" {
			ui.Text(g.Name).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		}
		for j, b := range g.Buckets {
			rem := float32(min(max(b.RemainingFraction, 0), 1))
			ui.Column().Key(fmt.Sprintf("mq-b-%d-%d", groupIdx, j)).Style(s.Width(s.Fill), s.Gap(kit.Space1)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(kit.Space1+2)).Children(func() {
						ui.Text(b.Label).Style(
							s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
						)
						ui.Text(fmt.Sprintf("%.0f%%", math.Round(float64(rem)*100))).Style(
							s.FontSize(mCaptionSize), s.SingleLine(true),
						)
					})
					resetText := func() string {
						tick.Get()
						return kit.FormatQuotaReset(b.ResetAt, rem, time.Now())
					}
					ui.Show(func() bool { return resetText() != "" }, func() {
						ui.Text(resetText).Style(
							s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
						)
					})
				})
				kit.QuotaProgressBar(func() { a.quotaRev.Get() }, func() float32 {
					if st := a.quotas[agentID]; st != nil && groupIdx < len(st.groups) &&
						j < len(st.groups[groupIdx].Buckets) {
						return float32(st.groups[groupIdx].Buckets[j].RemainingFraction)
					}
					return 0
				}, a.themeCfg)
			})
		}
	})
}
