package gui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// statusRow 是输入框下方的一行：左端是工作目录与分支胶囊，右端固定放合并的模型选择器与上下文占用。
func (a *App) statusRow(c *ui.Context, t *ui.Theme, ch *chat) {
	ui.Row(c).AlignItems(ui.Center).Gap(space1).Padding(0, space1+2).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1).Children(func() {
			a.folder(c, t, ch)
			a.drawBranchPicker(c, t, ch)
		})
		a.modelPicker(c, t, ch)
		a.contextRing(c, t, ch)
	})
}

// folder 显示输入区下方的工作目录；工作树入口也用于查看同一仓库的其他检出。
func (a *App) folder(c *ui.Context, t *ui.Theme, ch *chat) {
	var row ui.Element
	git := !ch.cwdGone && ch.inRepo()
	clickable := ch.fresh() || git
	switch {
	case git:
		label := "工作树"
		if ch.fresh() {
			label = "选择工作目录"
		}
		row = ui.ButtonBase(c.Key("worktree-folder")).Label(label).
			Tooltip(ch.cwd + "\n点击切换或管理工作树").OnClick(func() { a.openWorktrees(ch) })
	case ch.fresh():
		row = ui.ButtonBase(c.Key("plain-folder")).Label("更换工作目录").
			Tooltip(ch.cwd + "\n点击更换工作目录").OnClick(func() { a.pickDir(ch) })
	default:
		row = ui.Row(c).Tooltip(ch.cwd)
	}
	if clickable {
		switch {
		case row.Pressed():
			row.Background(fillPressed(t))
		case row.Hovered():
			row.Background(fillHover(t))
		}
	}
	row.Height(controlHeightSM).Gap(space1).AlignItems(ui.Center).Padding(0, space2).
		Radius(radiusSM).MinWidth(0).Shrink(1)
	row.Children(func() {
		ui.Icon(c, folderIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		ui.Text(c, shortPath(ch.cwd)).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().
			MinWidth(0)
	})
	if git {
		a.worktreeMenu(c, t, ch, row)
	}
}

func shortPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		if rel == "." {
			return "~"
		}
		return filepath.Join("~", rel)
	}
	return path
}

func (a *App) modelPicker(c *ui.Context, t *ui.Theme, ch *chat) {
	modelOpt, ok := ch.option(protocol.ConfigModel)
	if !ok || len(modelOpt.Options) == 0 {
		return
	}
	thinkingOpt, hasThinking := ch.option(protocol.ConfigThinking)
	selectedThinking := ""
	if hasThinking {
		selectedThinking = thinkingOpt.CurrentValue
	}
	choices := make([]modelChoice, len(modelOpt.Options))
	for i, v := range modelOpt.Options {
		choices[i] = modelChoice{
			value: v.Value, label: v.Name, thinking: protocolModelThinking(v.Thinking),
		}
	}
	triggerText := summarizeModelChoice(choices, modelOpt.CurrentValue, modelOpt.CurrentValue,
		selectedThinking)
	disabled := !ch.ready || ch.choosing || ch.refreshingOptions != 0
	modelThinkingPicker(c, t, protocol.ConfigModel, modelOpt.Name, triggerText, false, disabled,
		choices, modelOpt.CurrentValue, selectedThinking, func(model, thinking string) {
			if model == modelOpt.CurrentValue && thinking == selectedThinking {
				return
			}
			if model == modelOpt.CurrentValue {
				a.choose(ch, protocol.ConfigThinking, thinking, "")
				return
			}
			a.choose(ch, protocol.ConfigModel, model, thinking)
		})
}

func (a *App) contextRing(c *ui.Context, t *ui.Theme, ch *chat) {
	if ch.usage.ContextWindow <= 0 {
		return
	}
	used := min(float32(ch.usage.Used)/float32(ch.usage.ContextWindow), 1)
	tip := fmt.Sprintf("上下文已用 %.0f%%（%s / %s）",
		used*100, tokens(ch.usage.Used), tokens(ch.usage.ContextWindow))
	color := usageColor(t, used)
	ui.Box(c).Size(iconMD, iconMD).Margin(0, 0, 0, space1+2).Rotate(-90).Label(tip).Tooltip(tip).
		Draw(func(p *ui.Painter, r ui.Rect) {
			cx, cy, radius := r.X+r.W/2, r.Y+r.H/2, r.W/2-1.5
			p.StrokePath((&ui.Path{}).Circle(cx, cy, radius), 2, fillHover(t))
			if used > 0 {
				p.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Trim(0, used), 2, color)
			}
		})
}

func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}
