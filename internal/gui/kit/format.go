package kit

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// CopiedFor 是点复制后按钮短暂切换为「已复制」的时长。
const CopiedFor = 1500 * time.Millisecond

// Ago 将时间格式化为紧凑的相对时间文本（<1m、5m、3h、1d、2w、1mo、1y）。
func Ago(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dw", int(d.Hours()/(7*24)))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d.Hours()/(30*24)))
	}
	return fmt.Sprintf("%dy", int(d.Hours()/(365*24)))
}

// RunTime 将运行时长或思考耗时格式化为 12s / 1m 05s / 1h 02m。
func RunTime(d time.Duration) string {
	switch sec := int(d.Seconds()); {
	case sec < 60:
		return fmt.Sprintf("%ds", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm %02ds", sec/60, sec%60)
	default:
		return fmt.Sprintf("%dh %02dm", sec/3600, sec%3600/60)
	}
}

// Truncate 按字符数截断文本，超出时补省略号。
func Truncate(str string, n int) string {
	if len(str) <= n {
		return str
	}
	count := 0
	for i := range str {
		if count == n {
			return str[:i] + "…"
		}
		count++
	}
	return str
}

// LineCount 统计文本行数。
func LineCount(str string) int {
	n := 0
	for range strings.Lines(str) {
		n++
	}
	return n
}

// FoldText 按字符数与最大行数折叠长消息文本。
func FoldText(str string, maxRunes, maxLines int) string {
	lines := limitLines(str, maxLines)
	return Truncate(lines, maxRunes)
}

func limitLines(str string, maxLines int) string {
	count := 0
	for i := range str {
		if str[i] == '\n' {
			count++
			if count >= maxLines {
				return str[:i] + "…"
			}
		}
	}
	return str
}

// RelOrAbs 在路径位于 cwd 之内时返回相对路径，否则保留绝对路径。
func RelOrAbs(cwd, p string) string {
	if cwd == "" {
		return p
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	if rel, err := filepath.Rel(cwd, p); err == nil && filepath.IsLocal(rel) {
		return rel
	}
	return p
}

// RetryNotice 格式化请求失败重试提示。
func RetryNotice(r protocol.RequestRetryUpdate) string {
	reason, _, _ := strings.Cut(r.Error, "\n")
	return fmt.Sprintf("请求失败，%d 秒后重试（第 %d/%d 次）：%s",
		int(r.Delay.Seconds()), r.Attempt, r.Max, Truncate(reason, 80))
}

// PanelLoadingSpinner 渲染居中加载指示器与文案，用于会话载入及异步面板加载态。
func PanelLoadingSpinner(label string, loader func(...loading.Options) ui.Element) {
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Gap(Space2),
	).Children(func() {
		loader(loading.Options{Size: IconMD, Color: s.Palette.TextMuted}).Label(label)
		if label != "" {
			ui.Text(label).Style(s.FontSize(UISize), s.TextColor(s.Palette.TextMuted))
		}
	})
}

// CopyActionButton 渲染消息操作栏中的复制按钮，点击后短暂切为「已复制」。
func CopyActionButton(getText func() string, size float32, showText bool) ui.Element {
	c := ui.Current()
	copied := ui.NewSignal(false)
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	glyph := func() *ui.SVG {
		if copied.Get() {
			return CheckIcon
		}
		return CopyIcon
	}
	label := func() string {
		if copied.Get() {
			return "已复制"
		}
		return "复制"
	}
	onClick := func() {
		mygo.Clipboard.WriteText(getText())
		copied.Set(true)
		if cancel != nil {
			cancel()
		}
		cancel = c.After(CopiedFor, func() { copied.Set(false) })
	}
	if showText {
		return ui.ButtonBase().Key("copy-action").Label(label).OnClick(onClick).Style(
			s.Height(size), s.Padding(0, Space2), s.Radius(RadiusSM),
			s.Align(s.Center), s.Justify(s.Center), s.Gap(Space1),
			s.Hover(s.Background(TokenFillHover)),
			s.Pressed(s.Background(TokenFillPressed)),
		).Children(func() {
			ui.Icon(glyph).Style(s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted))
			ui.Text(label).Style(s.FontSize(CaptionSize), s.TextColor(s.Palette.TextMuted))
		})
	}
	return ui.ButtonBase().Key("copy-action").Label(label).Tooltip(label).OnClick(onClick).Style(
		s.Width(size), s.Height(size), s.Radius(RadiusSM),
		s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	).Children(func() {
		ui.Icon(glyph).Style(s.FontSize(IconSM), s.TextColor(s.Palette.TextMuted))
	})
}
