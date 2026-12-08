package gui

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
)

func tabBarHeight(c *ui.Context) float32 {
	return titleBarHeight(c) - 2*edge - 2
}

type tabItem struct {
	id         int
	icon       *ui.SVG
	label      string
	note       string
	dirty      bool
	preview    bool
	closeLabel string
	pick       func()
	pin        func()
	close      func()
	menu       func(*ui.Menu) func()
}

const (
	tabFade = space6
	tabGap  = space1 / 2
)

type tabDragValue struct {
	bar *tabBar
	id  int
}

type tabBar struct {
	reveal int
	scroll ui.ScrollState
}

func (a *App) tabStrip(
	c *ui.Context, t *ui.Theme, prefix string, items []tabItem, active int, bar *tabBar,
	move func(from, gap int),
) {
	strip := ui.ScrollHorizontal(c).TrackScroll(&bar.scroll).Scrollbars(false).
		Shrink(1).MinWidth(0).Gap(tabGap).AlignItems(ui.Center)
	strip.HandleInput(func(ev ui.InputEvent) bool { return scrollSideways(&bar.scroll, ev) })
	if fade, ok := tabFadeMask(c, &bar.scroll); ok {
		strip.MaskLinearGradient(fade)
	}
	canDrag := move != nil && len(items) > 1
	from := -1
	var drag orderDrag
	if canDrag {
		axis := dragAcross
		if c.Direction() == ui.RightToLeft {
			axis = dragAcrossRTL
		}
		var source tabDragValue
		source, drag = trackOrderDrag(c, strip, axis, &bar.scroll,
			func(value tabDragValue) bool { return value.bar == bar })
		if source.id != 0 {
			from = slices.IndexFunc(items, func(it tabItem) bool { return it.id == source.id })
		}
	}
	var rows []ui.Element
	if from >= 0 {
		rows = make([]ui.Element, 0, len(items))
	}
	var menuAction func()
	strip.Children(func() {
		for i, it := range items {
			isActive := i == active
			row := ui.Row(c.Key("tab-"+prefix+strconv.Itoa(it.id))).Height(tabHeight).
				AlignItems(ui.Center).Gap(space1).Shrink(0).Radius(radiusSM).
				Padding(0, space1, 0, space2)
			// 只有一个标签时无从区分，不加选中底色。
			if isActive && len(items) > 1 {
				row.Background(fillSelected(t))
			}
			if bar.reveal == it.id {
				row.ScrollIntoView()
				if a.win != nil {
					a.win.Update(func() {
						if bar.reveal == it.id {
							bar.reveal = 0
						}
					})
				} else {
					bar.reveal = 0
				}
			}
			if it.menu != nil {
				row.ContextMenu(func(m *ui.Menu) { menuAction = it.menu(m) })
			}
			hovered := it.dirty && row.Hovered()
			var payload tabDragValue
			if canDrag {
				payload = tabDragValue{bar, it.id}
			}
			row.Children(func() {
				if tabBody(c, t, it, isActive, hovered, payload) {
					row.Background(fillHover(t))
				}
			})
			if rows != nil {
				rows = append(rows, row)
			}
		}
	})
	if menuAction != nil {
		menuAction()
	} else if rows != nil {
		if drag.dropped {
			move(from, drag.gap(rows))
		} else {
			drag.preview(rows, from, tabGap)
		}
	}
}

func scrollSideways(s *ui.ScrollState, ev ui.InputEvent) bool {
	if ev.Kind != ui.InputScroll || ev.DY*ev.DY <= ev.DX*ev.DX {
		return false
	}
	s.X = min(max(s.X+ev.DY, 0), s.MaxX)
	return true
}

func tabFadeMask(c *ui.Context, s *ui.ScrollState) (ui.LinearGradient, bool) {
	w := s.Bounds(c).W
	start, end := s.X > 0.5, s.X < s.MaxX-0.5
	if w <= 0 || !start && !end {
		return ui.LinearGradient{}, false
	}
	f := min(tabFade/w, 0.5)
	stop := func(at float32, fades bool) ui.GradientStop {
		if fades {
			return ui.GradientStop{Color: ui.Transparent, At: at}
		}
		return ui.GradientStop{Color: maskOpaqueColor(), At: at}
	}
	stops := []ui.GradientStop{stop(0, start), stop(f, false), stop(1-f, false), stop(1, end)}
	return ui.LinearGradient{Angle: 90, Stops: stops}, true
}

func tabBody(
	c *ui.Context, t *ui.Theme, it tabItem, isActive, hovered bool, drag tabDragValue,
) bool {
	pick := ui.ButtonBase(c).Gap(space1 + 2).AlignItems(ui.Center).Label(it.label)
	var dragging bool
	if drag.id != 0 {
		pick.Drag(drag)
		dragging = pick.Dragging()
		if dragging {
			pick.Background(fillPressed(t)).Radius(radiusSM).Opacity(0)
		}
	}
	if it.dirty {
		pick.Description("有未保存的修改")
	}
	pick.OnClick(it.pick)
	if it.pin != nil && pick.DoubleClicked() {
		it.pin()
	}
	labelColor := t.TextMuted
	if isActive {
		labelColor = t.Text
	}
	pick.Children(func() {
		if it.icon != nil {
			renderFileIcon(c, t, it.icon)
		}
		lbl := ui.Text(c, it.label).FontSize(uiSize).SingleLine().TextColor(labelColor)
		if it.preview {
			lbl.Italic()
		}
		if it.note != "" {
			ui.Text(c, truncate(it.note, 16)).FontSize(captionSize).
				TextColor(t.TextMuted).SingleLine()
		}
	})
	const closeSize = 18
	closeButton := quietButton(c.Key("close"), t, it.closeLabel, it.close).
		Size(closeSize, closeSize).Tooltip(it.closeLabel).Disabled(it.close == nil)
	if dragging {
		closeButton.Opacity(0)
	}
	showDot := it.dirty && !hovered && !closeButton.Focused()
	closeButton.Children(func() {
		if showDot {
			ui.Box(c).Size(space1+2, space1+2).Radius(radiusXS).Background(accentFg(t))
			return
		}
		ui.Icon(c, closeIcon).FontSize(iconXS).TextColor(t.TextMuted)
	})
	return dragging
}
