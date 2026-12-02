package gui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// dragAxis 把横向标签和纵向目录组的坐标换成沿排列顺序递增的坐标。
type dragAxis uint8

const (
	dragAcross dragAxis = iota
	dragAcrossRTL
	dragDown
)

func (a dragAxis) span(r ui.Rect) (start, size float32) {
	if a == dragDown {
		return r.Y, r.H
	}
	if a == dragAcrossRTL {
		return -r.X - r.W, r.W
	}
	return r.X, r.W
}

func (a dragAxis) position(x, y, size float32) float32 {
	if a == dragDown {
		return y
	}
	if a == dragAcrossRTL {
		return size - x
	}
	return x
}

func (a dragAxis) translate(e ui.Element, offset float32) {
	switch a {
	case dragDown:
		e.Translate(0, offset)
	case dragAcrossRTL:
		e.Translate(-offset, 0)
	default:
		e.Translate(offset, 0)
	}
}

type orderDrag struct {
	at      float32
	axis    dragAxis
	dropped bool
}

func trackOrderDrag[T any](
	c *ui.Context, list ui.Element, axis dragAxis, scroll *ui.ScrollState, accepts func(T) bool,
) (T, orderDrag) {
	start, size := axis.span(list.LayoutBounds())
	// 采用松手时的位置，避免构建下一帧前移动指针改变落点。
	release := ui.Local(list, "order-release", func() float32 { return 0 })
	list.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerUp && ev.Button == 0 && !ev.Canceled {
			*release = axis.position(ev.X, ev.Y, size)
		}
	})
	next := ui.Local(list, "order-drag-scroll", func() time.Time { return time.Time{} })
	if value, ok := ui.Drop[T](list); ok && accepts(value) {
		*next = time.Time{}
		return value, orderDrag{start + *release, axis, true}
	}
	if value, ok := ui.DragOver[T](list); ok && accepts(value) {
		x, y, inside := list.PointerPosition()
		if inside {
			at := axis.position(x, y, size)
			offset, limit := &scroll.X, scroll.MaxX
			if axis == dragDown {
				offset, limit = &scroll.Y, scroll.MaxY
			}
			moved := scrollOnOrderDrag(c, offset, limit, at, size, next)
			return value, orderDrag{start + at + moved, axis, false}
		}
	}
	*next = time.Time{}
	var zero T
	return zero, orderDrag{}
}

func scrollOnOrderDrag(
	c *ui.Context, offset *float32, limit, at, size float32, next *time.Time,
) float32 {
	const step, edgeSize = 12, 24
	edge := min(float32(edgeSize), size/2)
	if edge <= 0 {
		return 0
	}
	old := *offset
	inner := min(max(at, edge), size-edge)
	to := min(max(old+(at-inner)*step/edge, 0), limit)
	if to == old {
		*next = time.Time{}
		return 0
	}
	now := c.Now()
	if !now.Before(*next) {
		*offset = to
		*next = now.Add(time.Second / 60)
	}
	c.After(next.Sub(now))
	return *offset - old
}

// gap 用松手或预览时已经提交的布局确定插入位置。
func (d orderDrag) gap(rows []ui.Element) int {
	for i, row := range rows {
		start, size := d.axis.span(row.LayoutBounds())
		if size > 0 && d.at < start+size/2 {
			return i
		}
	}
	return len(rows)
}

func (d orderDrag) preview(rows []ui.Element, from int, spacing float32) {
	gap := d.gap(rows)
	start, size := d.axis.span(rows[from].LayoutBounds())
	switch {
	case gap < from:
		for _, row := range rows[gap:from] {
			d.axis.translate(row, size+spacing)
		}
		at, _ := d.axis.span(rows[gap].LayoutBounds())
		d.axis.translate(rows[from], at-start)
	case gap > from+1:
		for _, row := range rows[from+1 : gap] {
			d.axis.translate(row, -size-spacing)
		}
		at, length := d.axis.span(rows[gap-1].LayoutBounds())
		d.axis.translate(rows[from], at+length-start-size)
	}
}
