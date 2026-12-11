package gui

import (
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	bodyRunes   = 4000
	outputRunes = 20000
	panelHeight = 280
)

var codeFont = ui.Font{Family: monoFamily, Size: codeSize}

var toolVerbs = map[string][2]string{
	"shell":     {"已运行", "正在运行"},
	"read":      {"已读取", "正在读取"},
	"write":     {"已写入", "正在写入"},
	"create":    {"已创建", "正在创建"},
	"overwrite": {"已覆盖", "正在覆盖"},
	"edit":      {"已编辑", "正在编辑"},
}

var toolKindVerbs = map[protocol.ToolKind][2]string{
	protocol.ToolRead:    {"已读取", "正在读取"},
	protocol.ToolEdit:    {"已编辑", "正在编辑"},
	protocol.ToolDelete:  {"已删除", "正在删除"},
	protocol.ToolMove:    {"已移动", "正在移动"},
	protocol.ToolSearch:  {"已搜索", "正在搜索"},
	protocol.ToolExecute: {"已运行", "正在运行"},
	protocol.ToolThink:   {"已思考", "正在思考"},
	protocol.ToolFetch:   {"已获取", "正在获取"},
}

type toolArgs struct {
	Command string `json:"command"`
	Path    string `json:"path"`
	Content string `json:"content"`
	Offset  int    `json:"offset"`
	Limit   int    `json:"limit"`
	Edits   []struct {
		OldText string `json:"oldText"`
		NewText string `json:"newText"`
	} `json:"edits"`
}

type callView struct {
	src            string
	args           toolArgs
	edits          []editDiff
	starts         []int
	overwrote      bool
	old            *string
	window         protocol.ReadDetails
	added, removed int
	code           *editor.State
	diffs          []*editor.DiffState
}

func (it *item) isBuiltinTool() bool {
	if it.external {
		return false
	}
	_, ok := toolVerbs[it.tool]
	return ok
}

func (it *item) view() *callView {
	if it.call != nil && it.call.src == it.args {
		return it.call
	}
	v := &callView{src: it.args}
	if json.Unmarshal([]byte(it.args), &v.args) != nil {
		v.args = toolArgs{}
	}
	if it.isBuiltinTool() {
		switch it.tool {
		case "read":
			v.window = it.decoded[protocol.ReadDetails]()
		case "write":
			v.added = lineCount(v.args.Content)
			details := it.decoded[protocol.WriteDetails]()
			v.overwrote, v.old = details.Overwrote, details.Old
			if v.old != nil {
				d := fileDiff(v.args.Path, *v.old, v.args.Content)
				v.diffs = []*editor.DiffState{d}
				v.added, v.removed = d.Stats()
			}
		case "edit":
			for _, e := range v.args.Edits {
				d := diffEdit(e.OldText, e.NewText)
				v.edits = append(v.edits, d)
				v.added, v.removed = v.added+d.added, v.removed+d.removed
			}
			v.starts = it.decoded[protocol.EditDetails]().Starts
		}
	} else {
		for _, td := range it.toolDiffs {
			oldText := ""
			if td.OldText != nil {
				oldText = *td.OldText
			}
			d := fileDiff(td.Path, oldText, td.NewText)
			v.diffs = append(v.diffs, d)
			a, r := d.Stats()
			v.added, v.removed = v.added+a, v.removed+r
		}
	}
	it.call = v
	return v
}

func (it *item) decoded[T any]() (v T) {
	if len(it.details) > 0 {
		_ = json.Unmarshal(it.details, &v)
	}
	return v
}

func (it *item) verbKey() string {
	if !it.isBuiltinTool() {
		return otherKey
	}
	if it.tool != "write" || len(it.details) == 0 {
		return it.tool
	}
	if it.view().overwrote {
		return "overwrite"
	}
	return "create"
}

func (it *item) stats() (added, removed int) {
	v := it.view()
	if it.failed || it.verbKey() == "overwrite" && v.old == nil {
		return 0, 0
	}
	return v.added, v.removed
}

