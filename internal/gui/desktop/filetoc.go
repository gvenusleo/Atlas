package desktop

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	mdTOCRailWidth   = 22
	mdTOCCardWidth   = 220
	mdTOCCardMinW    = 80
	mdTOCCardMaxH    = 360
	mdTOCMaxIndent   = 3
	mdTOCDenseCutoff = 24
)

type tocMark struct {
	start int
	el    ui.Element
}

type tocEntry struct {
	markdown.Heading
	markIdx int
}

// tocTracker 记录当前 Markdown 预览中各顶级标题对应的零高度锚点，用于跟随滚动高亮当前章节。
type tocTracker struct {
	marks     []tocMark
	pinAnchor string
}

func newTOCTracker() *tocTracker { return &tocTracker{} }

func (tr *tocTracker) unpin() { tr.pinAnchor = "" }

func (tr *tocTracker) register(start int, el ui.Element) {
	tr.marks = append(tr.marks, tocMark{start: start, el: el})
	slices.SortFunc(tr.marks, func(a, b tocMark) int { return cmp.Compare(a.start, b.start) })
}

func (tr *tocTracker) unregister(el ui.Element) {
	tr.marks = slices.DeleteFunc(tr.marks, func(m tocMark) bool { return m.el == el })
}

// attachHeadingTracker 包装 Options.Block，在不接管原生标题渲染的前提下为每个顶级标题挂载定位锚点。
func attachHeadingTracker(opts *markdown.Options, tr *tocTracker) {
	prev := opts.Block
	opts.Block = func(d *parser.Document, i int) bool {
		b := d.Block(i)
		if b.Kind == parser.Heading && b.Parent == 0 {
			mark := ui.Box().Style(s.Width(0), s.Height(0)).PassThrough(true)
			tr.register(b.Start, mark)
			ui.OnCleanup(func() { tr.unregister(mark) })
		}
		if prev != nil {
			return prev(d, i)
		}
		return false
	}
}

// currentAnchor 根据已布局的视口位置与各标题锚点坐标计算当前正在阅读的标题锚点。
func (tr *tocTracker) currentAnchor(
	entries []tocEntry, scrollEl ui.Element, scroll *ui.ScrollState,
) string {
	if len(entries) == 0 {
		return ""
	}
	if scrollEl == (ui.Element{}) {
		return entries[0].Anchor
	}
	vb := scrollEl.Bounds()
	if vb.H <= 0 {
		return entries[0].Anchor
	}
	// 滚至文末且末节标题已进入视口时高亮末节，避免结尾短章节永远无法触顶而失亮。
	if scroll != nil && scroll.MaxY() > 0 && scroll.Y() >= scroll.MaxY()-2 {
		last := entries[len(entries)-1]
		if last.markIdx < len(tr.marks) {
			lastY := tr.marks[last.markIdx].el.Bounds().Y
			if lastY >= vb.Y && lastY <= vb.Y+vb.H {
				return last.Anchor
			}
		}
	}
	const topSlack = 32
	cur := 0
	for i, e := range entries {
		if e.markIdx >= len(tr.marks) {
			break
		}
		if tr.marks[e.markIdx].el.Bounds().Y <= vb.Y+topSlack {
			cur = i
		} else {
			break
		}
	}
	return entries[cur].Anchor
}

func collectTOCEntries(v *markdown.ViewElement) []tocEntry {
	if v == nil {
		return nil
	}
	headings := v.Headings()
	out := make([]tocEntry, 0, len(headings))
	for i, h := range headings {
		if strings.TrimSpace(h.Text) == "" || h.Anchor == "" {
			continue
		}
		out = append(out, tocEntry{Heading: h, markIdx: i})
	}
	return out
}

// markdownTOCOverlay 在 Markdown 预览左缘绘制悬浮刻度轨道，跟随滚动高亮当前章节并在悬停时向右展开目录卡片。
func markdownTOCOverlay(
	tb *fileTab, mdViewSig *ui.Signal[*markdown.ViewElement],
	tr *tocTracker, scrollEl *ui.Element, hostSize ui.Reader[ui.Size],
) {
	entriesMemo := ui.NewMemoFunc(func() []tocEntry {
		return collectTOCEntries(mdViewSig.Get())
	}, slices.Equal)
	ui.Show(func() bool { return len(entriesMemo.Get()) > 0 }, func() {
		hovered := ui.NewSignal(false)
		activeAnchor := ui.NewSignal("")
		activeSel := ui.NewSelector(activeAnchor)
		onPick := func(anchor string) {
			tr.pinAnchor = anchor
			activeAnchor.Set(anchor)
			if v := tb.mdView; v != nil {
				v.ScrollToAnchor(anchor)
			}
		}
		// 每帧布局完成后读取各标题锚点坐标，同步滚动/缩放/图片撑高后的当前章节；
		// 点击目录项后保持所选章节高亮，直至用户主动滚动或操作正文区再恢复自动跟随。
		ui.AfterFrame(func() {
			if tr.pinAnchor != "" {
				return
			}
			next := tr.currentAnchor(entriesMemo.Peek(), *scrollEl, tb.scroll)
			if next != "" && next != activeAnchor.Peek() {
				activeAnchor.Set(next)
			}
		})
		drawMarkdownTOCDock(entriesMemo, activeSel, hovered, hostSize, onPick)
	})
}

