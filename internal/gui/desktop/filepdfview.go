package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/gvenusleo/mygo-pdf/pdf"
)

const (
	pdfZoomLabelW     = 42
	pdfOutlineMaxStep = 5
	pdfOutlineIndent  = 10
	pdfPasswordCardW  = 300
)

var (
	pdfGroupStyle = s.Of(
		s.Height(controlHeightSM), s.Align(s.Center), s.NoShrink(true),
		s.Radius(radiusSM), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	)
	pdfZoomBtnStyle = s.Of(
		s.Width(pdfZoomLabelW), s.Height(controlHeightSM-2), s.Padding(0, space1/2),
		s.Radius(radiusXS), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	pdfPageFieldStyle = s.Of(
		s.Height(controlHeightSM-2), s.Padding(0, 3), s.Radius(radiusXS),
		s.Overflow(s.Clip), s.FontSize(captionSize), s.TextAlign(s.Center),
		s.NoShrink(true),
		s.Hover(s.Background(tokenFillHover)),
		s.Focused(s.Background(tokenFillSubtle)),
	)
	pdfOutlineItemStyle = s.Of(
		s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
		s.Height(controlHeightSM), s.Padding(0, space2),
		s.Radius(radiusSM), s.Justify(s.Start), s.Align(s.Center), s.Gap(space1+2),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
)

// pdfOutlineToggle 在文件面板内容头最左侧渲染 PDF 文档大纲开关，位于大纲栏正上方。
func pdfOutlineToggle(tb *fileTab) {
	ui.Show(func() bool {
		tb.rev.Get()
		return tb.pdf != nil
	}, func() {
		pt := tb.pdf
		if pt == nil {
			return
		}
		noDoc := func() bool { return pt.stateSig.Get().PageCount == 0 }
		outlineOpen := func() bool { return !pt.outlineHiddenSig.Get() }
		uiIconButton(outlineIcon, "文档大纲", barButton, outlineOpen, noDoc, pt.toggleOutline).
			Key("pdf-outline-toggle").Style(s.NoShrink(true))
	})
}

// pdfHeaderControls 在文件面板内容头右侧渲染 PDF 导航、缩放、查找与视图菜单控件。
func (a *App) pdfHeaderControls(tb *fileTab) {
	ui.Show(func() bool {
		tb.rev.Get()
		return tb.pdf != nil
	}, func() {
		pt := tb.pdf
		if pt == nil {
			return
		}
		noDoc := func() bool { return pt.stateSig.Get().PageCount == 0 }
		pdfPageControls(pt)
		pdfZoomControls(pt)
		uiIconButton(searchIcon, "查找 (⌘F)", barButton, pt.findOpen, noDoc, pt.toggleFind).
			Key("pdf-find-toggle")
		a.pdfOptionsButton(tb, pt)
	})
}

func pdfPageInputWidth(pageCount int) float32 {
	digits := max(2, len(strconv.Itoa(max(pageCount, 0))))
	return float32(12 + digits*8)
}

func pdfPageControls(pt *pdfTab) {
	atFirst := func() bool { return pt.stateSig.Get().Page <= 1 }
	atLast := func() bool {
		st := pt.stateSig.Get()
		return st.PageCount == 0 || st.Page >= st.PageCount
	}
	noDoc := func() bool { return pt.stateSig.Get().PageCount == 0 }
	btnH := float32(controlHeightSM - 2)

	ui.Row().Key("pdf-page-controls").Style(pdfGroupStyle).Children(func() {
		uiIconButton(chevronLeftIcon, "上一页", btnH, false, atFirst, func() {
			pt.stepPage(-1)
		})
		field := ui.TextInputBase(pt.pageEntrySig).
			Keyboard(ui.KeyboardNumber).
			OnSubmit(pt.commitPage)
		field.Key("pdf-page-input").Label("页码").
			Style(
				pdfPageFieldStyle,
				s.Width(func() float32 { return pdfPageInputWidth(pt.stateSig.Get().PageCount) }),
			).
			FocusRing(true).FocusRingOffset(-1).
			Disabled(noDoc).
			OnFocus(func(focused bool) {
				if !focused {
					pt.pageEntrySig.Set(pdfPageLabel(pt.stateSig.Peek().Page))
				}
			})
		pt.pageField = field
		ui.Text(func() string {
			return fmt.Sprintf("/ %d", pt.stateSig.Get().PageCount)
		}).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoShrink(true), s.Padding(0, space1, 0, 2),
		)
		uiIconButton(chevronIcon, "下一页", btnH, false, atLast, func() {
			pt.stepPage(1)
		})
	})
}

func pdfZoomControls(pt *pdfTab) {
	atMin := func() bool {
		st := pt.stateSig.Get()
		return st.PageCount == 0 || st.Zoom <= st.MinZoom
	}
	atMax := func() bool {
		st := pt.stateSig.Get()
		return st.PageCount == 0 || st.Zoom >= st.MaxZoom
	}
	noDoc := func() bool { return pt.stateSig.Get().PageCount == 0 }
	btnH := float32(controlHeightSM - 2)

	ui.Row().Key("pdf-zoom-controls").Style(pdfGroupStyle).Children(func() {
		uiIconButton(minusIcon, "缩小 (⌘-)", btnH, false, atMin, pt.zoomOut)
		ui.ButtonBase().Key("pdf-zoom-reset").Style(pdfZoomBtnStyle).
			Label("重置缩放").Tooltip("重置缩放 (⌘0)").
			Disabled(noDoc).OnClick(pt.resetZoom).
			Children(func() {
				ui.Text(func() string {
					z := pt.stateSig.Get().Zoom
					return fmt.Sprintf("%d%%", int(math.Round(float64(z)*100)))
				}).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Text),
					s.SingleLine(true), s.TextAlign(s.Center),
				)
			})
		uiIconButton(plusIcon, "放大 (⌘+)", btnH, false, atMax, pt.zoomIn)
	})
}