func lineCount(s string) int {
	n := 0
	for range strings.Lines(s) {
		n++
	}
	return n
}

func (it *item) title() (verb, subject, tip string) {
	v := it.view()
	if !it.isBuiltinTool() {
		verbs, hasKind := toolKindVerbs[it.toolKind]
		if !hasKind {
			verbs = [2]string{"已调用", "正在调用"}
		}
		verb = verbs[0]
		if !it.done {
			verb = verbs[1]
		}
		if it.titleText != "" {
			return verb, truncate(it.titleText, 64), it.titleText
		}
		return verb, it.tool, it.tool
	}
	verbs := toolVerbs[it.verbKey()]
	verb = verbs[0]
	if !it.done {
		verb = verbs[1]
	}
	switch it.tool {
	case "shell":
		if cmd := strings.TrimSpace(v.args.Command); cmd != "" {
			firstLine, _, _ := strings.Cut(cmd, "\n")
			subject, tip = truncate(firstLine, 48), cmd
		}
	case "read", "write", "edit":
		if v.args.Path != "" {
			subject, tip = filepath.Base(v.args.Path), v.args.Path
		}
	}
	return verb, subject, tip
}

// stepGroup 构建一组连续的思考与工具调用；默认折叠，由用户手动展开或收起。
func (a *App) stepGroup(c *ui.Context, t *ui.Theme, items []*item) {
	if len(items) == 1 {
		a.stepRow(c, t, items[0], false)
		return
	}
	label, added, removed := groupSummary(items)
	expandable(c, t, &items[0].shown, label, false, func() {
		ui.Text(c, label).FontSize(uiSize).TextColor(t.TextMuted).SingleLine()
		if added+removed > 0 {
			diffPill(c, t, added, removed)
		}
	}, func() {
		ui.Column(c).Margin(space1, 0, 0).Radius(radiusMD).
			Border(1, borderSubtle(t)).Clip().
			Children(func() {
				for i, it := range items {
					row := ui.Column(c.Key(it.id))
					if i > 0 {
						row.BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t))
					}
					row.Children(func() { a.stepRow(c, t, it, true) })
				}
			})
	})
}

func (a *App) stepRow(c *ui.Context, t *ui.Theme, it *item, card bool) {
	if it.kind == itemThinking {
		a.thinkStep(c, t, it, card)
		return
	}
	a.toolStep(c, t, it, card)
}

func (a *App) thinkStep(c *ui.Context, t *ui.Theme, it *item, card bool) {
	if !it.done && !it.startedAt.IsZero() {
		d := time.Since(it.startedAt)
		c.After(time.Second - d%time.Second)
	}
	label := thinkingLabel(it)
	expandable(c, t, &it.open, label, card, func() {
		ui.Text(c, label).FontSize(uiSize).TextColor(t.TextMuted).SingleLine()
	}, func() {
		scrolledPanelBody(c, t, card, func() { a.showItemMarkdown(c, it) })
	})
}

func (a *App) toolStep(c *ui.Context, t *ui.Theme, it *item, card bool) {
	verb, subject, tip := it.title()
	added, removed := it.stats()
	expandable(c, t, &it.open, strings.TrimSpace(verb+" "+subject), card, func() {
		ui.Text(c, verb).FontSize(uiSize).TextColor(t.TextMuted).SingleLine()
		if subject != "" {
			ui.Text(c, subject).FontSize(uiSize).SingleLine().Tooltip(tip)
		}
		if added+removed > 0 {
			diffPill(c, t, added, removed)
		}
		if it.failed {
			ui.Text(c, "失败").FontSize(uiSize).TextColor(t.Danger).SingleLine()
		}
	}, func() {
		panelBody(c, t, card, func() { a.toolDetail(c, t, it) })
	})
}

func panelBody(c *ui.Context, t *ui.Theme, card bool, fn func()) {
	if card {
		ui.Column(c).Padding(0, space3, space3).Children(fn)
		return
	}
	ui.Column(c).Margin(space1, 0, 0).Padding(space3).Radius(radiusMD).
		Border(1, borderSubtle(t)).Clip().Children(fn)
}

