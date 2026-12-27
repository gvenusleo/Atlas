package mobile

import (
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

var mInspectorTabLabels = [2]string{"更改", "文件"}

// inspectorDrawerOverlay 复用 uimobile.Drawer 渲染从会话右侧滑出的全宽工作区抽屉
// （承载更改与只读文件面板），支持在主页面向左滑动跟手拉出，上下安全区与嵌套水平滚动仲裁均由 MyGo 原生处理。
func (a *App) inspectorDrawerOverlay() {
	c := ui.Current()
	ui.Watch(a.inspectorOpen.Get, func(open, prev bool) {
		if open && !prev {
			if a.inspectorOpeningByCode {
				a.inspectorOpeningByCode = false
				return
			}
			a.onInspectorSwipeOpened()
		} else if !open && prev {
			a.inspectorOpeningByCode = false
			a.onInspectorClosed()
		}
	})
	wFn := func() float32 {
		if w := c.Size().Get().Width; w > 0 {
			return w
		}
		return mInspectorDefaultW
	}
	swipeDisabled := func() bool {
		a.connRev.Get()
		if a.router.Path() != "/" || a.booting || a.connState != connConnected {
			return true
		}
		ch := a.currentSig.Get()
		if ch == nil {
			return true
		}
		ch.rev.Get()
		return ch.cwd == ""
	}
	ui.DynamicOn(wFn, func(w float32) {
		uimobile.Drawer(a.inspectorOpen, uimobile.DrawerOptions{
			Width:         w,
			End:           true,
			SwipeOpen:     true,
			EdgeSwipe:     true,
			SwipeDisabled: swipeDisabled,
		}, func() {
			ui.Column().
				OverlayShortcut(0, ui.KeyEscape, a.handleInspectorEscape).
				Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).
				Children(func() {
					a.inspectorDrawerContent(c)
				})
		})
	})
}

func (a *App) inspectorDrawerContent(c *ui.Context) {
	ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
		if ch == nil {
			return
		}
		ins := a.ensureInspector(ch)
		a.inspectorHeader(ch, ins)
		ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(a.inspectorTab.Get, func(tab int) {
				if tab == mInspectorChangesTab {
					a.inspectorChangesBody(c, ch, ins)
					return
				}
				a.inspectorFilesBody(c, ch, ins)
			})
		})
	})
}

func (a *App) handleInspectorEscape() {
	if a.changeScopeOpen.Peek() {
		a.changeScopeOpen.Set(false)
		return
	}
	if a.changeOptionsOpen.Peek() {
		a.changeOptionsOpen.Set(false)
		return
	}
	if a.fileActionsOpen.Peek() {
		a.fileActionsOpen.Set(false)
		return
	}
	if ch := a.current; ch != nil && ch.inspector != nil {
		ins := ch.inspector
		if a.inspectorTab.Peek() == mInspectorChangesTab && ins.selectedChange != "" {
			ins.selectedChange = ""
			bump(ins.rev)
			return
		}
		if a.inspectorTab.Peek() == mInspectorFilesTab && ins.activeFile != "" {
			ins.fileViews[ins.activeFile].cancelDownload()
			a.fileActionsOpen.Set(false)
			ins.activeFile = ""
			bump(ins.rev)
			return
		}
	}
	a.closeInspector()
}

type mInspectorHeaderKey struct {
	tab int
	rel string // 空表示列表态顶栏（保留稳定分段控件不随列表刷新重建）
}

func (a *App) inspectorHeader(ch *chatSession, ins *mobileInspector) {
	header := ui.Column().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Background(s.Palette.Background),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.TokenBorderSubtle),
	)
	keyFn := func() mInspectorHeaderKey {
		tab := a.inspectorTab.Get()
		ins.rev.Get()
		if tab == mInspectorChangesTab && ins.selectedChange != "" {
			return mInspectorHeaderKey{tab: tab, rel: ins.selectedChange}
		}
		if tab == mInspectorFilesTab && ins.activeFile != "" {
			return mInspectorHeaderKey{tab: tab, rel: ins.activeFile}
		}
		return mInspectorHeaderKey{tab: -1}
	}
	header.Children(func() {
		ui.DynamicOn(keyFn, func(k mInspectorHeaderKey) {
			if k.tab == mInspectorChangesTab && k.rel != "" {
				a.inspectorChangeDetailBar(ch, ins, k.rel)
				return
			}
			if k.tab == mInspectorFilesTab && k.rel != "" {
				a.inspectorFileDetailBar(ch, ins, k.rel)
				return
			}
			a.inspectorListTopBar(ch)
		})
	})
}

func (a *App) inspectorListTopBar(ch *chatSession) {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		ui.ButtonBase().Label("关闭工作区面板").OnClick(a.closeInspector).
			Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.CloseIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.Text))
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() {
				kit.SegmentedDisabled(
					"m-inspector-tabs", "工作区面板", a.inspectorTab, len(mInspectorTabLabels),
					mInspectorSegW, mInspectorSegH,
					func(i int) bool {
						ch.rev.Get()
						return i == mInspectorChangesTab && ch.repoProbed && !ch.hasRepos
					},
					func() { a.switchInspectorTab(ch, a.inspectorTab.Peek()) },
					func(i int) {
						ui.Text(mInspectorTabLabels[i]).Style(
							s.FontSize(mCaptionSize), s.FontWeight(s.Medium), s.SingleLine(true),
						)
					},
					func(i int) string { return mInspectorTabLabels[i] },
				)
			})
		ui.ButtonBase().Label("刷新").OnClick(func() {
			if a.inspectorTab.Peek() == mInspectorChangesTab {
				a.refreshInspectorChanges(ch, true)
			} else {
				a.refreshInspectorFiles(ch)
			}
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.RotateCCWIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func inspectorDetailPathTitle(rel string) {
	clean := strings.ReplaceAll(rel, "\\", "/")
	ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(clean), mIconSM)
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(path.Base(clean)).Style(
				s.FontSize(mUISize), s.FontWeight(s.Semibold),
				s.SingleLine(true), s.MinWidth(0),
			)
			if dir := compactParentDir(path.Dir(clean)); dir != "" {
				ui.Text(dir).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.MinWidth(0),
				)
			}
		})
	})
}

// compactParentDir 对深层目录做左端省略，确保移动端窄顶栏始终优先展示直接父目录。
func compactParentDir(dir string) string {
	if dir == "" || dir == "." {
		return ""
	}
	parts := strings.Split(dir, "/")
	if len(parts) <= 2 {
		return dir
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}