func (a *App) pdfOptionsButton(tb *fileTab, pt *pdfTab) {
	open := ui.NewSignal(false)
	disabled := func() bool {
		tb.rev.Get()
		return pt.stateSig.Get().PageCount == 0 && tb.gone
	}
	ui.Watch(disabled, func(off, _ bool) {
		if off {
			open.Set(false)
		}
	})
	btn := ui.ButtonBase().Key("pdf-options-btn").
		Style(changeOptBtnStyle, s.When(open, activeFillStyle)).
		Label("视图选项").Tooltip("视图选项").Disabled(disabled).
		OnClick(func() { open.Set(!open.Peek()) })
	btn.Children(func() {
		ui.Icon(moreIcon).Style(
			s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted),
			s.When(open, s.TextColor(s.Palette.Accent)),
		)
	})
	ui.PopoverBase(btn, open, func(panel ui.Element) {
		popupPanel(panel)
		ui.Dynamic(func() {
			tb.rev.Get()
			st := pt.stateSig.Get()
			hasDoc := st.PageCount > 0
			if hasDoc {
				a.optionToggleRow("pdf-fit-width", "适应宽度", "",
					st.Fit == pdf.FitWidth, func() {
						open.Set(false)
						pt.viewer.SetFit(pdf.FitWidth)
					})
				a.optionToggleRow("pdf-fit-page", "适应页面", "",
					st.Fit == pdf.FitPage, func() {
						open.Set(false)
						pt.viewer.SetFit(pdf.FitPage)
					})
				ui.Divider().Style(s.Margin(space1, space1))
				a.optionActionRow("pdf-rotate-cw", nil, "顺时针旋转", func() {
					open.Set(false)
					pt.viewer.SetRotation(pt.stateSig.Peek().Rotation + 1)
				})
				if !tb.gone {
					ui.Divider().Style(s.Margin(space1, space1))
				}
			}
			if !tb.gone {
				a.optionActionRow("pdf-open-external", openFileIcon, "在默认应用中打开", func() {
					open.Set(false)
					if err := mygo.Shell.OpenPath(tb.path); err != nil {
						a.showToast("打开失败：" + err.Error())
					}
				})
			}
		})
	}, ui.Placement{Offset: space1})
}

type pdfBodyMode int

const (
	pdfModeLoading pdfBodyMode = iota
	pdfModePassword
	pdfModeError
	pdfModeViewer
)

