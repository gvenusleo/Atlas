package desktop

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// Markdown 里的链接：#标题 返回 false 交回 MyGo 仅滚动当前视图，文件路径在文件面板里
// 打开，网址只把 ui.SafeToOpen 认可的交给系统，其余返回 true 拦下并提示。

// useLinks 为 Markdown 选项填入链接、锚点与选区右键菜单处理。
func (a *App) useLinks(o *markdown.Options, anchor *ui.Signal[string], base string) {
	o.OnLink = func(dest string) bool { return a.followLink(base, dest) }
	o.LinkMenu = func(m *ui.Menu, dest string) { a.linkMenu(m, base, dest) }
	o.Menu = func(m *ui.Menu, selection string) {
		if strings.TrimSpace(selection) == "" {
			return
		}
		m.Separator()
		m.Item("引用到对话").OnClick(func() {
			a.quoteMarkdownToComposer(a.current, selection)
		})
	}
	o.CodeLink = kit.CodeLink
	if anchor != nil {
		o.Anchor = anchor.Get
	}
}

// followLink 处理点击。复用 kit 共享分流规则：页内锚点交回 MyGo，本地路径打开文件面板，
// 网址只打开 ui.SafeToOpen 认可的，免得模型写的链接运行了程序。
func (a *App) followLink(base, dest string) bool {
	return kit.FollowMarkdownLink(
		dest,
		func(d string) (kit.LinkTarget, bool) {
			p, line, col, heading, ok := linkTarget(base, d)
			if !ok {
				return kit.LinkTarget{}, false
			}
			return kit.LinkTarget{Path: p, Line: line, Col: col, Heading: heading}, true
		},
		func(t kit.LinkTarget) {
			a.openLinkPath(t.Path, t.Line, t.Col, t.Heading)
		},
		a.showToast,
	)
}

// openLinkPath 在文件面板打开链接指向的文件，定位到源码或预览。目录在文件管理器中显示。
func (a *App) openLinkPath(p string, line, col int, heading string) {
	info, err := os.Stat(p)
	if err != nil {
		a.showToast("文件不存在：" + p)
		return
	}
	if info.IsDir() {
		a.revealItem(p)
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
		a.pathItems(m, cwd, rel, err == nil)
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

// linkTarget 解析本地文件绝对路径与定位请求，在 kit 共享解析之上补充本地符号链接展开。
func linkTarget(base, dest string) (p string, line, col int, heading string, ok bool) {
	target, ok := kit.ParseLinkTarget(base, dest, func(raw string) bool {
		_, err := os.Stat(raw)
		return err == nil
	})
	if !ok {
		return "", 0, 0, "", false
	}
	p = target.Path
	// 符号链接后面的 .. 取决于链接的目标，须先按文件系统解析。
	if filepath.Clean(p) != p {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
	}
	return p, target.Line, target.Col, target.Heading, true
}
