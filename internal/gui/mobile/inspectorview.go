package mobile

import (
	"path"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

var mInspectorTabLabels = [2]string{"更改", "文件"}

// rightDrawerDrag 统一管理右侧抽屉多个手势热区（顶栏、列表面、左缘热区）的互斥拖拽状态，
// 防止多指或跨区事件互相篡改 startX，并在组件卸载时可靠复位。
type rightDrawerDrag struct {
	dragX    *ui.Signal[float32]
	dragging *ui.Signal[bool]
	owner    int
	startX   float32
	tracker  drawerDragTracker
}

func newRightDrawerDrag() *rightDrawerDrag {
	return &rightDrawerDrag{
		dragX:    ui.NewSignal[float32](0),
		dragging: ui.NewSignal(false),
	}
}

func (d *rightDrawerDrag) reset() {
	d.owner = 0
	d.dragging.Set(false)
	d.dragX.Set(0)
}

func (d *rightDrawerDrag) bind(
	c *ui.Context, el ui.Element, id int, drawerW func() float32, onClose func(),
) {
	ui.OnCleanup(func() {
		if d.owner == id {
			d.reset()
		}
	})
	el.DragAxis(s.Horizontal).OnPointer(func(ev ui.PointerEvent) {
		now := c.Now()
		w := drawerW()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 || d.owner != 0 {
				return
			}
			d.owner = id
			d.startX = ev.Window.X - d.dragX.Peek()
			d.tracker.reset(now, ev.Window.X)
			d.dragging.Set(true)
		case ui.PointerMove:
			if d.owner != id || !d.dragging.Peek() {
				return
			}
			d.tracker.record(now, ev.Window.X)
			d.dragX.Set(max(float32(0), min(w, ev.Window.X-d.startX)))
		case ui.PointerRelease, ui.PointerCancel:
			if d.owner != id {
				return
			}
			dx := d.dragX.Peek()
			v := d.tracker.velocity(now)
			d.reset()
			if ev.Kind == ui.PointerRelease && (dx > w*0.28 || v > 420) {
				onClose()
			}
		}
	})
}

// inspectorDrawerOverlay 渲染从会话右侧滑出的全宽工作区抽屉（承载更改与只读文件面板），
// 列表态整面可右滑关闭，详情态由顶栏与正文左缘热区触发右滑关闭以避免与代码横向滚动冲突。
func (a *App) inspectorDrawerOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	in := ui.NewSignal(false)
	shown := ui.NewSignal(false)
	drag := newRightDrawerDrag()
	stopTimer := func() {}
	ui.OnCleanup(func() { stopTimer() })
	ui.Watch(a.inspectorOpen.Get, func(open, _ bool) {
		stopTimer()
		if open {
			shown.Set(true)
			stopTimer = c.After(0, func() {
				if a.inspectorOpen.Peek() {
					in.Set(true)
				}
			})
			return
		}
		drag.reset()
		in.Set(false)
		if shown.Peek() {
			stopTimer = c.After(350*time.Millisecond, func() {
				if !a.inspectorOpen.Peek() {
					shown.Set(false)
				}
			})
		}
	})
	drawerW := func() float32 {
		if w := c.Size().Get().Width; w > 0 {
			return w
		}
		return mInspectorDefaultW
	}
	ui.Show(shown, func() {
		a.inspectorDrawerLayer(c, safe, in, drag, drawerW)
	})
}

func (a *App) inspectorDrawerLayer(
	c *ui.Context, safe ui.Reader[ui.Insets],
	in *ui.Signal[bool], drag *rightDrawerDrag, drawerW func() float32,
) {
	transition := func() *ui.Transition {
		if drag.dragging.Get() {
			return nil
		}
		return &ui.Transition{Animation: ui.Snappy, Pose: true, Opacity: true}
	}
	ui.Overlay(func() {
		ui.Box().
			IgnoreInput(func() bool { return !a.inspectorOpen.Get() }).
			AccessHidden(func() bool { return !a.inspectorOpen.Get() }).
			OverlayShortcut(0, ui.KeyEscape, a.handleInspectorEscape).
			Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			).Children(func() {
			ui.Box().Hidden(func() bool { return !a.inspectorOpen.Get() }).Modal()
			ui.ButtonBase().Label("关闭工作区遮罩").
				OnClick(a.closeInspector).
				Style(s.Dynamic(func() s.Attr {
					w := max(drawerW(), 1)
					alpha := float32(0)
					if in.Get() {
						alpha = max(0, 1-drag.dragX.Get()/w)
					}
					return s.Of(
						s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						s.Background(kit.TokenOverlayBackdrop), s.Opacity(alpha),
						ui.Animate(transition()),
					)
				}))
			a.inspectorDrawerPanel(c, safe, in, drag, drawerW, transition)
		})
	})
}

func (a *App) handleInspectorEscape() {
	if a.changeScopeOpen.Peek() {
		a.changeScopeOpen.Set(false)
		return
	}
	if a.changeOptionsOpen.Peek() {
		a.changeOptionsOpen.Set(false)
		return
	}
	if ch := a.current; ch != nil && ch.inspector != nil {
		ins := ch.inspector
		if a.inspectorTab.Peek() == mInspectorChangesTab && ins.selectedChange != "" {
			ins.selectedChange = ""
			bump(ins.rev)
			return
		}
		if a.inspectorTab.Peek() == mInspectorFilesTab && ins.activeFile != "" {
			ins.activeFile = ""
			bump(ins.rev)
			return
		}
	}
	a.closeInspector()
}

