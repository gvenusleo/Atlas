package desktop

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// 配色选择器的版式尺寸，单位为 DIP。
const (
	paletteColumns    = 4
	paletteItemHeight = 32
)

var paletteCardBaseStyle = s.Of(
	s.Grow(1), s.MinWidth(0), s.Height(paletteItemHeight),
	s.Padding(0, space2), s.Radius(radiusSM),
	s.BorderWidth(1), s.BorderColor(s.Transparent),
	s.TextColor(s.Palette.TextMuted),
	s.Hover(s.Background(tokenFillHover), s.TextColor(s.Palette.Text)),
	s.Pressed(s.Background(tokenFillPressed), s.TextColor(s.Palette.Text)),
	s.Checked(
		s.Background(tokenSurfaceElevated),
		s.BorderColor(s.Palette.Focus), s.TextColor(s.Palette.Text),
	),
)

// paletteRingSwatch 复用 kit.PaletteRingSwatch 画同心圆形色标。
func paletteRingSwatch(sc scheme) { kit.PaletteRingSwatch(sc) }

// paletteCards 画 4×2 无边框配色网格，点选或用方向键立即生效。
func (a *App) paletteCards() {
	isPicked := ui.NewSelector(a.settings.palette)
	ui.RadioGroup(func() {
		for row := range slices.Chunk(schemeChoices, paletteColumns) {
			ui.Row().Style(s.Gap(space1)).Children(func() {
				for _, it := range row {
					a.paletteCard(it, isPicked)
				}
				// 最后一行不满时用空位补齐，各项才能与上面各行等宽对齐。
				for range paletteColumns - len(row) {
					ui.Row().Style(s.Grow(1), s.MinWidth(0))
				}
			})
		}
	}).Key("settings-palette").Style(s.Gap(space1)).Label("配色")
}

// paletteCard 画单个配色项：左侧为同心圆形色标，中间为配色名称，选中时显示描边与勾标。
func (a *App) paletteCard(it schemeChoice, isPicked *ui.Selector[string]) {
	card := ui.RadioBase(a.settings.palette, it.ID).Key("palette-" + it.ID).
		Style(paletteCardBaseStyle).
		Label(it.Name)
	card.OnChange(func() { a.choosePalette(a.settings.palette.Peek()) })
	card.Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space2),
		).Children(func() {
			paletteRingSwatch(it.Scheme)
			ui.Text(it.Name).Style(
				s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Show(func() bool { return isPicked.Is(it.ID) }, func() {
				ui.Icon(checkIcon).Style(
					s.FontSize(iconXS), s.TextColor(s.Palette.Accent), s.NoShrink(true),
				)
			})
		})
	})
}
