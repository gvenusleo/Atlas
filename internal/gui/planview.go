package gui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	planScrollHeight = 180
	planIconSlotH    = 18
)

var planTriggerStyle = s.Of(
	s.Align(s.Center), s.Gap(space2), s.Padding(space2, space3),
	s.Hover(s.Background(tokenFillHover)),
)

// planPanel 在输入卡上方以可折叠卡片展示 Agent 推送的活跃计划（支持清单与 Markdown）。
func (a *App) planPanel(ch *chat) {
	plansMemo := ui.NewMemoFunc(func() []protocol.PlanState {
		ch.stateRev.Get()
		return ch.plans
	}, equalPlans)
	hasPlans := func() bool {
		return len(plansMemo.Get()) > 0
	}
	ui.Show(hasPlans, func() {
		summary := func() string {
			return summarizePlans(plansMemo.Get())
		}

		ui.Column().Key("plan-panel").Style(
			s.Margin(0, 0, space2, 0), s.Radius(radiusMD),
			s.Background(tokenFillSubtle), s.BorderWidth(1),
			s.BorderColor(tokenBorderSubtle), s.Overflow(s.Clip),
		).Children(func() {
			p := ui.CollapsibleBase(ch.planOpen)
			p.Trigger.Style(planTriggerStyle).Label(summary).Children(func() {
				ui.Icon(listIcon).Style(
					s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				)
				ui.Text(summary).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Text),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				ui.Icon(chevronIcon).Style(
					s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted),
					s.NoShrink(true), chevronAnimAttr,
					s.Rotate(func() float32 {
						if ch.planOpen.Get() {
							return 90
						}
						return 0
					}),
				)
			})
			p.Panel(func(panel ui.Element) {
				panel.Style(collapsiblePanelAttr)
				ui.ScrollView().Style(s.MaxHeight(planScrollHeight)).Children(func() {
					ui.Column().Style(
						s.Padding(0, space3, space2+2, space3), s.Gap(space2),
					).Children(func() {
						ui.Dynamic(func() {
							for i, pl := range plansMemo.Get() {
								key := cmp.Or(pl.ID, "plan-"+strconv.Itoa(i))
								if i > 0 {
									ui.Divider().Key("div-" + key)
								}
								ui.Column().Key(key).Style(s.Gap(space1)).Children(func() {
									a.drawPlanState(ch, pl)
								})
							}
						})
					})
				})
			})
		})
	})
}

func equalPlans(a, b []protocol.PlanState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Title != b[i].Title ||
			a[i].Markdown != b[i].Markdown || !slices.Equal(a[i].Entries, b[i].Entries) {
			return false
		}
	}
	return true
}

func (a *App) drawPlanState(ch *chat, pl protocol.PlanState) {
	if pl.Title != "" {
		ui.Text(pl.Title).Style(
			s.FontSize(captionSize), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted),
		)
	}
	if pl.Markdown != "" {
		var view *markdown.ViewElement
		opts := a.makeMarkdownOptions(&a.mdNote, &ch.mdImages, ch.planAnchorSig, ch.cwd,
			&ch.planMermaid, nil, nil, func() *markdown.ViewElement { return view })
		view = markdown.View(pl.Markdown, opts)
		return
	}
	ui.Column().Style(s.Gap(space1)).Children(func() {
		for i, e := range pl.Entries {
			ui.Row().Key(i).Style(s.Align(s.Start), s.Gap(space2)).Children(func() {
				ui.Row().Style(
					s.Width(iconSM), s.Height(planIconSlotH),
					s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
				).Children(func() {
					switch e.Status {
					case protocol.PlanCompleted:
						ui.Icon(checkIcon).Style(s.FontSize(iconXS), s.TextColor(s.Palette.Success))
					case protocol.PlanInProgress:
						ui.DynamicOn(a.themeCfg.Get, func(themeConfig) {
							loading.Ring(loading.Options{
								Size:  iconXS,
								Color: s.LightDark(activeScheme.light.accentFg, activeScheme.dark.accentFg),
							})
						})
					default:
						ui.Icon(circleIcon).Style(s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted))
					}
				})
				color := s.Palette.Text
				if e.Status == protocol.PlanCompleted {
					color = s.Palette.TextMuted
				}
				ui.Text(e.Content).Style(
					s.FontSize(captionSize), s.TextColor(color), s.Grow(1), s.MinWidth(0),
				)
			})
		}
	})
}

func summarizePlans(plans []protocol.PlanState) string {
	var total, done int
	var current string
	for _, pl := range plans {
		for _, e := range pl.Entries {
			total++
			if e.Status == protocol.PlanCompleted {
				done++
			} else if current == "" && e.Status == protocol.PlanInProgress {
				current = e.Content
			}
		}
	}
	if total > 0 {
		base := fmt.Sprintf("计划 · %d/%d 已完成", done, total)
		if current != "" {
			return base + " · " + truncate(current, 42)
		}
		return base
	}
	for _, pl := range plans {
		if pl.Title != "" {
			return "计划 · " + pl.Title
		}
		if line, _, _ := strings.Cut(strings.TrimSpace(pl.Markdown), "\n"); line != "" {
			return "计划 · " + truncate(strings.TrimLeft(line, "# "), 42)
		}
	}
	return "计划"
}