func scrolledPanelBody(c *ui.Context, t *ui.Theme, card bool, fn func()) {
	inner := func() {
		padTop := float32(space3)
		if card {
			padTop = 0
		}
		ui.Column(c).Padding(padTop, space4, space3, space3).Children(fn)
	}
	if card {
		scrolled(c, inner)
		return
	}
	ui.Column(c).Margin(space1, 0, 0).Radius(radiusMD).
		Border(1, borderSubtle(t)).Clip().Children(func() { scrolled(c, inner) })
}

func scrolled(c *ui.Context, fn func()) {
	ui.Scroll(c).MaxHeight(panelHeight).Children(fn)
}

func expandable(
	c *ui.Context, t *ui.Theme, open *bool, label string, card bool, head, body func(),
) {
	p := ui.CollapsibleBase(c, open)
	tr := p.Trigger.AlignItems(ui.Center).Gap(space1 + 2).Label(label)
	if card {
		tr.Padding(space2, space3)
		if tr.Hovered() {
			tr.Background(fillSubtle(t))
		}
	} else {
		tr.AlignSelf(ui.Start).Padding(space1/2, 0)
	}
	tr.Children(func() {
		head()
		ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).
			Rotate(90 * p.Progress())
	})
	p.Panel(body)
}

const (
	thinkingKey = "thinking"
	otherKey    = "other"
)

type tally struct {
	key     string
	n       int
	running int
	failed  int
	files   []string
}

func (g tally) phrase() string {
	verbs := toolVerbs[g.key]
	verb := verbs[0]
	if g.running > 0 {
		verb = verbs[1]
	}
	var s string
	switch {
	case g.key == thinkingKey && g.running > 0:
		return "思考中"
	case g.key == thinkingKey:
		return "已思考"
	case g.key == otherKey && g.running > 0:
		s = fmt.Sprintf("正在调用 %d 个工具", g.n)
	case g.key == otherKey:
		s = fmt.Sprintf("已调用 %d 个工具", g.n)
	case g.key == "shell":
		s = fmt.Sprintf("%s %d 个命令", verb, g.n)
	case len(g.files) == 1:
		s = verb + " " + filepath.Base(g.files[0])
	default:
		s = fmt.Sprintf("%s %d 个文件", verb, max(len(g.files), g.n))
	}
	if g.failed > 0 {
		s += fmt.Sprintf("（%d 个失败）", g.failed)
	}
	return s
}

func groupSummary(items []*item) (label string, added, removed int) {
	var tallies []tally
	for _, it := range items {
		a, r := it.stats()
		added, removed = added+a, removed+r
		key := it.verbKey()
		if _, known := toolVerbs[key]; !known {
			key = otherKey
		}
		if it.kind == itemThinking {
			key = thinkingKey
		}
		i := slices.IndexFunc(tallies, func(g tally) bool { return g.key == key })
		if i < 0 {
			tallies = append(tallies, tally{key: key})
			i = len(tallies) - 1
		}
		g := &tallies[i]
		g.n++
		if !it.done {
			g.running++
		}
		if it.failed {
			g.failed++
		}
		if path := it.view().args.Path; path != "" && !slices.Contains(g.files, path) {
			g.files = append(g.files, path)
		}
	}
	phrases := make([]string, len(tallies))
	for i, g := range tallies {
		phrases[i] = g.phrase()
	}
	return strings.Join(phrases, "，"), added, removed
}

const badgeHeight = controlHeightSM - space1