// pdfFile 渲染 PDF 预览正文：页内查找条、可折叠书签大纲、密码解锁态与 PDFium 连续视口。
func (a *App) pdfFile(tb *fileTab) {
	pt := tb.pdf
	if pt == nil {
		return
	}
	modeMemo := ui.NewMemo(func() pdfBodyMode {
		st := pt.stateSig.Get()
		switch {
		case !st.Loading && errors.Is(st.Err, pdf.ErrPassword):
			return pdfModePassword
		case st.PageCount > 0:
			return pdfModeViewer
		case st.Loading:
			return pdfModeLoading
		case st.Err != nil:
			return pdfModeError
		default:
			return pdfModeLoading
		}
	})

	ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		pdfFindBar(pt)
		ui.DynamicOn(modeMemo.Get, func(mode pdfBodyMode) {
			switch mode {
			case pdfModeLoading:
				panelLoading("正在打开 PDF…")
			case pdfModePassword:
				a.pdfPasswordView(tb, pt)
			case pdfModeError:
				ui.DynamicOn(func() string {
					return pdfErrorMessage(tb.path, pt.stateSig.Get().Err)
				}, func(detail string) {
					panelEmpty(folderIcon, "无法内置预览", detail, "在默认应用中打开", func() {
						if tb.gone {
							return
						}
						if err := mygo.Shell.OpenPath(tb.path); err != nil {
							a.showToast("打开失败：" + err.Error())
						}
					})
				})
			case pdfModeViewer:
				pdfViewerSplit(pt)
			}
		})
	})
}

func pdfFindBar(pt *pdfTab) {
	ui.Show(pt.findOpen, func() {
		disabled := func() bool {
			st := pt.stateSig.Get()
			return st.PageCount == 0 || st.Loading
		}
		compactFindBar(findBarSpec{
			query:         pt.findQuerySig,
			inputKey:      "pdf-find-input",
			inputRef:      &pt.findField,
			inputDisabled: disabled,
			stepDisabled:  func() bool { return disabled() || pt.findQuerySig.Get() == "" },
			status:        func() string { return pdfFindMessage(pt.stateSig.Get().Find) },
			onChange:      pt.viewer.ClearFind,
			onStep: func(delta int) {
				if delta < 0 {
					pt.find(pdf.FindBackward)
				} else {
					pt.find(pdf.FindForward)
				}
			},
			onClose: pt.closeFind,
		})
	})
}

func pdfViewerSplit(pt *pdfTab) {
	sp := quietSplit(
		pt.outlineWidthSig,
		func(t *ui.Theme) s.Color { return t.Border },
		func() { pdfOutlinePane(pt) },
		func() { pt.viewer.View() },
	).Reset(pdfOutlineDefault).LimitsFunc(func(room float32) ui.SplitLimits {
		return ui.SplitLimits{
			FirstMin: pdfOutlineMin,
			FirstMax: max(room*0.42, pdfOutlineMin),
		}
	}).Collapsed(pt.outlineHiddenSig)
	sp.Style(s.Grow(1), s.MinHeight(0))
}

func pdfOutlinePane(pt *pdfTab) {
	rowsMemo := ui.NewMemoFunc(pt.outlineRows, nil)
	ui.Column().Label("文档大纲").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
	).Children(func() {
		ui.Row().Style(
			s.Height(controlHeightMD), s.Padding(0, space3), s.Align(s.Center), s.NoShrink(true),
			s.BorderColor(tokenBorderSubtle), s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Text("大纲").Style(
				s.FontSize(captionSize), s.FontWeight(s.Semibold),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(space1)).Children(func() {
			pdfOutlineBody(pt, rowsMemo)
		})
	})
}