func drawMarkdownTOCDock(
	entriesMemo *ui.Memo[[]tocEntry], activeSel *ui.Selector[string],
	hovered *ui.Signal[bool], hostSize ui.Reader[ui.Size], onPick func(string),
) {
	cardAlpha := ui.AnimateTo(func() float32 {
		if hovered.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: outlineFadeDuration})

	ui.Row().Key("md-toc-wrap").Style(
		s.Position(s.Absolute), s.Left(space1), s.Top(0), s.Bottom(0),
		s.Align(s.Center), s.Justify(s.Start), s.Padding(space4, 0),
	).PassThrough(true).Children(func() {
		// 刻度轨道与目录卡片共用同一 OnHover 容器并通过左侧内边距桥接，指针划入卡片不闪烁收起。
		dock := ui.Row().Key("md-toc-dock").Style(
			s.Align(s.Center), s.MaxHeight(s.Percent(100)),
		).OnHover(func(in bool) { hovered.Set(in) })
		dock.Children(func() {
			ui.Dynamic(func() {
				drawMarkdownTOCRail(entriesMemo.Get(), activeSel)
			})
			ui.Show(func() bool { return hovered.Get() || cardAlpha.Get() > 0 }, func() {
				drawMarkdownTOCCard(
					entriesMemo.Get, activeSel, hovered, cardAlpha.Get, hostSize, onPick,
				)
			})
		})
	})
}

func drawMarkdownTOCCard(
	entriesFn func() []tocEntry, activeSel *ui.Selector[string],
	hovered *ui.Signal[bool], cardAlpha func() float32, hostSize ui.Reader[ui.Size],
	onPick func(string),
) {
	cardW := func() float32 {
		w := hostSize.Get().Width
		if w <= 0 {
			return mdTOCCardWidth
		}
		avail := w - mdTOCRailWidth - space4
		return min(mdTOCCardWidth, max(avail, mdTOCCardMinW))
	}
	cardMaxH := func() float32 {
		avail := hostSize.Get().Height - 2*space4
		if avail <= 0 {
			return mdTOCCardMaxH
		}
		return min(mdTOCCardMaxH, max(avail, 120))
	}
	ui.Box().Key("md-toc-card-wrap").Style(
		s.Padding(0, 0, 0, space1),
		s.MaxHeight(s.Percent(100)),
		ui.LiveOpacity(cardAlpha),
	).IgnoreInput(func() bool { return !hovered.Get() }).Children(func() {
		overlayPanel(ui.Column().Key("md-toc-card")).Style(
			s.Width(cardW), s.MaxHeight(cardMaxH), s.Padding(space1),
		).Children(func() {
			listTooltipScope(func() {
				ui.ScrollView().Style(
					s.MaxHeight(func() float32 { return max(cardMaxH()-space2, 80) }),
				).Children(func() {
					ui.Dynamic(func() {
						drawMarkdownTOCList(entriesFn(), activeSel, onPick)
					})
				})
			})
		})
	})
}

func tocMinLevel(entries []tocEntry) int {
	minLevel := entries[0].Level
	for _, e := range entries[1:] {
		minLevel = min(minLevel, e.Level)
	}
	return minLevel
}

func drawMarkdownTOCRail(entries []tocEntry, activeSel *ui.Selector[string]) {
	if len(entries) == 0 {
		return
	}
	minLevel := tocMinLevel(entries)
	gap := float32(space1 + 2)
	if len(entries) > mdTOCDenseCutoff {
		gap = space1
	}
	ui.ScrollView().Key("md-toc-rail").Scrollbars(false).Label("文档目录").Style(
		s.Width(mdTOCRailWidth), s.NoShrink(true),
		s.MaxHeight(s.Percent(100)), s.Padding(space2, space1),
	).Children(func() {
		ui.Column().Style(s.Align(s.Start), s.Gap(gap)).Children(func() {
			for _, e := range entries {
				w := float32(14)
				switch min(max(e.Level-minLevel, 0), 2) {
				case 1:
					w = 10
				case 2:
					w = 6
				}
				anchor := e.Anchor
				tick := ui.Box().Key(anchor).Style(
					s.Width(w), s.Height(2), s.Radius(1),
					s.Background(func() s.Color {
						if activeSel.Is(anchor) {
							return s.Palette.Accent
						}
						return s.Palette.BorderStrong
					}),
				)
				ui.Effect(func() {
					if activeSel.Is(anchor) {
						tick.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
					}
				})
			}
		})
	})
}

func drawMarkdownTOCList(
	entries []tocEntry, activeSel *ui.Selector[string], onPick func(string),
) {
	if len(entries) == 0 {
		return
	}
	minLevel := tocMinLevel(entries)
	ui.Column().Style(s.Gap(space1 / 2)).Children(func() {
		for _, e := range entries {
			anchor := e.Anchor
			isActive := func() bool { return activeSel.Is(anchor) }
			depth := min(max(e.Level-minLevel, 0), mdTOCMaxIndent)
			indent := space2 + float32(depth)*space3
			btn := ui.ButtonBase().Key(anchor).Style(
				s.Width(s.Fill), s.Height(controlHeightSM), s.Justify(s.Start), s.Align(s.Center),
				s.Padding(0, space2, 0, indent), s.Radius(radiusSM),
				s.When(isActive, s.Background(tokenFillSelected)),
				s.Hover(s.Background(tokenFillHover)),
				s.Pressed(s.Background(tokenFillPressed)),
			).Label(e.Text).Tooltip(e.Text).AccessSelected(isActive).OnClick(func() {
				onPick(anchor)
			})
			ui.Effect(func() {
				if isActive() {
					btn.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
				}
			})
			btn.Children(func() {
				ui.Text(e.Text).Style(
					s.FontSize(captionSize),
					s.TextColor(func() s.Color {
						if isActive() {
							return s.Palette.Accent
						}
						if e.Level > minLevel {
							return s.Palette.TextMuted
						}
						return s.Palette.Text
					}),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			})
		}
	})
}
