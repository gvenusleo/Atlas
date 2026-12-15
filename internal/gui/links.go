package gui

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

// Markdown 里的链接：#标题 滚到本篇的标题，文件路径在文件面板里打开，网址只把 ui.SafeToOpen
// 认可的交给系统。设了 OnLink 之后 MyGo 不再自己处理任何链接，所以都在这里接。

// 链接里指向文件中某一行的两种写法，模型与 GitHub 都常用。
var (
	lineFragment = regexp.MustCompile(`^L(\d+)(?:-L?\d+)?$`) // a.go#L12、a.go#L12-L20
	lineSuffix   = regexp.MustCompile(`:(\d+)(?::(\d+))?$`)  // a.go:12、a.go:12:3
)

// useLinks 为 Markdown 选项填入链接与锚点处理。
func (a *App) useLinks(
	o *markdown.Options, anchor *ui.Signal[string], base string, getView func() *markdown.ViewElement,
) {
	o.OnLink = func(dest string) { a.followLink(anchor, base, dest, getView) }
	o.LinkMenu = func(m *ui.Menu, dest string) { a.linkMenu(m, base, dest) }
	o.CodeLink = codeLink
	if anchor != nil {
		o.Anchor = anchor.Get
	}
}

// followLink 处理点击。路径不交给系统程序打开，网址也只打开 ui.SafeToOpen 认可的，免得
// 模型写的链接运行了程序。
func (a *App) followLink(
	anchor *ui.Signal[string], base, dest string, getView func() *markdown.ViewElement,
) {
	if dest == "" {
		return // [文字]() 这样的空链接，按路径解析会落到 base 目录本身
	}
	if strings.HasPrefix(dest, "#") {
		if getView != nil {
			if view := getView(); view != nil {
				view.ScrollToAnchor(strings.TrimPrefix(dest, "#"))
				return
			}
		}
		if anchor != nil {
			anchor.Set(strings.TrimPrefix(dest, "#"))
		}
		return
	}
	if p, line, col, heading, ok := linkTarget(base, dest); ok {
		a.openLinkPath(p, line, col, heading)
		return
	}
	if !ui.SafeToOpen(dest) {
		a.showToast("不支持打开这类链接：" + dest)
		return
	}
	if err := mygo.Shell.OpenExternal(dest); err != nil {
		a.showToast("打开链接失败：" + err.Error())
	}
}

// openLinkPath 在文件面板打开链接指向的文件，定位到源码或预览。目录在文件管理器中显示。
func (a *App) openLinkPath(p string, line, col int, heading string) {
	info, err := os.Stat(p)
	if err != nil {
		a.showToast("文件不存在：" + p)
		return
	}
	if info.IsDir() {
		mygo.Shell.ShowItemInFolder(p)
		return
	}
	ch := a.current
	if ch == nil {
		return
	}
	a.showFile(ch, p)
	tb := ch.files.tabs[ch.files.active]
	if line > 0 {
		tb.showPosition(editor.Pos{Line: line - 1, Col: max(col-1, 0)})
	} else if heading != "" && isMarkdown(tb.path) {
		tb.showHeading(heading)
	}
}

// linkMenu 是链接的右键菜单：文件路径用 pathItems，其中的相对路径与文件树一样相对工作目录；
// 其余是网址的菜单项。链接的菜单取代了外面的那个，所以末尾补上选中文字的复制与全选。
func (a *App) linkMenu(m *ui.Menu, base, dest string) {
	if p, _, _, _, ok := linkTarget(base, dest); ok && a.current != nil {
		cwd := a.current.cwd
		rel := relOrAbs(cwd, p)
		if filepath.IsAbs(rel) {
			cwd = "" // 工作目录之外的路径没有相对路径，各项都用绝对路径
		}
		_, err := os.Stat(p)
		pathItems(m, cwd, rel, err == nil)
	} else {
		a.urlItems(m, dest)
	}
	m.Separator()
	m.EditItems()
}

