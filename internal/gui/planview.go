package gui

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	planScrollHeight = 180
	planIconSlotH    = 18
)

// planPanel 在输入卡上方以可折叠卡片展示 Agent 推送的活跃计划（支持清单与 Markdown）。
func (a *App) planPanel(c *ui.Context, t *ui.Theme, ch *chat) {
	if len(ch.plans) == 0 {
		return
	}
	summary := summarizePlans(ch.plans)
	ui.Column(c.Key("plan-panel")).Margin(0, 0, space2, 0).Radius(radiusMD).
		Background(fillSubtle(t)).Border(1, borderSubtle(t)).Clip().Children(func() {
		p := ui.CollapsibleBase(c.Key("plan-collapse"), &ch.planOpen)
		tr := p.Trigger.AlignItems(ui.Center).Gap(space2).Padding(space2, space3).Label(summary)
		if tr.Hovered() {
			tr.Background(fillHover(t))
		}
		tr.Children(func() {
			ui.Icon(c, listIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
			ui.Text(c, summary).FontSize(captionSize).TextColor(t.Text).
				SingleLine().Grow(1).MinWidth(0)
			ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).
				Rotate(90 * p.Progress()).Shrink(0)
		})
		p.Panel(func() {
			ui.Scroll(c).MaxHeight(planScrollHeight).Children(func() {
				ui.Column(c).Padding(0, space3, space2+2).Gap(space2).Children(func() {
					for i, pl := range ch.plans {
						key := cmp.Or(pl.ID, "plan-"+strconv.Itoa(i))
						if i > 0 {
							ui.Divider(c.Key("div-" + key))
						}
						ui.Column(c.Key(key)).Gap(space1).Children(func() {
							a.drawPlanState(c, t, ch, pl)
						})
					}
				})
			})
		})
	})
}

func (a *App) drawPlanState(c *ui.Context, t *ui.Theme, ch *chat, pl protocol.PlanState) {
	if pl.Title != "" {
		ui.Text(c, pl.Title).FontSize(captionSize).Bold().TextColor(t.TextMuted)
	}
	if pl.Markdown != "" {
		o := &a.mdNote
		a.useMarkdown(o, &ch.mdImages, &ch.planAnchor, ch.cwd, &ch.planMermaid, nil)
		markdown.View(c, pl.Markdown, o)
		return
	}
	ui.Column(c).Gap(space1).Children(func() {
		for i, e := range pl.Entries {
			ui.Row(c.Key(i)).AlignItems(ui.Start).Gap(space2).Children(func() {
				slot := ui.Row(c).Size(iconSM, planIconSlotH).
					Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
				slot.Children(func() {
					switch e.Status {
					case protocol.PlanCompleted:
						ui.Icon(c, checkIcon).FontSize(iconXS).TextColor(t.Success)
					case protocol.PlanInProgress:
						loading.Ring(c, loading.Options{Size: iconXS, Color: accentFg(t)})
					default:
						ui.Icon(c, circleIcon).FontSize(iconXS).TextColor(t.TextMuted)
					}
				})
				color := t.Text
				if e.Status == protocol.PlanCompleted {
					color = t.TextMuted
				}
				ui.Text(c, e.Content).FontSize(captionSize).TextColor(color).Grow(1).MinWidth(0)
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
