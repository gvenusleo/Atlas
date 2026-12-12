package gui

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// 配色选择器的版式尺寸，单位为 DIP。
const (
	paletteColumns     = 4
	paletteItemHeight  = 32
	paletteSwatchOuter = 14
	paletteSwatchInner = 8
)

// paletteRingSwatch 画同心圆形色标：外圈为画布底色，内圆为强调色。
func paletteRingSwatch(c *ui.Context, t *ui.Theme, p palette) {
	ui.Row(c).Size(paletteSwatchOuter, paletteSwatchOuter).Shrink(0).
		Radius(paletteSwatchOuter/2).Justify(ui.Center).AlignItems(ui.Center).
		Background(p.canvas).Border(1, borderDefault(t)).Children(func() {
		ui.Box(c).Size(paletteSwatchInner, paletteSwatchInner).
			Radius(paletteSwatchInner / 2).Background(p.accent)
	})
}

// paletteCards 画 4×2 无边框配色网格，点选或用方向键立即生效。
func (a *App) paletteCards(c *ui.Context, t *ui.Theme) {
	ui.RadioGroup(c.Key("settings-palette"), func() {
		for row := range slices.Chunk(schemeChoices, paletteColumns) {
			ui.Row(c).Gap(space1).Children(func() {
				for _, it := range row {
					a.paletteCard(c, t, it)
				}
				// 最后一行不满时用空位补齐，各项才能与上面各行等宽对齐。
				for range paletteColumns - len(row) {
					ui.Row(c).Grow(1).MinWidth(0)
				}
			})
		}
	}).Gap(space1).Label("配色")
}

// paletteCard 画单个配色项：左侧为同心圆形色标，中间为配色名称，选中时显示描边与勾标。
func (a *App) paletteCard(c *ui.Context, t *ui.Theme, it schemeChoice) {
	s := &a.settings
	on := s.palette == it.id
	card := ui.RadioBase(c.Key("palette-"+it.id), &s.palette, it.id).
		Grow(1).MinWidth(0).Height(paletteItemHeight).Padding(0, space2).
		Radius(radiusSM).Label(it.name)
	txtColor := t.TextMuted
	switch {
	case on:
		card.Background(surfaceElevated(t)).Border(1, borderFocus(t))
		txtColor = t.Text
	case card.Pressed():
		card.Background(fillPressed(t)).Border(1, ui.Transparent)
		txtColor = t.Text
	case card.Hovered():
		card.Background(fillHover(t)).Border(1, ui.Transparent)
		txtColor = t.Text
	default:
		card.Border(1, ui.Transparent)
	}
	card.OnChange(func() { a.choosePalette(s.palette) })
	card.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space2).Children(func() {
			paletteRingSwatch(c, t, schemePalette(it.scheme, t.Dark))
			ui.Text(c, it.name).FontSize(uiSize).TextColor(txtColor).
				SingleLine().Grow(1).MinWidth(0)
			if on {
				ui.Icon(c, checkIcon).FontSize(iconXS).TextColor(accentFg(t)).Shrink(0)
			}
		})
	})
}
