package kit

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	planScrollHeight = 180
	planIconSlotH    = 18
	planTouchMinH    = 40
	planTouchFont    = CaptionSize + 1
)

var (
	planTriggerStyle = s.Of(
		s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, Space3),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
	planTouchTriggerStyle = s.Of(
		planTriggerStyle,
		s.MinHeight(planTouchMinH),
	)
)

// PlanPanel 在输入卡上方以可折叠卡片展示 Agent 推送的活跃计划（支持清单与 Markdown）。
func PlanPanel(
	plansFn func() []protocol.PlanState,
	open *ui.Signal[bool],
	renderMarkdown func(md string),
) {
	planPanel(plansFn, open, false, renderMarkdown)
}

// PlanPanelTouch 渲染适配移动端触控热区与字号的活跃计划卡片。
func PlanPanelTouch(
	plansFn func() []protocol.PlanState,
	open *ui.Signal[bool],
	renderMarkdown func(md string),
) {
	planPanel(plansFn, open, true, renderMarkdown)
}

func planPanel(
	plansFn func() []protocol.PlanState,
	open *ui.Signal[bool],
	touchMode bool,
	renderMarkdown func(md string),
) {
	plansMemo := ui.NewMemoFunc(plansFn, EqualPlans)
	hasPlans := func() bool {
		return len(plansMemo.Get()) > 0
	}
	trigStyle := planTriggerStyle
	fontSize := float32(CaptionSize)
	if touchMode {
		trigStyle = planTouchTriggerStyle
		fontSize = planTouchFont
	}
	ui.Show(hasPlans, func() {
		summary := func() string {
			return SummarizePlans(plansMemo.Get())
		}
		ui.Column().Key("plan-panel").Style(
			s.Margin(0, 0, Space2, 0), s.Radius(RadiusMD),
			s.Background(TokenFillSubtle), s.BorderWidth(1),
			s.BorderColor(TokenBorderSubtle), s.Overflow(s.Clip),
		).Children(func() {
			p := ui.CollapsibleBase(open)
			drawPlanTrigger(p.Trigger, open, trigStyle, summary, fontSize)
			p.Panel(func(panel ui.Element) {
				panel.Style(CollapsiblePanelAttr)
				drawPlanPanelBody(plansMemo, fontSize, renderMarkdown)
			})
		})
	})
}

func drawPlanTrigger(
	trigger ui.Element, open *ui.Signal[bool], trigStyle s.Attr,
	summary func() string, fontSize float32,
) {
	trigger.Style(trigStyle).Label(summary).Children(func() {
		ui.Icon(ListIcon).Style(
			s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
		ui.Text(summary).Style(
			s.FontSize(fontSize), s.TextColor(s.Palette.Text),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		ui.Icon(ChevronIcon).Style(
			s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted),
			s.NoShrink(true), ChevronAnimAttr,
			s.Rotate(func() float32 {
				if open.Get() {
					return 90
				}
				return 0
			}),
		)
	})
}

func drawPlanPanelBody(
	plansMemo *ui.Memo[[]protocol.PlanState], fontSize float32, renderMarkdown func(md string),
) {
	ui.ScrollView().Style(s.MaxHeight(planScrollHeight)).Children(func() {
		ui.Column().Style(
			s.Padding(0, Space3, Space2, Space3), s.Gap(Space2),
		).Children(func() {
			ui.Dynamic(func() {
				for i, pl := range plansMemo.Get() {
					key := cmp.Or(pl.ID, "plan-"+strconv.Itoa(i))
					if i > 0 {
						ui.Divider().Key("div-" + key)
					}
					ui.Column().Key(key).Style(s.Gap(Space1)).Children(func() {
						drawPlanState(pl, fontSize, renderMarkdown)
					})
				}
			})
		})
	})
}

// EqualPlans 比较两份计划快照是否内容一致。
func EqualPlans(a, b []protocol.PlanState) bool {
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

func drawPlanState(pl protocol.PlanState, fontSize float32, renderMarkdown func(md string)) {
	if pl.Title != "" {
		ui.Text(pl.Title).Style(
			s.FontSize(fontSize), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted),
		)
	}
	if pl.Markdown != "" && renderMarkdown != nil {
		renderMarkdown(pl.Markdown)
		return
	}
	ui.Column().Style(s.Gap(Space1)).Children(func() {
		for i, e := range pl.Entries {
			ui.Row().Key(i).Style(s.Align(s.Start), s.Gap(Space2)).Children(func() {
				ui.Row().Style(
					s.Width(IconSM), s.Height(planIconSlotH),
					s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
				).Children(func() {
					switch e.Status {
					case protocol.PlanCompleted:
						ui.Icon(CheckIcon).Style(s.FontSize(IconXS), s.TextColor(s.Palette.Success))
					case protocol.PlanInProgress:
						loading.Ring(loading.Options{Size: IconXS, Color: s.Palette.Accent})
					default:
						ui.Icon(CircleIcon).Style(
							s.FontSize(IconXS), s.TextColor(s.Palette.TextMuted),
						)
					}
				})
				color := s.Palette.Text
				if e.Status == protocol.PlanCompleted {
					color = s.Palette.TextMuted
				}
				ui.Text(e.Content).Style(
					s.FontSize(fontSize), s.TextColor(color), s.Grow(1), s.MinWidth(0),
				)
			})
		}
	})
}

// SummarizePlans 生成计划卡片折叠态的单行摘要。
func SummarizePlans(plans []protocol.PlanState) string {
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
			return base + " · " + Truncate(current, 42)
		}
		return base
	}
	for _, pl := range plans {
		if pl.Title != "" {
			return "计划 · " + pl.Title
		}
		if line, _, _ := strings.Cut(strings.TrimSpace(pl.Markdown), "\n"); line != "" {
			return "计划 · " + Truncate(strings.TrimLeft(line, "# "), 42)
		}
	}
	return "计划"
}
