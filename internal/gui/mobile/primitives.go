package mobile

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// delayedFlag 在 active 持续为真达到 delay 后才置位，避免短耗时网络请求闪现加载动画。
func delayedFlag(c *ui.Context, active func() bool, delay time.Duration) *ui.Signal[bool] {
	shown := ui.NewSignal(false)
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	ui.Watch(active, func(on, _ bool) {
		stop()
		if !on {
			if shown.Peek() {
				shown.Set(false)
			}
			return
		}
		cancel = c.After(delay, func() {
			cancel = nil
			shown.Set(true)
		})
	})
	return shown
}

func mButton[L ui.StringValue, D ui.BoolValue](
	variant kit.ButtonVariant, glyph *ui.SVG, label L, disabled D, click func(),
) ui.Element {
	return kit.Button(variant, mButtonMetrics, glyph, label, disabled, click)
}

func mSegmentButton[L ui.StringValue, D ui.BoolValue](
	variant kit.ButtonVariant, glyph *ui.SVG, label L, disabled D, click func(),
) ui.Element {
	return kit.Button(variant, mSegmentButtonMetrics, glyph, label, disabled, click)
}

func mCompactButton[L ui.StringValue, D ui.BoolValue](
	variant kit.ButtonVariant, glyph *ui.SVG, label L, disabled D, click func(),
) ui.Element {
	return kit.Button(variant, mCompactButtonMetrics, glyph, label, disabled, click)
}

func mTextField[E ui.BoolValue](
	key string, value *ui.Signal[string], hint string, hasErr E,
) *ui.TextInputElement {
	in := kit.TextField(key, value, hint, kit.RadiusMD, kit.Space2, kit.Space3, hasErr)
	in.Style(s.Height(mButtonHeight), s.FontSize(mUISize))
	return in
}

func mSearchField(value *ui.Signal[string], placeholder, label string) *ui.TextInputElement {
	in := ui.SearchField(value).
		Placeholder(placeholder).
		Keyboard(ui.KeyboardSearch).
		ReturnKey(ui.ReturnSearch)
	in.Label(label).Style(
		s.Width(s.Fill), s.Height(mInputHeight),
		s.FontSize(mUISize), s.Radius(kit.RadiusMD),
	)
	return in
}

// mMediaButton 渲染深色/媒体遮罩上的高对比胶囊按钮，遵循 OnMediaOverlayBg/Fg 约定。
func mMediaButton(label string, click func()) ui.Element {
	return ui.ButtonBase().Label(label).OnClick(click).
		Style(mMediaOverlayBtnStyle).Children(func() {
		ui.Text(label).Style(
			s.FontSize(mUISize), s.FontWeight(s.Medium),
			s.TextColor(kit.OnMediaOverlayFg()), s.SingleLine(true),
		)
	})
}

// sheetScaffold 统一移动端底部 Sheet 版式：顶部固定不随列表滚走的标题栏 + 可滚主体区。
func sheetScaffold[T ui.StringValue](
	title T, subtitle func() string, trailing func(), body func(),
) {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		sheetHeaderBar(title, subtitle, trailing)
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space1, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space3),
			).Children(body)
		})
	})
}

func sheetHeaderBar[T ui.StringValue](title T, subtitle func() string, trailing func()) {
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4, kit.Space2, kit.Space4),
		s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(mHeadingSize), s.FontWeight(s.Semibold), s.SingleLine(true),
			)
			if subtitle != nil {
				ui.Show(func() bool { return subtitle() != "" }, func() {
					ui.Text(subtitle).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true),
					)
				})
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

func sheetDoneButton(label string, onClick func()) ui.Element {
	return ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.Radius(kit.RadiusMD),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		ui.Text(label).Style(
			s.FontSize(mUISize), s.FontWeight(s.Medium), s.TextColor(s.Palette.Accent),
		)
	})
}

// mSwitch 基于 ui.SwitchBase 构建移动端触控尺寸（48×28 DIP）的开关，保留禁用态、无障碍与 OnChange。
func mSwitch[D ui.BoolValue](
	on *ui.Signal[bool], label string, disabled D, onChange func(),
) ui.Element {
	c := ui.Current()
	sw := ui.SwitchBase(on).Label(label).Disabled(disabled).FocusRing(false).Style(
		s.Width(mSwitchW), s.Height(mSwitchH), s.Radius(mSwitchH/2), s.NoShrink(true),
		s.Disabled(s.Opacity(kit.DisabledAlpha)),
	)
	if onChange != nil {
		sw.OnChange(func() {
			mygo.Haptics.Light()
			onChange()
		})
	}
	var anim *ui.Animated
	anim = ui.AnimateTo(func() float32 {
		if on.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut})
	sw.Draw(func(p *ui.Painter, r ui.Rect) {
		t := p.Theme()
		pos := anim.Peek()
		off := t.Resolve(t.Border).Mix(t.Resolve(t.Text), 0.15)
		p.Fill(r, off.Mix(t.Resolve(t.Accent), pos), r.H/2)
		if c.Direction() == ui.RightToLeft {
			pos = 1 - pos
		}
		const inset = 2
		d := r.H - 2*inset
		knob := ui.Rect{X: r.X + inset + pos*(r.W-r.H), Y: r.Y + inset, W: d, H: d}
		p.Shadow(knob, d/2, 0, 1, 3, 0, t.Resolve(kit.TokenPopShadowColor))
		p.Fill(knob, kit.OnMediaOverlayFg(), d/2)
	})
	ui.Effect(func() {
		anim.Get()
		c.Theme()
		sw.Repaint()
	})
	return sw
}