func diffPill(c *ui.Context, t *ui.Theme, added, removed int) {
	ui.Row(c).Height(badgeHeight).Shrink(0).Radius(radiusXS).Clip().Children(func() {
		ui.Row(c).Height(badgeHeight).AlignItems(ui.Center).Padding(0, space1+2).
			Background(pillBg(t.Success)).Children(func() {
			ui.Text(c, fmt.Sprintf("+%d", added)).FontSize(captionSize).TextColor(t.Success).
				SingleLine()
		})
		ui.Row(c).Height(badgeHeight).AlignItems(ui.Center).Padding(0, space1+2).
			Background(pillBg(t.Danger)).Children(func() {
			ui.Text(c, fmt.Sprintf("−%d", removed)).FontSize(captionSize).TextColor(t.Danger).
				SingleLine()
		})
	})
}

func note(c *ui.Context, text string, size float32, color ui.Color) {
	ui.Text(c, text).Selectable().FontSize(size).TextColor(color)
}

func thinkingLabel(it *item) string {
	var d time.Duration
	if !it.startedAt.IsZero() {
		end := it.endedAt
		if end.IsZero() || !it.done {
			end = time.Now()
		}
		d = max(0, end.Sub(it.startedAt))
	}
	sec := int(d.Seconds())
	if !it.done {
		if sec > 0 {
			return fmt.Sprintf("思考中 %ds", sec)
		}
		return "思考中"
	}
	if sec > 0 {
		return fmt.Sprintf("已思考 %ds", sec)
	}
	return "已思考"
}

func location(cwd, tool string, v *callView) string {
	path := relOrAbs(cwd, v.args.Path)
	w := v.window
	if tool == "read" && w.Start >= 1 && w.End >= w.Start && (w.Start > 1 || w.End < w.Total) {
		path += fmt.Sprintf(":%d", w.Start)
		if w.End > w.Start {
			path += fmt.Sprintf("-%d", w.End)
		}
	}
	return path
}

func (a *App) toolDetail(c *ui.Context, t *ui.Theme, it *item) {
	v := it.view()
	ui.Column(c).Gap(space2).Children(func() {
		builtin := it.isBuiltinTool()
		showDiffs := !builtin && !it.failed && len(it.pictures) == 0 && len(v.diffs) > 0
		diffLines := a.toolLocationHeader(c, t, it, v, builtin, showDiffs)
		switch {
		case it.failed && (!builtin || it.tool != "shell"):
		case builtin && it.tool == "shell":
			shellCommand(c, t, v)
		case len(it.pictures) > 0 && (!builtin || it.tool == "read"):
			a.picturePreview(c, t, it)
		case builtin && it.tool == "read":
			fileContent(c, t, it, v)
		case builtin && it.verbKey() == "overwrite":
			overwritten(c, t, v)
		case builtin && (it.tool == "write" || it.tool == "edit"):
			diffBody(c, t, it, v)
		case showDiffs:
			a.toolDiffsBody(c, t, it, v, diffLines)
		default:
			if it.args != "" {
				note(c, truncate(it.args, bodyRunes), captionSize, t.TextMuted)
			}
		}
		if it.result != "" && (it.failed || (builtin && it.tool == "shell") || !builtin) {
			color := t.Text
			if it.failed && (!builtin || it.tool != "shell") {
				color = t.Danger
			}
			shellOutput(c, truncate(it.result, outputRunes), color)
		}
	})
}

