package desktop

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func tabBarHeightAttr() s.Attr {
	c := ui.Current()
	return s.Height(func() float32 { return titleBarHeight(c) - 2*edge - 2 })
}

const (
	tabFade      = space6
	tabGap       = space1 / 2
	tabCloseSize = 18
)

var (
	tabStripListStyle = s.Of(
		s.Direction(s.Horizontal), s.Overflow(s.ScrollX),
		s.NoShrink(false), s.Shrink(1), s.MinWidth(0),
		s.Gap(tabGap), s.Align(s.Center),
	)
	tabRowBaseStyle = s.Of(
		s.Height(tabHeight), s.Align(s.Center), s.Gap(space1), s.NoShrink(true),
		s.Radius(radiusSM), s.Padding(0, space1, 0, space2),
	)
	tabRowHoverStyle  = s.Hover(s.Background(tokenFillHover))
	tabRowActiveStyle = s.Of(
		s.Background(tokenFillSelected),
		s.Hover(s.Background(tokenFillSelected)),
	)
	tabRowDragStyle = s.Of(
		s.Opacity(0.35),
		s.Background(tokenFillPressed),
		s.Hover(s.Background(tokenFillPressed)),
	)
	tabCloseBtnStyle = s.Of(
		s.Width(tabCloseSize), s.Height(tabCloseSize), s.Radius(radiusSM),
		s.HitSlop(3),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	tabDirtyDotStyle = s.Of(
		s.Width(space1+2), s.Height(space1+2), s.Radius(radiusXS),
		s.GroupHover(s.Opacity(0)),
	)
	tabStatusDotStyle = s.Of(
		s.Width(space1+2), s.Height(space1+2), s.Radius(radiusXS), s.NoShrink(true),
	)
	tabDirtyCloseWrapStyle = s.Of(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Align(s.Center), s.Justify(s.Center),
		s.Opacity(0),
		s.GroupHover(s.Opacity(1)),
	)
)

type tabSpec[T any] struct {
	id         func(T) int
	icon       func(T) *ui.SVG
	statusDot  func(T) (s.Color, bool)
	label      func(T) string
	dirty      func(T) bool
	preview    func(T) bool
	closeLabel string
	onPick     func(int)
	onPin      func(T)
	onClose    func(int)
	onReorder  func(from, to int)
	menu       func(T) func(*ui.Menu)
}

// tabStrip 用 MyGo 1.0 原生 TabsBase 构建可横向滚动、可拖拽重排、可关闭的标签条。
func tabStrip[T any](
	prefix string, items ui.Reader[[]T], active *ui.Signal[int], spec tabSpec[T],
) {
	scroll := ui.NewScrollState()
	tabs := ui.TabsBase(active)
	if spec.onReorder != nil {
		tabs.Reorder(spec.onReorder)
	}
	listEl := tabs.List.Key("tabs-" + prefix).Style(tabStripListStyle).
		TrackScroll(scroll).Scrollbars(false).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if ev.DY*ev.DY <= ev.DX*ev.DX {
				return false
			}
			scroll.ScrollTo(min(max(scroll.X()+ev.DY, 0), scroll.MaxX()), 0)
			return true
		}).
		OnChange(func() {
			if spec.onPick != nil {
				spec.onPick(active.Peek())
			}
		})

	// 左右超出滚动范围时施加渐隐遮罩。
	ui.Effect(func() {
		w := listEl.Size().Get().Width
		sx, maxX := scroll.X(), scroll.MaxX()
		start, end := sx > 0.5, sx < maxX-0.5
		if w <= 0 || (!start && !end) {
			listEl.Mask()
			return
		}
		f := min(tabFade/w, 0.5)
		stop := func(at float32, fades bool) ui.GradientStop {
			if fades {
				return ui.GradientStop{Color: s.Transparent, At: at}
			}
			return ui.GradientStop{Color: maskOpaqueColor(), At: at}
		}
		listEl.Mask(ui.Mask{Image: ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{stop(0, start), stop(f, false), stop(1-f, false), stop(1, end)},
		}})
	})

	listEl.Children(func() {
		ui.For(items.Get, spec.id, func(item T) {
			id := spec.id(item)
			indexOf := func() int {
				list := items.Peek()
				for i, it := range list {
					if spec.id(it) == id {
						return i
					}
				}
				return -1
			}
			isActive := func() bool {
				list := items.Get()
				idx := active.Get()
				return idx >= 0 && idx < len(list) && spec.id(list[idx]) == id
			}
			multi := func() bool { return len(items.Get()) > 1 }
			dragging := ui.NewSignal(false)

			tab := tabs.Tab().Key("tab-" + prefix + strconv.Itoa(id)).Group().
				Style(tabRowBaseStyle).
				Style(s.Dynamic(func() s.Attr {
					if dragging.Get() {
						return tabRowDragStyle
					}
					if !multi() {
						return s.Attr{}
					}
					if isActive() {
						return tabRowActiveStyle
					}
					return tabRowHoverStyle
				})).
				Label(func() string { return spec.label(item) }).
				OnDragging(func(d bool) { dragging.Set(d) })
			if spec.onReorder != nil {
				tab.DragStartDistance(dragStartDistance).DragLook(dragCopyStyle)
			}
			if spec.dirty != nil {
				tab.Description(func() string {
					if spec.dirty(item) {
						return "有未保存的修改"
					}
					return ""
				})
			}

			if spec.menu != nil {
				tab.ContextMenu(spec.menu(item))
			}
			tab.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind != ui.PointerPress || ev.Button != 0 {
					return
				}
				if ev.Clicks >= 2 && spec.onPin != nil {
					spec.onPin(item)
					return
				}
				if ev.Clicks == 1 && spec.onPick != nil {
					if idx := indexOf(); idx >= 0 && active.Peek() == idx {
						spec.onPick(idx)
					}
				}
			})
			ui.Watch(active.Get, func(idx, _ int) {
				list := items.Peek()
				if idx >= 0 && idx < len(list) && spec.id(list[idx]) == id {
					tab.ScrollIntoView(ui.ScrollIntoViewOptions{})
				}
			})

			tab.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(space1+2)).Children(func() {
					if spec.icon != nil {
						ui.DynamicOn(func() *ui.SVG { return spec.icon(item) }, renderFileIcon)
					}
					if spec.statusDot != nil {
						ui.Show(func() bool {
							_, ok := spec.statusDot(item)
							return ok
						}, func() {
							ui.Box().Style(tabStatusDotStyle, s.Background(func() s.Color {
								c, _ := spec.statusDot(item)
								return c
							}))
						})
					}
					lbl := ui.Text(func() string { return spec.label(item) }).Style(
						s.FontSize(uiSize), s.SingleLine(true),
						s.TextColor(func() s.Color {
							if isActive() {
								return s.Palette.Text
							}
							return s.Palette.TextMuted
						}),
					)
					if spec.preview != nil {
						lbl.Style(s.When(func() bool { return spec.preview(item) }, s.Italic(true)))
					}
				})
				closeBtn := ui.ButtonBase().Key("close").TabStop(false).KeepFocus().
					Style(tabCloseBtnStyle).Label(spec.closeLabel).Tooltip(spec.closeLabel).
					Disabled(spec.onClose == nil)
				if spec.onClose != nil {
					closeBtn.OnClick(func() {
						if idx := indexOf(); idx >= 0 {
							spec.onClose(idx)
						}
					})
				}
				closeBtn.Children(func() {
					if spec.dirty != nil {
						ui.Show(func() bool { return spec.dirty(item) }, func() {
							ui.Box().Style(tabDirtyDotStyle, s.Background(s.Palette.Accent))
							ui.Row().Style(tabDirtyCloseWrapStyle).Children(func() {
								ui.Icon(closeIcon).Style(s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted))
							})
						}, func() {
							ui.Icon(closeIcon).Style(s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted))
						})
					} else {
						ui.Icon(closeIcon).Style(s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted))
					}
				})
			})
		})
	})
}
