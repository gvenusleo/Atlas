package gui

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	bodyRunes         = 4000
	outputRunes       = 20000
	panelHeight       = 280
	stepRunEnterDelay = 80 * time.Millisecond
	stepRunExitHold   = 180 * time.Millisecond
)

var codeFont = editor.Font{Family: monoFamily, Size: codeSize}

var (
	expandCardTriggerStyle = s.Of(
		s.Align(s.Center), s.Gap(space1+2), s.Padding(space2, space3),
		s.Hover(s.Background(tokenFillSubtle)),
	)
	expandFlatTriggerStyle = s.Of(
		s.Align(s.Center), s.Gap(space1+2), s.AlignSelf(s.Start),
		s.MinHeight(controlHeightSM), s.Padding(space1/2, 0),
	)
	stepHeaderAnim  = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
	stepMorph       = ui.ContentTransition{Morph: true, Animation: stepHeaderAnim}
	stepChevronAttr = ui.Animate(&ui.Transition{
		Animation: stepHeaderAnim,
		Pose:      true,
		Position:  true,
	})
	stepPillAttr = s.Of(
		ui.Animate(&ui.Transition{
			Animation: stepHeaderAnim,
			Opacity:   true,
			Position:  true,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	toolPathBtnStyle = s.Of(
		s.AlignSelf(s.Start), s.Padding(1, space1), s.Radius(radiusXS),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(tokenFillHover)),
	)
)

var toolVerbs = map[string][2]string{
	"shell":     {"已运行", "运行中"},
	"read":      {"已读取", "读取中"},
	"write":     {"已写入", "写入中"},
	"create":    {"已创建", "创建中"},
	"overwrite": {"已覆盖", "覆盖中"},
	"edit":      {"已编辑", "编辑中"},
}

var toolKindVerbs = map[protocol.ToolKind][2]string{
	protocol.ToolRead:    {"已读取", "读取中"},
	protocol.ToolEdit:    {"已编辑", "编辑中"},
	protocol.ToolDelete:  {"已删除", "删除中"},
	protocol.ToolMove:    {"已移动", "移动中"},
	protocol.ToolSearch:  {"已搜索", "搜索中"},
	protocol.ToolExecute: {"已运行", "运行中"},
	protocol.ToolThink:   {"已思考", "思考中"},
	protocol.ToolFetch:   {"已获取", "获取中"},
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
	if it.isBuiltinTool() {
		if json.Unmarshal([]byte(it.args), &v.args) != nil {
			v.args = toolArgs{}
		}
		switch it.tool {
		case "read":
			v.window = it.decoded[protocol.ReadDetails]()
		case "write":
			details := it.decoded[protocol.WriteDetails]()
			v.overwrote, v.old = details.Overwrote, details.Old
			if v.old != nil {
				v.added, v.removed = diffLineStats(*v.old, v.args.Content)
			} else {
				v.added = lineCount(v.args.Content)
			}
		case "edit":
			for _, e := range v.args.Edits {
				a, r := diffLineStats(e.OldText, e.NewText)
				v.added, v.removed = v.added+a, v.removed+r
			}
			v.starts = it.decoded[protocol.EditDetails]().Starts
		}
	} else {
		for _, td := range it.toolDiffs {
			oldText := ""
			if td.OldText != nil {
				oldText = *td.OldText
			}
			a, r := diffLineStats(oldText, td.NewText)
			v.added, v.removed = v.added+a, v.removed+r
		}
	}
	it.call = v
	return v
}

// ensureEdits 仅在用户展开内置 edit 卡片时生成行级补丁，避免折叠态在首帧构造编辑器缓冲。
func (v *callView) ensureEdits() {
	if v.edits != nil || len(v.args.Edits) == 0 {
		return
	}
	v.edits = make([]editDiff, 0, len(v.args.Edits))
	for _, e := range v.args.Edits {
		v.edits = append(v.edits, diffEdit(e.OldText, e.NewText))
	}
}

func (v *callView) ensureToolDiffs(it *item) {
	if v.diffs != nil || len(it.toolDiffs) == 0 {
		return
	}
	v.diffs = make([]*editor.DiffState, 0, len(it.toolDiffs))
	for _, td := range it.toolDiffs {
		oldText := ""
		if td.OldText != nil {
			oldText = *td.OldText
		}
		v.diffs = append(v.diffs, fileDiff(td.Path, oldText, td.NewText))
	}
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

func lineCount(str string) int {
	n := 0
	for range strings.Lines(str) {
		n++
	}
	return n
}

func (it *item) title() (verb, subject, tip string) {
	v := it.view()
	if !it.isBuiltinTool() {
		verbs, hasKind := toolKindVerbs[it.toolKind]
		if !hasKind {
			verbs = [2]string{"已调用", "调用中"}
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
func (a *App) stepGroup(ch *chat, itemsSig *ui.Signal[[]*item]) {
	c := ui.Current()
	ui.Show(func() bool { return len(itemsSig.Get()) > 1 }, func() {
		items := itemsSig.Peek()
		if len(items) == 0 {
			return
		}
		first := items[0]
		runningSig := stepRunState(c, ch, itemsSig)
		summary := ui.NewMemo(func() struct {
			label          string
			added, removed int
		} {
			cur := itemsSig.Get()
			for _, it := range cur {
				it.rev.Get()
			}
			l, ad, rm := groupSummary(cur, runningSig.Get())
			return struct {
				label          string
				added, removed int
			}{l, ad, rm}
		})
		expandable(ch, first.shownSig, func() string { return summary.Get().label }, false, func() {
			ui.Text(func() string { return summary.Get().label }).ContentTransition(stepMorph).Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
			ui.Show(func() bool {
				st := summary.Get()
				return st.added+st.removed > 0
			}, func() {
				diffPill(func() (int, int) {
					st := summary.Get()
					return st.added, st.removed
				}).Style(stepPillAttr)
			})
		}, func() {
			ui.Column().Style(
				s.Margin(space1, 0, 0, 0), s.Radius(radiusMD),
				s.BorderWidth(1), s.BorderColor(tokenBorderSubtle), s.Overflow(s.Clip),
			).Children(func() {
				ui.For(itemsSig, func(it *item) int { return it.id }, func(it *item) {
					row := ui.Column().Key(it.id).Style(s.When(func() bool {
						cur := itemsSig.Get()
						return len(cur) > 0 && cur[0] != it
					}, topSubtleBorderStyle))
					row.Children(func() { a.stepRow(ch, it, true) })
				})
			})
		})
	}, func() {
		if items := itemsSig.Peek(); len(items) == 1 {
			a.stepRow(ch, items[0], false)
		}
	})
}

func (a *App) stepRow(ch *chat, it *item, card bool) {
	if it.kind == itemThinking {
		a.thinkStep(ch, it, card)
		return
	}
	a.toolStep(ch, it, card)
}

func (a *App) thinkStep(ch *chat, it *item, card bool) {
	c := ui.Current()
	tick := ui.NewSignal(0)
	ui.Effect(func() {
		if it.doneSig.Get() || it.startedAt.IsZero() ||
			a.currentSig.Get() != ch || a.showTasksSig.Get() {
			return
		}
		var cancel func()
		var next func()
		next = func() {
			d := time.Since(it.startedAt)
			tick.Set(tick.Peek() + 1)
			cancel = c.After(time.Second-d%time.Second, next)
		}
		d := time.Since(it.startedAt)
		cancel = c.After(time.Second-d%time.Second, next)
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	})
	label := func() string {
		if !it.doneSig.Get() {
			tick.Get()
			a.currentSig.Get()
			a.showTasksSig.Get()
		}
		return thinkingLabel(it)
	}
	expandable(ch, it.openSig, label, card, func() {
		ui.Text(label).ContentTransition(ui.ContentTransition{Numeric: true}).Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
	}, func() {
		scrolledPanelBody(card, func() { a.showItemMarkdown(ch, it) })
	})
}

func (a *App) toolStep(ch *chat, it *item, card bool) {
	info := ui.NewMemo(func() struct {
		verb, subject, tip string
		added, removed     int
		failed             bool
	} {
		it.rev.Get()
		v, sub, tip := it.title()
		ad, rm := it.stats()
		return struct {
			verb, subject, tip string
			added, removed     int
			failed             bool
		}{v, sub, tip, ad, rm, it.failed}
	})
	label := func() string {
		st := info.Get()
		return strings.TrimSpace(st.verb + " " + st.subject)
	}
	expandable(ch, it.openSig, label, card, func() {
		ui.Text(func() string { return info.Get().verb }).ContentTransition(stepMorph).Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Show(func() bool { return info.Get().subject != "" }, func() {
			ui.Text(func() string { return info.Get().subject }).Style(
				s.FontSize(uiSize), s.SingleLine(true),
			).Tooltip(func() string { return info.Get().tip })
		})
		ui.Show(func() bool {
			st := info.Get()
			return st.added+st.removed > 0
		}, func() {
			diffPill(func() (int, int) {
				st := info.Get()
				return st.added, st.removed
			}).Style(stepPillAttr)
		})
		ui.Show(func() bool { return info.Get().failed }, func() {
			ui.Text("失败").Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.Danger), s.SingleLine(true),
			)
		})
	}, func() {
		panelBody(card, func() {
			ui.Dynamic(func() {
				it.rev.Get()
				a.toolDetail(ch, it)
			})
		})
	})
}

func panelBody(card bool, fn func()) {
	if card {
		ui.Column().Style(s.Padding(0, space3, space3, space3)).Children(fn)
		return
	}
	ui.Column().Style(
		s.Margin(space1, 0, 0, 0), s.Padding(space3), s.Radius(radiusMD),
		s.BorderWidth(1), s.BorderColor(tokenBorderSubtle), s.Overflow(s.Clip),
	).Children(fn)
}

func scrolledPanelBody(card bool, fn func()) {
	inner := func() {
		padTop := float32(space3)
		if card {
			padTop = 0
		}
		ui.Column().Style(s.Padding(padTop, space4, space3, space3)).Children(fn)
	}
	if card {
		scrolled(inner)
		return
	}
	ui.Column().Style(
		s.Margin(space1, 0, 0, 0), s.Radius(radiusMD),
		s.BorderWidth(1), s.BorderColor(tokenBorderSubtle), s.Overflow(s.Clip),
	).Children(func() { scrolled(inner) })
}

func scrolled(fn func()) {
	ui.ScrollView().Style(s.MaxHeight(panelHeight)).Children(fn)
}

func expandable[L ui.StringValue](
	ch *chat, open *ui.Signal[bool], label L, card bool, head, body func(),
) {
	p := ui.CollapsibleBase(open)
	trigStyle := expandFlatTriggerStyle
	if card {
		trigStyle = expandCardTriggerStyle
	}
	p.Trigger.Style(trigStyle).Label(label).OnChange(func() {
		if ch != nil && ch.listEl != nil {
			ch.listEl.HoldPlace()
		}
	}).Children(func() {
		head()
		ui.Icon(chevronIcon).Style(
			s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), stepChevronAttr,
			s.Rotate(func() float32 {
				if open.Get() {
					return 90
				}
				return 0
			}),
		)
	})
	p.Panel(func(panel ui.Element) {
		panel.Style(collapsiblePanelAttr)
		body()
	})
}

const (
	thinkingKey = "thinking"
	otherKey    = "other"
)

type tally struct {
	key     string
	n       int
	running bool
	failed  int
	files   []string
}

func stepGroupKey(it *item) string {
	if it.kind == itemThinking {
		return thinkingKey
	}
	key := it.verbKey()
	if _, known := toolVerbs[key]; !known {
		return otherKey
	}
	return key
}

// stepRunState 为步骤组各分组的进行态提供滞回防抖：进入延迟 stepRunEnterDelay 以过滤瞬时调用，
// 退出保持 stepRunExitHold 以消除连续调用衔接间隙的闪切；整轮结束时立即结算。
func stepRunState(
	c *ui.Context, ch *chat, itemsSig *ui.Signal[[]*item],
) *ui.Signal[map[string]bool] {
	type pending struct {
		target bool
		cancel func()
	}
	type rawState struct {
		chatRunning bool
		running     map[string]bool
	}
	shown := ui.NewSignalFunc(stepRunningMap(itemsSig.Peek(), false), maps.Equal)
	timers := make(map[string]pending)
	cancelAll := func() {
		for _, p := range timers {
			p.cancel()
		}
		clear(timers)
	}
	ui.OnCleanup(cancelAll)

	schedule := func(key string, want bool, delay time.Duration) {
		if _, ok := timers[key]; ok {
			return
		}
		timers[key] = pending{
			target: want,
			cancel: c.After(delay, func() {
				delete(timers, key)
				next := maps.Clone(shown.Peek())
				if want {
					next[key] = true
				} else {
					delete(next, key)
				}
				shown.Set(next)
			}),
		}
	}

	ui.WatchFunc(func() rawState {
		chatRunning := ch == nil || ch.runSig == nil || ch.runSig.Get().Running
		return rawState{chatRunning: chatRunning, running: stepRunningMap(itemsSig.Get(), true)}
	}, func(st, _ rawState) {
		if !st.chatRunning {
			cancelAll()
			shown.Set(maps.Clone(st.running))
			return
		}
		cur := shown.Peek()
		for k, p := range timers {
			if st.running[k] == cur[k] || p.target != st.running[k] {
				p.cancel()
				delete(timers, k)
			}
		}
		for k := range st.running {
			if !cur[k] {
				schedule(k, true, stepRunEnterDelay)
			}
		}
		for k := range cur {
			if !st.running[k] {
				schedule(k, false, stepRunExitHold)
			}
		}
	}, func(a, b rawState) bool {
		return a.chatRunning == b.chatRunning && maps.Equal(a.running, b.running)
	})
	return shown
}

func stepRunningMap(items []*item, track bool) map[string]bool {
	m := make(map[string]bool)
	for _, it := range items {
		if track {
			it.rev.Get()
		}
		if !it.done {
			m[stepGroupKey(it)] = true
		}
	}
	return m
}

func (g tally) phrase() string {
	verbs := toolVerbs[g.key]
	verb := verbs[0]
	if g.running {
		verb = verbs[1]
	}
	var out string
	switch {
	case g.key == thinkingKey && g.running:
		return "思考中"
	case g.key == thinkingKey:
		return "已思考"
	case g.key == otherKey && g.running:
		out = fmt.Sprintf("调用中 %d 个工具", g.n)
	case g.key == otherKey:
		out = fmt.Sprintf("已调用 %d 个工具", g.n)
	case g.key == "shell":
		out = fmt.Sprintf("%s %d 个命令", verb, g.n)
	case len(g.files) == 1:
		out = verb + " " + filepath.Base(g.files[0])
	default:
		out = fmt.Sprintf("%s %d 个文件", verb, max(len(g.files), g.n))
	}
	if g.failed > 0 {
		out += fmt.Sprintf("（%d 个失败）", g.failed)
	}
	return out
}

func groupSummary(items []*item, running map[string]bool) (label string, added, removed int) {
	var tallies []tally
	for _, it := range items {
		a, r := it.stats()
		added, removed = added+a, removed+r
		key := stepGroupKey(it)
		i := slices.IndexFunc(tallies, func(g tally) bool { return g.key == key })
		if i < 0 {
			tallies = append(tallies, tally{key: key, running: running[key]})
			i = len(tallies) - 1
		}
		g := &tallies[i]
		g.n++
		if it.failed {
			g.failed++
		}
		if it.isBuiltinTool() {
			if path := it.view().args.Path; path != "" && !slices.Contains(g.files, path) {
				g.files = append(g.files, path)
			}
		}
	}
	phrases := make([]string, len(tallies))
	for i, g := range tallies {
		phrases[i] = g.phrase()
	}
	return strings.Join(phrases, "，"), added, removed
}

const badgeHeight = controlHeightSM - space1

func diffPill(counts func() (added, removed int)) ui.Element {
	return ui.Row().Style(
		s.Height(badgeHeight), s.NoShrink(true), s.Radius(radiusXS), s.Overflow(s.Clip),
	).Children(func() {
		ui.Row().Style(
			s.Height(badgeHeight), s.Align(s.Center), s.Padding(0, space1+2),
			s.Background(pillBg(s.Palette.Success)),
		).Children(func() {
			ui.Text(func() string {
				ad, _ := counts()
				return fmt.Sprintf("+%d", ad)
			}).ContentTransition(ui.ContentTransition{Numeric: true}).
				Style(s.FontSize(captionSize), s.TextColor(s.Palette.Success), s.SingleLine(true))
		})
		ui.Row().Style(
			s.Height(badgeHeight), s.Align(s.Center), s.Padding(0, space1+2),
			s.Background(pillBg(s.Palette.Danger)),
		).Children(func() {
			ui.Text(func() string {
				_, rm := counts()
				return fmt.Sprintf("−%d", rm)
			}).ContentTransition(ui.ContentTransition{Numeric: true}).
				Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger), s.SingleLine(true))
		})
	})
}

func note(text string, size float32, color s.Color) {
	ui.Text(text).Selectable().Style(s.FontSize(size), s.TextColor(color))
}

func thinkingLabel(it *item) string {
	var d time.Duration
	if !it.startedAt.IsZero() {
		if it.endedAt.IsZero() || !it.done {
			d = max(0, time.Since(it.startedAt))
		} else {
			d = max(0, it.endedAt.Sub(it.startedAt))
		}
	}
	hasElapsed := int(d.Seconds()) > 0
	if !it.done {
		if hasElapsed {
			return "思考中 " + runTime(d)
		}
		return "思考中"
	}
	if hasElapsed {
		return "已思考 " + runTime(d)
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

func (a *App) toolDetail(ch *chat, it *item) {
	v := it.view()
	ui.Column().Style(s.Gap(space2)).Children(func() {
		builtin := it.isBuiltinTool()
		showDiffs := !builtin && !it.failed && len(it.pictures) == 0 && len(it.toolDiffs) > 0
		if showDiffs {
			v.ensureToolDiffs(it)
		}
		diffLines := a.toolLocationHeader(ch, it, v, builtin, showDiffs)
		switch {
		case it.failed && (!builtin || it.tool != "shell"):
		case builtin && it.tool == "shell":
			shellCommand(v)
		case len(it.pictures) > 0 && (!builtin || it.tool == "read"):
			a.picturePreview(it)
		case builtin && it.tool == "read":
			fileContent(it, v)
		case builtin && it.verbKey() == "overwrite":
			overwritten(v)
		case builtin && (it.tool == "write" || it.tool == "edit"):
			diffBody(it, v)
		case showDiffs:
			a.toolDiffsBody(ch, it, v, diffLines)
		default:
			if it.args != "" {
				note(truncate(it.args, bodyRunes), captionSize, s.Palette.TextMuted)
			}
		}
		if it.result != "" && (it.failed || (builtin && it.tool == "shell") || !builtin) {
			color := s.Palette.Text
			if it.failed && (!builtin || it.tool != "shell") {
				color = s.Palette.Danger
			}
			shellOutput(truncate(it.result, outputRunes), color)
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
	ch *chat, it *item, v *callView, builtin, showDiffs bool,
) map[string]int {
	cwd := ch.cwd
	if builtin && v.args.Path != "" {
		path := location(cwd, it.tool, v)
		line := 0
		if it.tool == "read" && v.window.Start >= 1 {
			line = v.window.Start
		}
		a.toolPathButton(path, resolveToolPath(cwd, v.args.Path), line)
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
	ui.Row().Style(s.Wrap(true), s.Gap(space1)).Children(func() {
		for _, loc := range locs {
			a.toolPathButton(
				toolPathLabel(cwd, loc.Path, loc.Line),
				resolveToolPath(cwd, loc.Path), loc.Line,
			)
		}
	})
	return diffLines
}

func (a *App) toolDiffsBody(
	ch *chat, it *item, v *callView, diffLines map[string]int,
) {
	cwd := ch.cwd
	for i, d := range v.diffs {
		if i < len(it.toolDiffs) && it.toolDiffs[i].Path != "" {
			target := resolveToolPath(cwd, it.toolDiffs[i].Path)
			line := diffLines[target]
			a.toolPathButton(toolPathLabel(cwd, it.toolDiffs[i].Path, line), target, line)
		}
		diffBox([]*editor.DiffState{d})
	}
}

func (a *App) toolPathButton(label, target string, line int) {
	ui.ButtonBase().Style(toolPathBtnStyle).Label(label).Tooltip("在文件面板中打开").
		OnClick(func() { a.openLinkPath(target, line, 0, "") }).
		Children(func() {
			ui.Text(label).Style(s.FontSize(captionSize), accentFgAttr())
		})
}

func readOnlyCode(text string, lang *editor.Language, label string) *editor.State {
	buf := editor.NewBuffer(text)
	buf.SetLanguage(lang)
	return &editor.State{
		Buffer: buf, ReadOnly: true, SoftWrap: true, FitContent: true,
		LineNumbers: editor.LineNumbersOff, NoFolding: true, NoActiveLine: true,
		NoIndentGuides: true, NoScrollPastEnd: true, Font: codeFont, Label: label,
	}
}

func shellCommand(v *callView) {
	c := ui.Current()
	if v.code == nil {
		v.code = readOnlyCode(v.args.Command, editor.LanguageNamed("bash"), "命令")
	}
	ui.Effect(func() {
		v.code.Theme, v.code.Font = codeTheme(c.Theme()), codeFont
		v.code.Refresh()
	})
	ui.Row().Style(
		s.Align(s.Start), s.Padding(space2, space3),
		surfaceCodeAttr(), s.Radius(radiusMD),
	).Children(func() {
		ui.Text("$").Style(
			s.Font(func() string { return codeFont.Family }),
			s.FontSize(codeFont.Size), s.TextColor(s.Palette.TextMuted),
		)
		editor.View(v.code).Style(s.Grow(1), s.MinWidth(0))
	})
}

func shellOutput(text string, color s.Color) {
	scrolled(func() {
		ui.Text(strings.TrimRight(text, "\n")).Selectable().Style(
			s.Font(func() string { return codeFont.Family }),
			s.FontSize(codeFont.Size), s.TextColor(color),
			s.Padding(0, space3, 0, 0),
		)
	})
}