func resolveToolPath(cwd, path string) string {
	if !filepath.IsAbs(path) && cwd != "" {
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

func toolPathLabel(cwd, path string, line int) string {
	label := relOrAbs(cwd, path)
	if line > 0 {
		return fmt.Sprintf("%s:%d", label, line)
	}
	return label
}

func (a *App) toolLocationHeader(
	c *ui.Context, t *ui.Theme, it *item, v *callView, builtin, showDiffs bool,
) map[string]int {
	cwd := a.current.cwd
	if builtin && v.args.Path != "" {
		path := location(cwd, it.tool, v)
		line := 0
		if it.tool == "read" && v.window.Start >= 1 {
			line = v.window.Start
		}
		a.toolPathButton(c.Key("open-path"), t, path, resolveToolPath(cwd, v.args.Path), line)
		return nil
	}
	if len(it.locations) == 0 {
		return nil
	}
	var diffPaths map[string]bool
	var diffLines map[string]int
	if showDiffs {
		diffPaths = make(map[string]bool, len(it.toolDiffs))
		for i := range min(len(v.diffs), len(it.toolDiffs)) {
			if p := it.toolDiffs[i].Path; p != "" {
				diffPaths[resolveToolPath(cwd, p)] = true
			}
		}
	}
	var locs []protocol.ToolLocation
	for _, loc := range it.locations {
		target := resolveToolPath(cwd, loc.Path)
		if diffPaths[target] {
			// diff 块上方会渲染该文件路径，把首个行号转交过去，避免与顶部 locations 重复。
			if loc.Line == 0 || diffLines[target] == loc.Line {
				continue
			}
			if diffLines[target] == 0 {
				if diffLines == nil {
					diffLines = make(map[string]int)
				}
				diffLines[target] = loc.Line
				continue
			}
		}
		locs = append(locs, loc)
	}
	if len(locs) == 0 {
		return diffLines
	}
	ui.Row(c).Wrap().Gap(space1).Children(func() {
		for i, loc := range locs {
			a.toolPathButton(
				c.Key(fmt.Sprintf("open-loc-%d", i)), t,
				toolPathLabel(cwd, loc.Path, loc.Line),
				resolveToolPath(cwd, loc.Path), loc.Line,
			)
		}
	})
	return diffLines
}

func (a *App) toolDiffsBody(
	c *ui.Context, t *ui.Theme, it *item, v *callView, diffLines map[string]int,
) {
	cwd := a.current.cwd
	for i, d := range v.diffs {
		if i < len(it.toolDiffs) && it.toolDiffs[i].Path != "" {
			target := resolveToolPath(cwd, it.toolDiffs[i].Path)
			line := diffLines[target]
			a.toolPathButton(c.Key(fmt.Sprintf("diff-path-%d", i)), t,
				toolPathLabel(cwd, it.toolDiffs[i].Path, line), target, line)
		}
		diffBox(c, t, []*editor.DiffState{d})
	}
}

func (a *App) toolPathButton(c *ui.Context, t *ui.Theme, label, target string, line int) {
	btn := ui.ButtonBase(c).AlignSelf(ui.Start).
		Padding(1, space1).Radius(radiusXS).Label(label).Tooltip("在文件面板中打开").
		Cursor(ui.CursorPointer)
	if btn.Hovered() {
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() { a.openLinkPath(target, line, "") })
	btn.Children(func() {
		ui.Text(c, label).FontSize(captionSize).TextColor(accentFg(t))
	})
}

func readOnlyCode(text string, lang *editor.Language, label string) *editor.State {
	buf := editor.NewBuffer(text)
	buf.SetLanguage(lang)
	return &editor.State{Buffer: buf, ReadOnly: true, SoftWrap: true, FitContent: true,
		LineNumbers: editor.LineNumbersOff, NoFolding: true, NoActiveLine: true,
		NoIndentGuides: true, NoScrollPastEnd: true, Font: codeFont, Label: label}
}

func shellCommand(c *ui.Context, t *ui.Theme, v *callView) {
	if v.code == nil {
		v.code = readOnlyCode(v.args.Command, editor.LanguageNamed("bash"), "命令")
	}
	v.code.Theme, v.code.Font = codeTheme(t), codeFont
	ui.Row(c).AlignItems(ui.Start).Padding(space2, space3).
		Background(surfaceCode(t)).Radius(radiusMD).Children(func() {
		ui.Text(c, "$").Font(codeFont.Family).FontSize(codeFont.Size).TextColor(t.TextMuted)
		editor.View(c, v.code).Grow(1).MinWidth(0)
	})
}

func shellOutput(c *ui.Context, text string, color ui.Color) {
	scrolled(c, func() {
		ui.Text(c, strings.TrimRight(text, "\n")).Selectable().Font(codeFont.Family).
			FontSize(codeFont.Size).TextColor(color).Padding(0, space3, 0, 0)
	})
}
