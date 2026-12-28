package mobile

// 本文件在官方 MyGo 1.x 合入 Drawer 滑动打开能力（egoist/mygo#4676，已标 post-1.0）前，
// 基于上游公开 ui API 提供与 uimobile.Drawer 视觉和物理手感一致的过渡抽屉，支持主页面
// 左右滑动实时跟手拉出与跟手拖关；待上游支持后可直接删除本文件并切回 uimobile.Drawer。

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

const (
	drawerCloseDelay = 400 * time.Millisecond
	drawerSwipeLock  = 8
	drawerThrowScale = 0.15
)

var drawerSettle = &ui.Transition{Animation: ui.Snappy, Pose: true, Colors: true}

// drawerPullHost 桥接主页面水平拖拽手势与对应侧抽屉实例，支持窗口缩放重建后无缝重绑。
type drawerPullHost struct {
	owner *drawerDrag
	feed  func(ui.PointerEvent)
}

func (h *drawerPullHost) send(ev ui.PointerEvent) {
	if h != nil && h.feed != nil {
		h.feed(ev)
	}
}

type drawerSample struct {
	t time.Time
	v float32
}

// drawerDrag 跟踪单轴水平拖拽位置与速度，供抽屉拖开与拖关共用。
type drawerDrag struct {
	c         *ui.Context
	at        *ui.Signal[float32]
	dragging  *ui.Signal[bool]
	bounds    func() (lo, hi float32)
	release   func(pos, velocity float32, canceled bool)
	start     float32
	lo, hi    float32
	samples   [4]drawerSample
	n         int
	hostTimed bool
}

func newDrawerDrag(c *ui.Context) *drawerDrag {
	return &drawerDrag{
		c:        c,
		at:       ui.NewSignal[float32](0),
		dragging: ui.NewSignal(false),
	}
}

func (d *drawerDrag) sampleTime(ev ui.PointerEvent) (time.Time, bool) {
	if ev.Time > 0 {
		return time.Unix(0, int64(ev.Time*float64(time.Millisecond))), true
	}
	return d.c.Now(), false
}

func (d *drawerDrag) pointer(ev ui.PointerEvent) {
	v := ev.Window.X
	now, hostTimed := d.sampleTime(ev)
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		d.start = v - d.at.Peek()
		d.lo, d.hi = float32(math.Inf(-1)), float32(math.Inf(1))
		if d.bounds != nil {
			d.lo, d.hi = d.bounds()
		}
		d.n = 0
		d.sample(now, hostTimed, v)
		d.dragging.Set(true)
	case ui.PointerMove:
		if !d.dragging.Peek() {
			return
		}
		d.sample(now, hostTimed, v)
		d.at.Set(drawerBand(v-d.start, d.lo, d.hi))
	case ui.PointerRelease, ui.PointerCancel:
		if !d.dragging.Peek() {
			return
		}
		pos := d.at.Peek()
		vel := float32(0)
		canceled := ev.Kind == ui.PointerCancel
		if !canceled {
			d.sample(now, hostTimed, v)
			vel = d.velocity(now)
		}
		d.dragging.Set(false)
		if d.release != nil {
			d.release(pos, vel, canceled)
		}
		d.at.Set(0)
	}
}

func (d *drawerDrag) stop() {
	d.dragging.Set(false)
	d.at.Set(0)
}

// sample 按宿主时间戳（PointerEvent.Time）记录采样，避免批送历史触控点被算作高速甩动；
// 无宿主时间戳时回退到窗口时钟，且两套时钟的采样不混用。
func (d *drawerDrag) sample(t time.Time, hostTimed bool, v float32) {
	if hostTimed != d.hostTimed {
		d.n, d.hostTimed = 0, hostTimed
	}
	copy(d.samples[1:], d.samples[:len(d.samples)-1])
	d.samples[0] = drawerSample{t, v}
	d.n = min(d.n+1, len(d.samples))
}

func (d *drawerDrag) velocity(now time.Time) float32 {
	last := d.samples[0]
	first := last
	for i := 1; i < d.n; i++ {
		if now.Sub(d.samples[i].t) > 100*time.Millisecond {
			break
		}
		first = d.samples[i]
	}
	dt := float32(last.t.Sub(first.t).Seconds())
	if dt <= 0 {
		return 0
	}
	return (last.v - first.v) / dt
}

