package kit

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// NewMarkdownTheme 构造跨端一致的 Markdown 排版主题。
func NewMarkdownTheme(fontSize, codeSize float32) *markdown.Theme {
	return &markdown.Theme{
		FontSize:     fontSize,
		CodeSize:     codeSize / fontSize,
		LineHeight:   1.6,
		BlockSpacing: 0.7,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.55, Weight: 600, Rule: true},
			{Size: 1.35, Weight: 600, Rule: true},
			{Size: 1.15, Weight: 600},
			{Size: 1.0, Weight: 600},
			{Size: 0.95, Weight: 600},
			{Size: 0.9, Weight: 600},
		},
	}
}

// InitMarkdownOptions 初始化带逐字流式显现、美元符号公式与 frontmatter 的共享 Markdown 选项。
// 接收指针而非值返回，避免拷贝 markdown.Options 内部的 sync.Map。
func InitMarkdownOptions(
	o *markdown.Options, fontSize, codeSize float32, math *MathRenderer,
) {
	o.Theme = NewMarkdownTheme(fontSize, codeSize)
	o.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter}
	o.Extensions = parser.Default | parser.ExtDollarMath
	o.EnableFrontmatter()
	math.Bind(o)
}

// CloneMarkdownOptions 为单个 Markdown 视图生成独立的选项副本并绑定当前配色与代码字体。
func CloneMarkdownOptions(
	base *markdown.Options, palette, codeFont string,
) *markdown.Options {
	var mdTheme *markdown.Theme
	if base.Theme != nil {
		th := *base.Theme
		th.Link = s.Palette.Accent
		th.CodeColors = MarkdownCodeColors(SchemeByID(palette))
		if codeFont != "" {
			th.CodeFont = codeFont
		}
		mdTheme = &th
	}
	o := &markdown.Options{
		Theme:              mdTheme,
		Extensions:         base.Extensions,
		PreserveLineBreaks: base.PreserveLineBreaks,
		Math:               base.Math,
		InlineMath:         base.InlineMath,
		Reveal:             base.Reveal,
		ShareSelection:     base.ShareSelection,
	}
	o.EnableFrontmatter()
	return o
}

// IsSafeExternalURL 判断链接是否为允许交由系统打开的安全协议（http/https/mailto）。
func IsSafeExternalURL(dest string) bool {
	lower := strings.ToLower(strings.TrimSpace(dest))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:")
}

// IsImageParagraph 沿用 MyGo 对纯图片段落的判定，混有文字的段落交给默认渲染器。
func IsImageParagraph(in []parser.Inline) bool {
	hasImage := false
	for i := 0; i < len(in); i = in[i].Next {
		switch n := in[i]; n.Kind {
		case parser.Image:
			hasImage = true
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return hasImage
}
