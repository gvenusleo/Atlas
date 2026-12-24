// Command icon 画出 Atlas 的应用图标并写成 PNG：三个在底部相切的圆，由外向内逐个收小，
// 像一层层叠起的球，层与层之间留一道露出底板的缝，放在白色的底板上。生成三张应用图标：
// 正式版 icon.png、开发版 icon-dev.png（换一个主题色，在 Dock 里与正式版区分），以及供
// Android 自适应图标使用的无底板前景图 icon-android-foreground.png。另有托盘用的模板图标
// tray.png（见 tray.go），放在 gui 包里内嵌。
//
//	go run ./cmd/icon [-o resources] [-tray internal/gui/desktop/tray.png]
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

// style 是一张图标的配色。
type style struct {
	balls [3][2]color.RGBA // 三个圆由外向内，各自从上到下的渐变
}

func rgb(v uint32) color.RGBA { return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255} }

// themed 以主题色配出一套图标：最里一层就是主题色，中间一层是它的浅色，最外一层
// 是更淡的底，底板为纯白。
func themed(theme uint32) style {
	c, white := rgb(theme), rgb(0xFFFFFF)
	tint := func(t float64) color.RGBA { return lerp(white, c, t) } // t 越大越接近主题色
	// 一个圆上浅下深的渐变，以 x 为中点：圆心的高度上正是 x。
	ball := func(x color.RGBA) [2]color.RGBA {
		top := lerp(x, white, 0.03)
		mirror := func(m, t uint8) uint8 { return uint8(max(0, 2*int(m)-int(t))) }
		return [2]color.RGBA{top, {mirror(x.R, top.R), mirror(x.G, top.G), mirror(x.B, top.B), 255}}
	}
	return style{
		balls: [3][2]color.RGBA{ball(tint(0.22)), ball(tint(0.55)), ball(c)},
	}
}

var styles = map[string]style{
	"icon.png":     themed(0x2983BB), // 正式版
	"icon-dev.png": themed(0x806D9E), // 开发版：换一个色相，在 Dock 里与正式版区分
}

// androidScale 把主体图形缩放到 Android 自适应图标的可见区（72/108）中，与 macOS
// 824 见方底板内的视觉占比保持一致，并留足 66/108 安全区余量。
const androidScale = (72.0 / 108.0) * (float64(size) / 824.0)

func main() {
	dir := flag.String("o", "resources", "输出目录")
	tray := flag.String("tray", "internal/gui/desktop/tray.png", "托盘图标的路径")
	flag.Parse()
	if err := writeTray(*tray); err != nil {
		fmt.Fprintln(os.Stderr, "icon:", err)
		os.Exit(1)
	}
	for name, st := range styles {
		if err := write(filepath.Join(*dir, name), st, 1, true); err != nil {
			fmt.Fprintln(os.Stderr, "icon:", err)
			os.Exit(1)
		}
	}
	fg := filepath.Join(*dir, "icon-android-foreground.png")
	if err := write(fg, styles["icon.png"], androidScale, false); err != nil {
		fmt.Fprintln(os.Stderr, "icon:", err)
		os.Exit(1)
	}
}

// write 按配色与缩放比例画出图标，写到 path。withPlate 为假时不画底板，用于 Android
// 自适应图标的前景层。
func write(path string, st style, scale float64, withPlate bool) error {
	c := newCanvas()
	if withPlate {
		c.plate()
	}
	c.draw(st, scale, withPlate)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(f, c.img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// draw 由外向内画三个圆：每个内圆先在包着它的各层上挖出缝，再画自己。有底板时用底板
// 重铺，无底板时擦除露出透明。
func (c *canvas) draw(st style, scale float64, withPlate bool) {
	var plate *image.RGBA
	if withPlate {
		plate = image.NewRGBA(c.img.Bounds())
		copy(plate.Pix, c.img.Pix)
	}
	bottom := size/2 + (floor-size/2)*scale
	g := gap * scale
	for i, baseR := range radii {
		r := baseR * scale
		if i > 0 {
			cut := disc(size/2, bottom-r, r+g)
			if withPlate {
				c.fill(plate, []poly{cut})
			} else {
				c.erase(cut)
			}
		}
		ball := disc(size/2, bottom-r, r)
		c.fill(ramp(bottom-2*r, bottom, st.balls[i][0], st.balls[i][1]), []poly{ball})
	}
}
