package kit

import (
	"github.com/egoist/mygo/ui"
	"github.com/firede/limu"
	"github.com/firede/limu/layout"
	"github.com/firede/limu/scene"

	"github.com/gvenusleo/atlas/internal/limuui"
)

// MermaidRenderer 串行调度后台 Mermaid 图表排版，并通过信号通知视图重绘。
type MermaidRenderer struct {
	Update    func(func())
	ThemeCfg  *ui.Signal[ThemeConfig]
	OnExpand  func(*MermaidLayout)
	QueueRev  *ui.Signal[int]
	TouchMode bool // true：移动端常显图表操作按钮并支持点图直接展开预览

	busy  bool
	font  string
	mono  string
	fonts *limuui.Fonts
}

// NewMermaidRenderer 构造 Mermaid 后台排版调度器。
func NewMermaidRenderer(
	themeCfg *ui.Signal[ThemeConfig], onExpand func(*MermaidLayout),
) *MermaidRenderer {
	return &MermaidRenderer{
		ThemeCfg: themeCfg,
		OnExpand: onExpand,
		QueueRev: ui.NewSignal(0),
	}
}

// MermaidLayouts 按代码块起始行号缓存布局，供视图重新挂载时复用。
type MermaidLayouts map[int]*MermaidLayout

// MermaidLayout 保存单张 Mermaid 图表的排版产物与状态信号。
type MermaidLayout struct {
	Source string
	Fonts  *limuui.Fonts
	Size   float64
	Scene  *scene.Scene
	Err    string
	shown  bool // 预览已用图表替换源码
	rev    *ui.Signal[int]
}

func (m *MermaidRenderer) layoutDiagram(
	layouts *MermaidLayouts, index int, src, font, mono string, size float64,
) *MermaidLayout {
	if m.fonts == nil || m.font != font || m.mono != mono {
		m.font, m.mono = font, mono
		m.fonts = limuui.NewFonts(font, mono)
	}
	fonts := m.fonts
	if job := (*layouts)[index]; job != nil && job.Source == src && job.Fonts == fonts &&
		job.Size == size {
		return job
	}
	delete(*layouts, index)
	if m.busy || m.Update == nil {
		return nil
	}

	// 每次只布局一张图，避免打开历史时同时处理整页图表。
	if *layouts == nil {
		*layouts = make(MermaidLayouts)
	}
	job := &MermaidLayout{
		Source: src, Fonts: fonts, Size: size, rev: ui.NewSignal(0),
	}
	(*layouts)[index], m.busy = job, true
	update := m.Update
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
					job.Err = err.Error()
				case sc == nil || sc.Width <= 0 || sc.Height <= 0:
					job.Err = "图表为空或无法排版"
				default:
					job.Scene = sc
				}
				if job.rev != nil {
					job.rev.Set(job.rev.Peek() + 1)
				}
			}
			if m.QueueRev != nil {
				m.QueueRev.Set(m.QueueRev.Peek() + 1)
			}
		})
	}()
	return job
}
