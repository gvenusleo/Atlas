package desktop

import "github.com/gvenusleo/atlas/internal/gui/kit"

// 配色选择器的版式尺寸，单位为 DIP。
const (
	paletteColumns    = 4
	paletteItemHeight = 32
)

// paletteCards 复用 kit.PaletteGrid 画 4×2 无边框配色网格，点选或用方向键立即生效。
func (a *App) paletteCards() {
	kit.PaletteGrid("settings-palette", "配色", a.settings.palette, a.choosePalette,
		kit.PaletteGridOptions{
			Columns:    paletteColumns,
			ItemHeight: paletteItemHeight,
			FontSize:   uiSize,
			IconSize:   iconXS,
			Radius:     radiusSM,
			Gap:        space1,
			CardPadX:   space2,
			InnerGap:   space2,
			KeyPrefix:  "palette-",
		})
}
