package gui

import (
	"github.com/egoist/mygo/ui"
	"github.com/firede/limu"
	"github.com/firede/limu/layout"
	"github.com/firede/limu/scene"

	"github.com/gvenusleo/atlas/internal/limuui"
)

type mermaidRenderer struct {
	update   func(func())
	busy     bool
	font     string
	mono     string
	fonts    *limuui.Fonts
	themeCfg *ui.Signal[themeConfig]
	preview  *ui.Signal[*mermaidPreview]
	queueRev *ui.Signal[int]
}

// mermaidLayouts 按代码块起始行号缓存布局，供视图重新挂载时复用。
type mermaidLayouts map[int]*mermaidLayout

type mermaidLayout struct {
	source string
	fonts  *limuui.Fonts
	size   float64
	scene  *scene.Scene
	err    string
	shown  bool // 文件预览已用图表替换源码
	rev    *ui.Signal[int]
}

func (m *mermaidRenderer) layoutDiagram(
	layouts *mermaidLayouts, index int, src, font, mono string, size float64,
) *mermaidLayout {
	if m.fonts == nil || m.font != font || m.mono != mono {
		m.font, m.mono = font, mono
		m.fonts = limuui.NewFonts(font, mono)
	}
	fonts := m.fonts
	if job := (*layouts)[index]; job != nil && job.source == src && job.fonts == fonts &&
		job.size == size {
		return job
	}
	delete(*layouts, index)
	if m.busy || m.update == nil {
		return nil
	}

	// 每次只布局一张图，避免打开历史时同时处理整页图表。
	if *layouts == nil {
		*layouts = make(mermaidLayouts)
	}
	job := &mermaidLayout{
		source: src, fonts: fonts, size: size, rev: ui.NewSignal(0),
	}
	(*layouts)[index], m.busy = job, true
	update := m.update
	go func() {
		sc, err := limu.Layout(src, &layout.Options{
			Measurer: fonts, FontSize: size, NoLinks: true, NoImages: true,
		})
		update(func() {
			m.busy = false
			// 同一位置的源码变化后，旧任务的结果不再适用。
			if (*layouts)[index] == job {
				switch {
				case err != nil:
					job.err = err.Error()
				case sc == nil || sc.Width <= 0 || sc.Height <= 0:
					job.err = "图表为空或无法排版"
				default:
					job.scene = sc
				}
				bump(job.rev)
			}
			bump(m.queueRev)
		})
	}()
	return job
}