func pdfOutlineBody(pt *pdfTab, rowsMemo *ui.Memo[[]pdfOutlineRow]) {
	ui.Dynamic(func() {
		switch {
		case pt.outlineLoadingSig.Get():
			pdfOutlineHint("正在读取大纲…", s.Palette.TextMuted)
		case pt.outlineSig.Get().Err != nil:
			errText := ""
			if err := pt.outlineSig.Peek().Err; err != nil {
				errText = err.Error()
			}
			pdfOutlineHint(errText, s.Palette.Danger)
		case len(pt.outlineSig.Get().Entries) == 0:
			pdfOutlineHint("无书签", s.Palette.TextMuted)
		default:
			ui.Show(func() bool { return pt.outlineSig.Get().Truncated }, func() {
				pdfOutlineHint("目录过长，仅展示部分条目", s.Palette.TextMuted)
			})
			ui.List(rowsMemo, func(r pdfOutlineRow) string { return r.key },
				func(row pdfOutlineRow, _ ui.ListRow) {
					pdfOutlineRowView(pt, row)
				}).Style(s.Grow(1), s.MinHeight(0))
		}
	})
}

func pdfOutlineHint(text string, color s.Color) {
	ui.Text(text).Style(
		s.FontSize(captionSize), s.TextColor(color), s.Padding(space2, space2),
	)
}

func pdfOutlineRowView(pt *pdfTab, row pdfOutlineRow) {
	entry := row.entry
	name := cmp.Or(entry.Title, "未命名书签")
	indent := float32(min(row.depth, pdfOutlineMaxStep) * pdfOutlineIndent)
	ui.Row().Style(
		s.Width(s.Fill), s.Align(s.Center), s.PaddingStart(indent),
	).Children(func() {
		if len(entry.Children) > 0 {
			expanded := func() bool { return pt.outlineExpanded.Has(row.key) }
			glyph := func() *ui.SVG {
				if expanded() {
					return chevronDownIcon
				}
				return chevronIcon
			}
			tip := func() string {
				if expanded() {
					return "收起 " + name
				}
				return "展开 " + name
			}
			uiIconButton(glyph, tip, controlHeightSM-4, false, false, func() {
				pt.outlineExpanded.Toggle(row.key)
			}).Expanded(expanded).Style(s.NoShrink(true))
		} else {
			ui.Box().Style(s.Width(controlHeightSM-4), s.NoShrink(true))
		}
		if entry.Page <= 0 {
			ui.Text(name).Style(
				s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
				s.Padding(0, space2),
			)
			return
		}
		isCurrent := func() bool { return pt.stateSig.Get().Page == entry.Page }
		btn := ui.ButtonBase().Key("pdf-outline-"+row.key).
			Style(pdfOutlineItemStyle, s.When(isCurrent, selectedFillStyle)).
			Label(name).Tooltip(name).
			OnClick(func() { pt.viewer.GoToOutline(entry) }).
			Children(func() {
				ui.Text(name).Style(
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(uiSize),
					s.When(isCurrent, s.TextColor(s.Palette.Accent)),
				)
				ui.Text(strconv.Itoa(entry.Page)).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoShrink(true),
				)
			})
		ui.Effect(func() {
			if isCurrent() {
				btn.Current(ui.CurrentPage)
			} else {
				btn.Current(ui.CurrentNone)
			}
		})
	})
}

func (a *App) pdfPasswordView(tb *fileTab, pt *pdfTab) {
	ui.Column().Style(
		s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Padding(space6),
	).Children(func() {
		ui.Column().Style(s.Width(pdfPasswordCardW), s.Gap(space3)).Children(func() {
			ui.Text("此 PDF 受密码保护").Style(
				s.FontSize(bodySize), s.FontWeight(s.Semibold),
			)
			ui.Text(func() string {
				if pt.passwordWrongSig.Get() {
					return "密码不正确，请重新输入"
				}
				return "请输入密码以解锁查看"
			}).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.When(pt.passwordWrongSig, s.TextColor(s.Palette.Danger)),
			)
			uiTextField("pdf-password", pt.passwordInputSig, "输入密码", pt.passwordWrongSig).
				Password(true).OnSubmit(pt.submitPassword).
				AutoFocus().Label("PDF 密码")
			ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
				ui.Show(func() bool {
					tb.rev.Get()
					return !tb.gone
				}, func() {
					uiButton(btnSecondary, nil, "在默认应用中打开", false, func() {
						if err := mygo.Shell.OpenPath(tb.path); err != nil {
							a.showToast("打开失败：" + err.Error())
						}
					})
				})
				uiButton(btnPrimary, nil, "解锁", false, pt.submitPassword)
			})
		})
	})
}
