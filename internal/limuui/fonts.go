// Package limuui draws limu scenes on MyGo 1.0's ui.Painter.
//
// Ported from github.com/firede/limu/limumygo (MIT License, Copyright (c) 2026 Firede)
// and Pele (MIT License, Copyright (c) 2026 kepano), adapted to MyGo 1.0 style/ui APIs.
package limuui

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/firede/limu/text"
)

// Fonts 为场景测量和绘制提供文本字体，按系统文本引擎经 ui.Shape 排版并缓存结果。
type Fonts struct {
	family, mono string

	mu       sync.Mutex
	cur, old map[shapeKey]shaped
}

const cacheSize = 4096

type shapeKey struct {
	s    string
	size float32
	face text.Face
}

type shaped struct {
	glyphs []ui.Glyph
	width  float32
}

// NewFonts 创建一组正文与等宽字体测量器。
func NewFonts(family, mono string) *Fonts {
	return &Fonts{family: family, mono: mono}
}

// DefaultFonts 使用系统默认正文与等宽字体。
var DefaultFonts = NewFonts("", "monospace")

var _ text.Measurer = (*Fonts)(nil)

// Font 返回指定字号与字形对应的 ui.Font。
func (f *Fonts) Font(size float64, face text.Face) ui.Font {
	font := ui.Font{Family: f.family, Size: float32(size)}
	if face&text.Mono != 0 {
		font.Family = f.mono
	}
	if face&text.Bold != 0 {
		font.Weight = 700
	}
	font.Italic = face&text.Italic != 0
	return font
}

// Width 实现 text.Measurer，返回单行文本在 DIP 下的排版宽度。
func (f *Fonts) Width(s string, size float64, face text.Face) float64 {
	_, w := f.Shape(s, float32(size), face)
	return float64(w)
}

// Shape 排版单行文本并返回字形列表与总宽，结果会被复用。
func (f *Fonts) Shape(s string, size float32, face text.Face) ([]ui.Glyph, float32) {
	if s == "" || !(size > 0) {
		return nil, 0
	}
	key := shapeKey{s, size, face}
	f.mu.Lock()
	r, ok := f.cur[key]
	if !ok {
		if r, ok = f.old[key]; ok {
			f.keep(key, r)
		}
	}
	f.mu.Unlock()
	if ok {
		return r.glyphs, r.width
	}
	r.glyphs = ui.Shape(s, f.Font(float64(size), face))
	for _, g := range r.glyphs {
		r.width += g.Advance
	}
	f.mu.Lock()
	f.keep(key, r)
	f.mu.Unlock()
	return r.glyphs, r.width
}

func (f *Fonts) keep(key shapeKey, r shaped) {
	if len(f.cur) >= cacheSize || f.cur == nil {
		f.old, f.cur = f.cur, make(map[shapeKey]shaped, 64)
	}
	f.cur[key] = r
}
