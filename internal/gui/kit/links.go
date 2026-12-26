package kit

import (
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 链接里指向文件中某一行的两种写法，模型与 GitHub 都常用。
var (
	lineFragment = regexp.MustCompile(`^L(\d+)(?:-L?\d+)?$`) // a.go#L12、a.go#L12-L20
	lineSuffix   = regexp.MustCompile(`:(\d+)(?::(\d+))?$`)  // a.go:12、a.go:12:3
)

// LinkTarget 表示解析后的文件跳转目标与可选定位请求。
type LinkTarget struct {
	Path    string // 拼接 base 后的路径（相对或绝对，保留原始斜杠与 .. 供调用方决定是否解符号链接）
	Line    int    // 1 起始行号，0 表示未指定
	Col     int    // 1 起始列号，0 表示未指定
	Heading string // Markdown 标题锚点（已解码）
}

// FollowMarkdownLink 统一处理 Markdown 链接点击分流：
// 空链接拦截；页内 #锚点返回 false 交回 MyGo 原生滚动当前视图；
// 文件路径交给 onFile；不安全协议拦截并提示；安全外链由系统打开。
func FollowMarkdownLink(
	dest string,
	resolve func(string) (LinkTarget, bool),
	onFile func(LinkTarget),
	onToast func(string),
) bool {
	if dest == "" {
		return true // [文字]() 这样的空链接，按路径解析会落到 base 目录本身
	}
	if strings.HasPrefix(dest, "#") {
		return false
	}
	if resolve != nil {
		if target, ok := resolve(dest); ok {
			if onFile != nil {
				onFile(target)
			}
			return true
		}
	}
	if !ui.SafeToOpen(dest) {
		if onToast != nil {
			onToast("不支持打开这类链接：" + dest)
		}
		return true
	}
	if err := mygo.Shell.OpenExternal(dest); err != nil && onToast != nil {
		onToast("打开链接失败：" + err.Error())
	}
	return true
}

// CodeLink 只识别带行号的文件引用，文件是否存在留到点击时检查。
func CodeLink(code string) (string, bool) {
	if !strings.ContainsAny(code, ":#") || strings.ContainsAny(code, " \t\r\n") {
		return "", false
	}
	p, _, line, _ := splitLinkLocation(code)
	if p == "" || line < 1 {
		return "", false
	}
	if !hasWindowsDrive(p) {
		u, err := url.Parse(p)
		if err != nil || u.Scheme != "" || u.Host != "" || u.RawQuery != "" {
			return "", false
		}
	}
	if !isPathSep(p[len(p)-1]) &&
		(strings.ContainsAny(p, "/\\") || editor.LanguageFor(p) != nil) {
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

// ParseLinkTarget 解析文件路径与定位请求；仅对带协议的 URI 做 URL 解析，避免误伤含 # 或 % 的文件名。
// exists 非空时（本地场景），仅在原路径不存在时对 %xx 片段做解码；exists 为空时直接解码。
func ParseLinkTarget(base, dest string, exists func(string) bool) (LinkTarget, bool) {
	p, heading, line, col := splitLinkLocation(dest)
	if !hasWindowsDrive(p) && hasURIScheme(p) {
		u, err := url.Parse(p)
		if err != nil || (u.Scheme != "" && u.Scheme != "file") || u.Host != "" {
			return LinkTarget{}, false
		}
		p = u.Path
		if u.Scheme == "file" && strings.HasPrefix(p, "/") && hasWindowsDrive(p[1:]) {
			p = p[1:]
		}
	} else if !hasWindowsDrive(p) && strings.Contains(p, "%") {
		if decoded, err := url.PathUnescape(p); err == nil {
			if exists == nil || !exists(p) {
				p = decoded
			}
		}
	}
	if p == "" {
		return LinkTarget{}, false
	}
	p = joinBasePath(base, p)
	return LinkTarget{
		Path:    p,
		Line:    line,
		Col:     col,
		Heading: heading,
	}, true
}

// LinkBaseDir 计算文档文件所在目录，用作该文档内相对链接的解析基准。
func LinkBaseDir(cwd, filePath string) string {
	if filePath == "" {
		return cwd
	}
	full := joinBasePath(cwd, filePath)
	slash := strings.ReplaceAll(full, "\\", "/")
	dir := path.Dir(slash)
	if dir == "." {
		return cwd
	}
	if strings.Contains(cwd, "\\") && !strings.HasPrefix(dir, "/") {
		return strings.ReplaceAll(dir, "/", "\\")
	}
	return dir
}

// joinBasePath 按 base 的路径分隔符风格拼接相对路径，保留 .. 以便本地调用方先解符号链接。
func joinBasePath(base, rel string) string {
	if IsAbsPath(rel) || base == "" {
		return rel
	}
	sep := "/"
	if strings.Contains(base, "\\") {
		sep = "\\"
	}
	if !isPathSep(base[len(base)-1]) {
		base += sep
	}
	return base + rel
}

// IsAbsPath 按跨平台规则报告路径是否为绝对路径（兼容 Unix 根路径、Windows 盘符与 UNC 路径）。
func IsAbsPath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\\\") {
		return true
	}
	return hasWindowsDrive(p) && (len(p) == 2 || isPathSep(p[2]))
}

func hasWindowsDrive(p string) bool {
	return len(p) >= 2 &&
		((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) &&
		p[1] == ':'
}

func isPathSep(b byte) bool {
	return b == '/' || b == '\\'
}