func drawerBand(v, lo, hi float32) float32 {
	if v < lo {
		return lo + (v-lo)/3
	}
	if v > hi {
		return hi + (v-hi)/3
	}
	return v
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func drawerScrim(frac float32) s.Color {
	return kit.TokenOverlayBackdrop.Alpha(max(0, min(frac, 1)))
}

// mountSwipeDrawer 渲染可跟手拉出与跟手拖关的侧边抽屉，行为与 uimobile.Drawer 保持一致。
func mountSwipeDrawer(
	open *ui.Signal[bool], width float32, end bool,
	host *drawerPullHost, canOpen func() bool, content func(),
) {
	c := ui.Current()
	if width <= 0 {
		width = 300
	}
	alreadyOpen := open.Peek()
	in := ui.NewSignal(alreadyOpen)
	shown := ui.NewSignal(alreadyOpen)
	closeDrag := newDrawerDrag(c)
	pullDrag := newDrawerDrag(c)
	stop := func() {}
	scheduleHide := func() {
		stop()
		stop = c.After(drawerCloseDelay, func() {
			if !open.Peek() && !pullDrag.dragging.Peek() {
				shown.Set(false)
			}
		})
	}
	ui.OnCleanup(func() {
		stop()
		if host != nil && host.owner == pullDrag {
			host.owner, host.feed = nil, nil
		}
	})
	ui.Watch(open.Get, func(isOpen, _ bool) {
		if isOpen {
			stop()
			pullDrag.stop()
			if shown.Peek() {
				in.Set(true)
			}
			shown.Set(true)
		} else if shown.Peek() {
			in.Set(false)
			closeDrag.stop()
			pullDrag.stop()
			scheduleHide()
		}
	})
	if host != nil {
		bindDrawerPullHost(
			c, open, in, shown, width, end, pullDrag, host, canOpen, &stop, scheduleHide,
		)
	}
	renderSwipeDrawerOverlay(
		c, open, in, shown, width, end, closeDrag, pullDrag, scheduleHide, content,
	)
}

func bindDrawerPullHost(
	c *ui.Context, open, in, shown *ui.Signal[bool], width float32, end bool,
	pull *drawerDrag, host *drawerPullHost, canOpen func() bool, stop *func(), scheduleHide func(),
) {
	host.owner = pull
	host.feed = func(ev ui.PointerEvent) {
		right := end != (ui.Untrack(c.Direction) == ui.RightToLeft)
		sign := float32(-1)
		if right {
			sign = 1
		}
		if ev.Kind == ui.PointerPress {
			(*stop)()
			pull.bounds = func() (float32, float32) {
				if right {
					return -width, 0
				}
				return 0, width
			}
			pull.release = func(pos, velocity float32, canceled bool) {
				allowed := canOpen == nil || canOpen()
				if !canceled && allowed && -sign*(pos+velocity*drawerThrowScale) > width/2 {
					in.Set(true)
					open.Set(true)
					return
				}
				in.Set(false)
				scheduleHide()
			}
			pull.pointer(ev)
			shown.Set(true)
			return
		}
		pull.pointer(ev)
	}
}

func renderSwipeDrawerOverlay(
	c *ui.Context, open, in, shown *ui.Signal[bool], width float32, end bool,
	closeDrag, pullDrag *drawerDrag, scheduleHide func(), content func(),
) {
	transition := func() *ui.Transition {
		if closeDrag.dragging.Get() || pullDrag.dragging.Get() {
			return nil
		}
		return drawerSettle
	}
	dismiss := func() {
		if open.Peek() {
			open.Set(false)
		} else if pullDrag.dragging.Peek() {
			pullDrag.stop()
			in.Set(false)
			scheduleHide()
		}
	}
	ui.Show(shown, func() {
		ui.AfterFrame(func() {
			if open.Peek() && !in.Peek() {
				in.Set(true)
			}
		})
		ui.Dynamic(func() {
			right := end != (c.Direction() == ui.RightToLeft)
			sign := float32(-1)
			if right {
				sign = 1
			}
			ui.Overlay(func() {
				back := ui.Box().Style(s.Dynamic(func() s.Attr {
					frac := float32(0)
					if pullDrag.dragging.Get() {
						frac = max(0, min(1, (-sign*pullDrag.at.Get())/width))
					} else if in.Get() {
						frac = 1 - abs32(closeDrag.at.Get())/width
					}
					return s.Of(
						s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						s.Background(drawerScrim(frac)), ui.Animate(transition()),
					)
				})).Modal().OverlayShortcut(0, ui.KeyEscape, dismiss).OnClick(dismiss)
				back.Children(func() {
					renderSwipeDrawerPanel(
						c, open, in, width, right, sign, closeDrag, pullDrag, transition, content,
					)
				})
			})
		})
	})
}

func renderSwipeDrawerPanel(
	c *ui.Context, open, in *ui.Signal[bool], width float32, right bool, sign float32,
	closeDrag, pullDrag *drawerDrag, transition func() *ui.Transition, content func(),
) {
	base := s.Of(
		s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Width(width),
		s.Background(s.Palette.Background),
		s.Shadow(s.BoxShadow{Blur: 16, Color: kit.TokenPopShadowColor}),
	)
	if right {
		base = s.Of(base, s.Right(0))
	} else {
		base = s.Of(base, s.Left(0))
	}
	safe := c.SafeArea()
	panel := ui.Column().Style(s.Dynamic(func() s.Attr {
		area := safe.Get()
		x := closeDrag.at.Get()
		if pullDrag.dragging.Get() {
			x = sign*width + pullDrag.at.Get()
		} else if !in.Get() {
			x = sign * width
		}
		return s.Of(
			base, s.Padding(area.Top, 0, area.Bottom, 0),
			s.X(x), s.Scale(1), ui.Animate(transition()),
		)
	})).Role(ui.RoleDialog).OnClick(func() {})
	panel.DragAxis(s.Horizontal).OnPointer(closeDrag.pointer)
	closeDrag.bounds = func() (float32, float32) {
		if right {
			return 0, width
		}
		return -width, 0
	}
	closeDrag.release = func(pos, velocity float32, canceled bool) {
		if !canceled && abs32(pos+velocity*drawerThrowScale) > width/2 {
			open.Set(false)
		}
	}
	panel.Children(func() {
		// 拉过展开边界时向屏幕外延展背景，避免边缘露缝。
		ui.Box().Style(s.Dynamic(func() s.Attr {
			st := s.Of(
				s.Position(s.Absolute), s.Top(0), s.Bottom(0),
				s.Width(width/2+c.Size().Get().Width),
				s.Background(s.Palette.Background),
			)
			if right {
				return s.Of(st, s.Left(s.Percent(50)))
			}
			return s.Of(st, s.Right(s.Percent(50)))
		}))
		content()
	})
}

// workspaceSwipeHandler 挂在主页面容器上，按水平滑动方向把拖动交给左/右抽屉实现跟手拉出。
func (a *App) workspaceSwipeHandler(c *ui.Context) func(ui.PointerEvent) {
	var (
		pressed bool
		startEv ui.PointerEvent
		target  *drawerPullHost
	)
	return func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			pressed, target, startEv = true, nil, ev
		case ui.PointerMove:
			if !pressed {
				return
			}
			if target != nil {
				target.send(ev)
				return
			}
			dx := ev.Window.X - startEv.Window.X
			dy := ev.Window.Y - startEv.Window.Y
			if abs32(dy) >= drawerSwipeLock && abs32(dy) >= abs32(dx) {
				pressed = false
				return
			}
			if abs32(dx) < drawerSwipeLock || abs32(dx) <= abs32(dy) {
				return
			}
			target = a.pickSwipeDrawer(c, dx > 0)
			if target == nil {
				pressed = false
				return
			}
			target.send(startEv)
			target.send(ev)
		case ui.PointerRelease, ui.PointerCancel:
			if target != nil {
				target.send(ev)
			}
			pressed, target = false, nil
		}
	}
}

func (a *App) pickSwipeDrawer(c *ui.Context, rightward bool) *drawerPullHost {
	if a.router.Path() != "/" || a.booting || a.drawerOpen.Peek() || a.inspectorOpen.Peek() {
		return nil
	}
	rtl := ui.Untrack(c.Direction) == ui.RightToLeft
	openStart := rightward != rtl
	if openStart {
		if a.currentSig.Peek() == nil && a.connState != connConnected {
			return nil
		}
		return a.leftDrawerPull
	}
	ch := a.currentSig.Peek()
	if a.connState != connConnected || ch == nil || ch.cwd == "" {
		return nil
	}
	return a.rightDrawerPull
}