// urlItems 是网址链接的菜单项：在浏览器中打开（不支持的协议不可选）、复制。
func (a *App) urlItems(m *ui.Menu, dest string) {
	m.Item("打开链接").Disabled(!ui.SafeToOpen(dest)).OnClick(func() {
		if err := mygo.Shell.OpenExternal(dest); err != nil {
			a.showToast("打开链接失败：" + err.Error())
		}
	})
	m.Item("复制链接").OnClick(func() {
		mygo.Clipboard.WriteText(dest)
	})
}

// codeLink 只识别带行号的文件引用，文件是否存在留到点击时检查。
func codeLink(code string) (string, bool) {
	if !strings.ContainsAny(code, ":#") || strings.ContainsAny(code, " \t\r\n") {
		return "", false
	}
	p, _, line, _ := splitLinkLocation(code)
	if p == "" || line < 1 {
		return "", false
	}
	if filepath.VolumeName(p) == "" {
		u, err := url.Parse(p)
		if err != nil || u.Scheme != "" || u.Host != "" || u.RawQuery != "" {
			return "", false
		}
	}
	if !os.IsPathSeparator(p[len(p)-1]) &&
		(filepath.Base(p) != p || editor.LanguageFor(p) != nil) {
		return code, true
	}
	return "", false
}

// splitLinkLocation 区分源码行号/列号与 Markdown 标题。路径末尾的行号优先。
func splitLinkLocation(dest string) (p, heading string, line, col int) {
	p = dest
	if m := lineSuffix.FindStringSubmatchIndex(p); m != nil {
		line, _ = strconv.Atoi(p[m[2]:m[3]])
		if m[4] >= 0 {
			col, _ = strconv.Atoi(p[m[4]:m[5]])
		}
		return p[:m[0]], "", line, col
	}
	p, heading, _ = strings.Cut(dest, "#")
	if m := lineFragment.FindStringSubmatch(heading); m != nil {
		line, _ = strconv.Atoi(m[1])
		heading = ""
	} else if decoded, err := url.PathUnescape(heading); err == nil {
		heading = decoded
	}
	if m := lineSuffix.FindStringSubmatchIndex(p); m != nil {
		line, _ = strconv.Atoi(p[m[2]:m[3]])
		if m[4] >= 0 {
			col, _ = strconv.Atoi(p[m[4]:m[5]])
		}
		p, heading = p[:m[0]], ""
	}
	return p, heading, line, col
}

// hasURIScheme 判断字符串是否以标准 URI scheme（如 http:、file:、smb:）开头。
func hasURIScheme(s string) bool {
	scheme, _, ok := strings.Cut(s, ":")
	if !ok || len(scheme) < 2 {
		return false
	}
	for i := range len(scheme) {
		c := scheme[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			continue
		}
		if i > 0 && ((c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
			continue
		}
		return false
	}
	return true
}

// linkTarget 解析文件绝对路径与定位请求。相对路径以 base 为基准，仅对带协议的 URI 做 URL 解析，
// 避免误伤包含 # 或 % 的本地文件名。
func linkTarget(base, dest string) (p string, line, col int, heading string, ok bool) {
	p, heading, line, col = splitLinkLocation(dest)
	if filepath.VolumeName(p) == "" && hasURIScheme(p) {
		u, err := url.Parse(p)
		if err != nil || (u.Scheme != "" && u.Scheme != "file") || u.Host != "" {
			return "", 0, 0, "", false
		}
		p = u.Path
		if u.Scheme == "file" && strings.HasPrefix(p, "/") &&
			filepath.VolumeName(p[1:]) != "" {
			p = p[1:]
		}
	} else if filepath.VolumeName(p) == "" && strings.Contains(p, "%") {
		if decoded, err := url.PathUnescape(p); err == nil {
			if _, statErr := os.Stat(p); statErr != nil {
				p = decoded
			}
		}
	}
	if !filepath.IsAbs(p) && base != "" {
		if !os.IsPathSeparator(base[len(base)-1]) {
			base += string(os.PathSeparator)
		}
		p = base + p
	}
	// 符号链接后面的 .. 取决于链接的目标，须先按文件系统解析。
	if filepath.Clean(p) != p {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
	}
	return p, line, col, heading, true
}
