package desktop

import (
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

func fileIcon(p string) *ui.SVG    { return kit.FileIcon(p) }
func renderFileIcon(glyph *ui.SVG) { kit.RenderFileIcon(glyph) }