func (a *App) inspectorDrawerPanel(
	c *ui.Context, safe ui.Reader[ui.Insets],
	in *ui.Signal[bool], drag *rightDrawerDrag,
	drawerW func() float32, transition func() *ui.Transition,
) {
	panel := ui.Column().Style(s.Dynamic(func() s.Attr {
		w := drawerW()
		x := drag.dragX.Get()
		if !in.Get() {
			x = w
		}
		return s.Of(
			s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0),
			s.Width(w), s.Background(s.Palette.Background),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(kit.TokenBorderSubtle),
			kit.PopoverShadowAttr, s.X(x), s.Scale(1), ui.Animate(transition()),
		)
	}))
	panel.Children(func() {
		ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
			if ch == nil {
				return
			}
			ins := a.ensureInspector(ch)
			a.inspectorHeader(c, safe, ch, ins, drag, drawerW)
			ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				ui.DynamicOn(a.inspectorTab.Get, func(tab int) {
					if tab == mInspectorChangesTab {
						a.inspectorChangesBody(c, ch, ins, safe, drag, drawerW)
						return
					}
					a.inspectorFilesBody(c, ch, ins, safe, drag, drawerW)
				})
			})
		})
	})
}

type mInspectorHeaderKey struct {
	tab int
	rel string // 空表示列表态顶栏（保留稳定分段控件不随列表刷新重建）
}

func (a *App) inspectorHeader(
	c *ui.Context, safe ui.Reader[ui.Insets], ch *chatSession, ins *mobileInspector,
	drag *rightDrawerDrag, drawerW func() float32,
) {
	header := ui.Column().Style(s.Dynamic(func() s.Attr {
		return s.Of(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(safe.Get().Top, 0, 0, 0),
			s.Background(s.Palette.Background),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.TokenBorderSubtle),
		)
	}))
	drag.bind(c, header, 1, drawerW, a.closeInspector)
	keyFn := func() mInspectorHeaderKey {
		tab := a.inspectorTab.Get()
		ins.rev.Get()
		if tab == mInspectorChangesTab && ins.selectedChange != "" {
			return mInspectorHeaderKey{tab: tab, rel: ins.selectedChange}
		}
		if tab == mInspectorFilesTab && ins.activeFile != "" {
			return mInspectorHeaderKey{tab: tab, rel: ins.activeFile}
		}
		return mInspectorHeaderKey{tab: -1}
	}
	header.Children(func() {
		ui.DynamicOn(keyFn, func(k mInspectorHeaderKey) {
			if k.tab == mInspectorChangesTab && k.rel != "" {
				a.inspectorChangeDetailBar(ch, ins, k.rel)
				return
			}
			if k.tab == mInspectorFilesTab && k.rel != "" {
				a.inspectorFileDetailBar(ch, ins, k.rel)
				return
			}
			a.inspectorListTopBar(ch)
		})
	})
}

func (a *App) inspectorListTopBar(ch *chatSession) {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		ui.ButtonBase().Label("关闭工作区面板").OnClick(a.closeInspector).
			Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.CloseIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.Text))
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() {
				kit.Segmented(
					"m-inspector-tabs", "工作区面板", a.inspectorTab, len(mInspectorTabLabels),
					mInspectorSegW, mInspectorSegH,
					func() { a.switchInspectorTab(ch, a.inspectorTab.Peek()) },
					func(i int) {
						ui.Text(mInspectorTabLabels[i]).Style(
							s.FontSize(mCaptionSize), s.FontWeight(s.Medium), s.SingleLine(true),
						)
					},
					func(i int) string { return mInspectorTabLabels[i] },
				)
			})
		ui.ButtonBase().Label("刷新").OnClick(func() {
			if a.inspectorTab.Peek() == mInspectorChangesTab {
				a.refreshInspectorChanges(ch, true)
			} else {
				a.refreshInspectorFiles(ch)
			}
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.RotateCCWIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// inspectorDetailEdgeStrip 在详情内容区左侧挂载 24dp 右滑关闭热区，位于正文容器内部，
// 不覆盖顶栏返回按钮与底栏导航按钮，也不抢占代码横向滚动。
func (a *App) inspectorDetailEdgeStrip(
	c *ui.Context, drag *rightDrawerDrag, drawerW func() float32,
) {
	edge := ui.Box().Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0),
		s.Width(mInspectorEdgeHotW),
	)
	drag.bind(c, edge, 3, drawerW, a.closeInspector)
}

func inspectorDetailPathTitle(rel string) {
	clean := strings.ReplaceAll(rel, "\\", "/")
	ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(clean), mIconSM)
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(path.Base(clean)).Style(
				s.FontSize(mUISize), s.FontWeight(s.Semibold),
				s.SingleLine(true), s.MinWidth(0),
			)
			if dir := compactParentDir(path.Dir(clean)); dir != "" {
				ui.Text(dir).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.MinWidth(0),
				)
			}
		})
	})
}

// compactParentDir 对深层目录做左端省略，确保移动端窄顶栏始终优先展示直接父目录。
func compactParentDir(dir string) string {
	if dir == "" || dir == "." {
		return ""
	}
	parts := strings.Split(dir, "/")
	if len(parts) <= 2 {
		return dir
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}
