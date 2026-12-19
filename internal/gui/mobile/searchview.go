package mobile

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// searchPage 渲染独立全屏会话搜索页：自动聚焦、支持清空与多词分词过滤，
// 空输入展示最近会话，命中结果以扁平列表直出并保留运行态指示与长按操作。
func (a *App) searchPage() {
	// 退出过渡结束销毁页面后再清空查询词，避免滑出动画期间闪现「最近会话」。
	ui.OnCleanup(func() {
		a.searchQuery.Set("")
	})
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		a.searchTopBar()
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space1, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space2),
			).Children(func() {
				a.searchResultsContent()
			})
		})
	})
}

func (a *App) searchTopBar() {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight),
		s.Padding(kit.Space1, kit.Space3, kit.Space1, kit.Space4),
		s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true),
		s.Background(s.Palette.Background),
	).Children(func() {
		ui.SearchField(a.searchQuery).
			Placeholder("搜索会话、目录或 Agent").
			Label("搜索会话").
			AutoFocus().
			Style(
				s.Grow(1), s.MinWidth(0), s.Height(mInputHeight),
				s.FontSize(mUISize), s.Radius(kit.RadiusMD),
			)
		ui.ButtonBase().Label("取消").OnClick(a.closeSearch).Style(
			s.Height(mInputHeight), s.Padding(0, kit.Space2), s.Radius(kit.RadiusMD),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
		).Children(func() {
			ui.Text("取消").Style(s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func (a *App) searchResultsContent() {
	ui.Dynamic(func() {
		a.sessionsRev.Get()
		q := a.searchQuery.Get()
		trimmed := strings.TrimSpace(q)
		results := a.searchSessions(trimmed)
		if len(results) == 0 {
			a.searchEmptyState(trimmed != "")
			return
		}
		header := "最近会话"
		if trimmed != "" {
			header = fmt.Sprintf("匹配会话（%d）", len(results))
		}
		ui.Text(header).Style(mSectionTitleStyle)
		showAgents := a.hasExternalAgents() || hasExternalSession(a.sessions)
		ui.Column().Style(mCardGroupStyle).Children(func() {
			for i, info := range results {
				if i > 0 {
					ui.Divider()
				}
				a.searchSessionRow(info, showAgents)
			}
		})
	})
}

func (a *App) searchEmptyState(hasQuery bool) {
	msg := "暂无会话"
	if hasQuery {
		msg = "没有匹配的会话"
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(kit.Space6*2, kit.Space4),
		s.Align(s.Center), s.Gap(kit.Space3),
	).Children(func() {
		ui.Icon(kit.SearchIcon).Style(s.FontSize(mIconLG), s.TextColor(s.Palette.TextMuted))
		ui.Text(msg).Style(s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted))
		if hasQuery {
			ui.Button("清空搜索").OnClick(func() { a.searchQuery.Set("") }).Style(
				s.Height(mCompactBtnH), s.Padding(0, kit.Space4), s.FontSize(mCaptionSize),
			)
		}
	})
}

func (a *App) searchSessionRow(info protocol.SessionInfo, showAgents bool) {
	title := cmp.Or(strings.TrimSpace(info.Title), "新会话")
	subtitle := kit.DirShortName(info.Cwd)
	if info.AgentID != "" {
		agName := a.agentDisplayName(info.AgentID, info.AgentName)
		if subtitle != "" {
			subtitle += " · " + agName
		} else {
			subtitle = agName
		}
	}
	isActive := func() bool {
		ch := a.currentSig.Get()
		return ch != nil && ch.id == info.SessionID
	}
	ui.ButtonBase().Key("search-"+info.SessionID).
		Label(title).
		OnClick(func() {
			a.openSessionInfo(info)
			a.closeSearch()
		}).
		OnLongPress(func() { a.openSessionMenu(info) }).
		Style(
			mSheetRowStyle,
			s.When(isActive, kit.SelectedFillStyle),
		).Children(func() {
		if showAgents {
			ui.Icon(kit.AgentIcon(info.AgentID, info.AgentName)).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1/2)).Children(func() {
			ui.Text(title).Style(s.FontSize(mUISize), s.SingleLine(true))
			if subtitle != "" {
				ui.Text(subtitle).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			}
		})
		a.drawerSessionTrail(info)
	})
}
