package kit

import (
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// PathMention 格式化指向工作区路径的 @ 引用；路径含空白、引号或 # 时自动加引号。
func PathMention(p string) string {
	if p == "" {
		return ""
	}
	if strings.ContainsAny(p, "\"#") || strings.ContainsFunc(p, unicode.IsSpace) {
		p = strconv.Quote(p)
	}
	return "@" + p
}

// NormalizeRelativePath 将目标路径规范为相对 cwd 的正斜杠路径，兼容 Unix 与 Windows 分隔符及盘符。
func NormalizeRelativePath(cwd, targetPath string) string {
	win := isWindowsRoot(cwd) || isWindowsRoot(targetPath)
	normTarget := cleanPathWithStyle(targetPath, win)
	normCwd := strings.TrimSuffix(cleanPathWithStyle(cwd, win), "/")
	if normCwd != "" {
		if samePlatformPrefix(normTarget, normCwd) {
			if len(normTarget) == len(normCwd) {
				return "."
			}
			if normTarget[len(normCwd)] == '/' {
				return normTarget[len(normCwd)+1:]
			}
		}
	}
	if filepath.IsAbs(targetPath) {
		rel := RelOrAbs(cwd, targetPath)
		if win {
			return strings.ReplaceAll(rel, "\\", "/")
		}
		return rel
	}
	return normTarget
}

// JoinWorkspacePath 按 cwd 所在平台的路径分隔符拼接相对路径，兼容 Unix 与 Windows。
func JoinWorkspacePath(cwd, rel string) string {
	if rel == "" || rel == "." {
		return cwd
	}
	if IsAbsPath(rel) || cwd == "" {
		return rel
	}
	if isWindowsRoot(cwd) {
		prefix, rest := splitWindowsRoot(cwd)
		slashRest := strings.ReplaceAll(rest, "\\", "/")
		if !strings.HasPrefix(slashRest, "/") {
			slashRest = "/" + slashRest
		}
		slashRel := strings.ReplaceAll(rel, "\\", "/")
		joined := path.Join(slashRest, slashRel)
		return prefix + strings.ReplaceAll(joined, "/", "\\")
	}
	return path.Join(cwd, rel)
}

// CleanWorkspaceRel 按 cwd 所在平台规范工作区路径，保留 Unix 文件名中的字面反斜杠。
func CleanWorkspaceRel(cwd, rel string) string {
	if isWindowsRoot(cwd) || isWindowsRoot(rel) {
		rel = strings.ReplaceAll(rel, "\\", "/")
	}
	return strings.TrimSuffix(rel, "/")
}

func isWindowsRoot(p string) bool {
	if strings.HasPrefix(p, "/") {
		return false
	}
	return hasWindowsDrive(p) || strings.HasPrefix(p, "\\\\")
}

func splitWindowsRoot(p string) (prefix, rest string) {
	if hasWindowsDrive(p) {
		return p[:2], p[2:]
	}
	if after, ok := strings.CutPrefix(p, "\\\\"); ok {
		host, tail, hasShare := strings.Cut(after, "\\")
		if !hasShare {
			return p, ""
		}
		share, tail, _ := strings.Cut(tail, "\\")
		if tail == "" {
			return "\\\\" + host + "\\" + share, ""
		}
		return "\\\\" + host + "\\" + share, "\\" + tail
	}
	return "", p
}

func cleanPathWithStyle(p string, win bool) string {
	if p == "" {
		return ""
	}
	if win {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	return path.Clean(p)
}

func samePlatformPrefix(target, cwd string) bool {
	if len(target) < len(cwd) {
		return false
	}
	if len(cwd) >= 2 && cwd[1] == ':' && len(target) >= 2 && target[1] == ':' {
		return strings.EqualFold(target[:2], cwd[:2]) && target[2:len(cwd)] == cwd[2:]
	}
	return strings.HasPrefix(target, cwd)
}

// QuotePathRef 格式化纯路径引用（相对 cwd）。
func QuotePathRef(cwd, targetPath string) string {
	return PathMention(NormalizeRelativePath(cwd, targetPath))
}

// QuoteLinesLabel 返回引用代码行或差异新侧行号的按钮文案。
func QuoteLinesLabel(start, end int) string {
	if end < start {
		start, end = end, start
	}
	if end > start {
		return fmt.Sprintf("引用 L%d-L%d", start, end)
	}
	return fmt.Sprintf("引用 L%d", start)
}

// QuoteOldLinesLabel 返回引用差异旧侧行号的按钮文案。
func QuoteOldLinesLabel(start, end int) string {
	if end < start {
		start, end = end, start
	}
	if end > start {
		return fmt.Sprintf("引用旧版 L%d-L%d", start, end)
	}
	return fmt.Sprintf("引用旧版 L%d", start)
}

// QuoteLinesRef 格式化源码或工作区新侧的行号引用（@path#Lstart[-Lend]）。
func QuoteLinesRef(cwd, targetPath string, start, end int) string {
	base := QuotePathRef(cwd, targetPath)
	if base == "" {
		return ""
	}
	if end < start && end > 0 {
		start, end = end, start
	}
	if start <= 0 {
		return base
	}
	if end > start {
		return fmt.Sprintf("%s#L%d-L%d", base, start, end)
	}
	return fmt.Sprintf("%s#L%d", base, start)
}

// QuoteOldLinesRef 格式化差异旧侧的行号引用。
func QuoteOldLinesRef(cwd, targetPath string, start, end int) string {
	base := QuotePathRef(cwd, targetPath)
	if base == "" {
		return ""
	}
	if end < start && end > 0 {
		start, end = end, start
	}
	if start <= 0 {
		return base
	}
	if end > start {
		return fmt.Sprintf("%s（旧版 L%d-L%d）", base, start, end)
	}
	return fmt.Sprintf("%s（旧版 L%d）", base, start)
}

// QuoteCommitLinesRef 格式化历史提交的行号引用。
func QuoteCommitLinesRef(cwd, targetPath, shortHash string, start, end int) string {
	base := QuotePathRef(cwd, targetPath)
	if base == "" {
		return ""
	}
	if end < start && end > 0 {
		start, end = end, start
	}
	if start <= 0 {
		return base
	}
	tag := "提交"
	if shortHash != "" {
		tag = "提交 " + shortHash
	}
	if end > start {
		return fmt.Sprintf("%s（%s L%d-L%d）", base, tag, start, end)
	}
	return fmt.Sprintf("%s（%s L%d）", base, tag, start)
}

// CompactTree 保存单支目录压缩后的树形结构：目录节点键统一以 "/" 结尾，避免与同名文件冲突。
type CompactTree struct {
	Roots  []string
	Kids   map[string][]string
	Labels map[string]string
	Order  []string // 按树序展开后的全部叶子文件路径
}

// IsDirNode 报告压缩树节点键是否为目录。
func IsDirNode(item string) bool { return strings.HasSuffix(item, "/") }

// DirNodeKey 构造目录节点键。
func DirNodeKey(dir string) string { return dir + "/" }

// BuildCompactTree 将一组相对路径构建为单支目录压缩且按目录优先、名称不区分大小写排序的树。
func BuildCompactTree(paths []string) CompactTree {
	rawKids, rawTop := buildRawTree(paths)
	t := CompactTree{
		Kids:   map[string][]string{},
		Labels: map[string]string{},
	}
	top := make([]string, 0, len(rawTop))
	for _, item := range rawTop {
		top = append(top, t.compactNode(rawKids, item))
	}
	t.sortNodes(top)
	t.appendLeaves(t.Roots)
	return t
}

func buildRawTree(paths []string) (rawKids map[string][]string, rawTop []string) {
	rawKids = map[string][]string{}
	linked := map[string]bool{}
	for _, p := range paths {
		// 更改路径由 Git 与工作区引擎统一以 "/" 分隔，不改写反斜杠以保留 POSIX 字面文件名。
		item := path.Clean(p)
		if item == "" || item == "." || item == "/" {
			continue
		}
		for !linked[item] {
			linked[item] = true
			dir := path.Dir(strings.TrimSuffix(item, "/"))
			if dir == "." || dir == "/" {
				rawTop = append(rawTop, item)
				break
			}
			key := DirNodeKey(dir)
			rawKids[key] = append(rawKids[key], item)
			item = key
		}
	}
	return rawKids, rawTop
}

func (t *CompactTree) compactNode(rawKids map[string][]string, node string) string {
	if !IsDirNode(node) {
		return node
	}
	cur, label := node, path.Base(strings.TrimSuffix(node, "/"))
	kids := rawKids[cur]
	for len(kids) == 1 && IsDirNode(kids[0]) {
		cur = kids[0]
		label += "/" + path.Base(strings.TrimSuffix(cur, "/"))
		kids = rawKids[cur]
	}
	t.Labels[cur] = label
	out := make([]string, 0, len(kids))
	for _, k := range kids {
		out = append(out, t.compactNode(rawKids, k))
	}
	t.Kids[cur] = out
	return cur
}

func (t *CompactTree) sortNodes(top []string) {
	byName := func(x, y string) int {
		if dx, dy := IsDirNode(x), IsDirNode(y); dx != dy {
			if dx {
				return -1
			}
			return 1
		}
		lx, ly := t.NodeLabel(x), t.NodeLabel(y)
		return cmp.Or(cmp.Compare(strings.ToLower(lx), strings.ToLower(ly)), cmp.Compare(x, y))
	}
	slices.SortFunc(top, byName)
	t.Roots = top
	for items := range maps.Values(t.Kids) {
		slices.SortFunc(items, byName)
	}
}

// NodeLabel 返回树节点展示文本（压缩目录返回合并段，叶子返回文件名）。
func (t CompactTree) NodeLabel(item string) string {
	if label, ok := t.Labels[item]; ok {
		return label
	}
	return path.Base(strings.TrimSuffix(item, "/"))
}

func (t *CompactTree) appendLeaves(items []string) {
	for _, item := range items {
		if IsDirNode(item) {
			t.appendLeaves(t.Kids[item])
		} else {
			t.Order = append(t.Order, item)
		}
	}
}

// CSV 解析上限：超限部分在预览中截断，源码视图仍保留完整内容。
const (
	CSVMaxRows = 2000
	CSVMaxCols = 64
)

// CSVTable 是解析后的 CSV/TSV 表格数据。
type CSVTable struct {
	Head    []string
	Rows    [][]string
	Err     string
	RowsCut bool
	ColsCut bool
}

// CSVComma 返回 CSV 或 TSV 的字段分隔符。
func CSVComma(p string) rune {
	if strings.ToLower(filepath.Ext(p)) == ".tsv" {
		return '\t'
	}
	return ','
}

// ParseCSV 把 CSV/TSV 文本解析为表格，自动去除 UTF-8 BOM 并宽容处理行宽与引号。
func ParseCSV(text string, comma rune) CSVTable {
	var table CSVTable
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
	for {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			return table
		}
		if err != nil {
			table.Err = err.Error()
			return table
		}
		if table.Head == nil {
			if len(record) > CSVMaxCols {
				record = record[:CSVMaxCols]
				table.ColsCut = true
			}
			table.Head = record
			continue
		}
		if len(table.Rows) == CSVMaxRows {
			table.RowsCut = true
			return table
		}
		if len(record) > CSVMaxCols {
			record = record[:CSVMaxCols]
			table.ColsCut = true
		}
		table.Rows = append(table.Rows, record)
	}
}

// Width 返回表头与所有数据行的最大列数。
func (t CSVTable) Width() int {
	n := len(t.Head)
	for _, row := range t.Rows {
		n = max(n, len(row))
	}
	return n
}

// Cell 返回第 row 行第 col 列的文本，越界时返回空字符串。
func (t CSVTable) Cell(row, col int) string {
	if row < 0 || row >= len(t.Rows) || col < 0 || col >= len(t.Rows[row]) {
		return ""
	}
	return t.Rows[row][col]
}

// Order 返回按指定列排序后的行号序列（数字列按数值比较，混合列按字典序比较）。
func (t CSVTable) Order(col int, descending bool) []int {
	order := make([]int, len(t.Rows))
	for i := range order {
		order[i] = i
	}
	if col < 0 {
		return order
	}
	if vals, ok := t.parseNumbers(col); ok {
		if vals == nil {
			return order
		}
		slices.SortStableFunc(order, func(a, b int) int {
			n := cmp.Compare(vals[a], vals[b])
			if descending {
				return -n
			}
			return n
		})
		return order
	}
	slices.SortStableFunc(order, func(a, b int) int {
		n := strings.Compare(t.Cell(a, col), t.Cell(b, col))
		if descending {
			return -n
		}
		return n
	})
	return order
}

func (t CSVTable) parseNumbers(col int) ([]float64, bool) {
	var vals []float64
	for i := range t.Rows {
		s := strings.TrimSpace(t.Cell(i, col))
		if s == "" {
			if vals != nil {
				vals[i] = math.Inf(-1)
			}
			continue
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
		if vals == nil {
			vals = make([]float64, len(t.Rows))
			for j := range i {
				vals[j] = math.Inf(-1)
			}
		}
		vals[i] = v
	}
	return vals, true
}

// Note 返回表格解析失败或截断的中文提示。
func (t CSVTable) Note() string {
	switch {
	case t.Err != "":
		return "无法解析为表格：" + t.Err + "，可以查看源码"
	case t.RowsCut && t.ColsCut:
		return fmt.Sprintf("表格只显示前 %d 行、每行前 %d 列", CSVMaxRows, CSVMaxCols)
	case t.RowsCut:
		return fmt.Sprintf("表格只显示前 %d 行", CSVMaxRows)
	case t.ColsCut:
		return fmt.Sprintf("每行只显示前 %d 列", CSVMaxCols)
	}
	return ""
}
