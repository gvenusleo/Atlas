package mobile

import (
	_ "embed"
	"log"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// 移动端内嵌 JetBrains Mono（v2.304，SIL OFL 1.1）静态等宽字体，仅用于代码与等宽文本，
// 界面与正文维持系统默认字体；缺失的中文字形与 Emoji 由系统文本引擎自动回退。
const (
	mCodeFontName   = "JetBrains Mono"
	mCodeFontFamily = mCodeFontName + ", " + kit.MonoFamily
)

//go:embed fonts/JetBrainsMono-Regular.ttf
var jetBrainsMonoRegular []byte

//go:embed fonts/JetBrainsMono-Bold.ttf
var jetBrainsMonoBold []byte

//go:embed fonts/JetBrainsMono-Italic.ttf
var jetBrainsMonoItalic []byte

//go:embed fonts/JetBrainsMono-BoldItalic.ttf
var jetBrainsMonoBoldItalic []byte

var registerEmbeddedFonts = sync.OnceFunc(func() {
	faces := [][]byte{
		jetBrainsMonoRegular,
		jetBrainsMonoBold,
		jetBrainsMonoItalic,
		jetBrainsMonoBoldItalic,
	}
	for _, data := range faces {
		if err := ui.RegisterFont(data, mCodeFontName); err != nil {
			log.Printf("atlas mobile: 注册内嵌代码字体 %s 失败：%v", mCodeFontName, err)
		}
	}
})
