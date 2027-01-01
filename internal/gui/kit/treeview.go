package kit

import (
	"cmp"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TreeRowMetrics 定义文件树与更改树节点行内容的字号与图标尺寸。
type TreeRowMetrics struct {
	FontSize float32
	IconSize float32
}

// ChangeStatus 是更改列表项的语义状态分类，避免按展示字符隐式推断颜色。
type ChangeStatus uint8

const (
	ChangeStatusUnknown ChangeStatus = iota
	ChangeStatusModified
	ChangeStatusAdded
	ChangeStatusDeleted
	ChangeStatusRenamed
	ChangeStatusConflict
)

// ChangeScope 是更改面板的审阅范围分类，供跨端共享空态文案使用。
type ChangeScope uint8

const (
	ChangeScopeUnknown ChangeScope = iota
	ChangeScopeUncommitted
	ChangeScopeStaged
	ChangeScopeUnstaged
	ChangeScopeBranch
	ChangeScopeCommit
)

// TreeChevron 绘制带旋转过渡的目录折叠箭头，供桌面端与移动端树节点共用。
func TreeChevron(open func() bool, size float32) {
	ui.Icon(ChevronIcon).Style(
		s.FontSize(size), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		ChevronAnimAttr,
		s.Rotate(func() float32 {
			if open() {
				return 90
			}
			return 0
		}),
	)
}

// FolderStateIcon 按目录展开状态绘制 Lucide 闭合或打开文件夹图标。
func FolderStateIcon(open func() bool, size float32) {
	ui.Icon(func() *ui.SVG {
		if open() {
			return FolderOpenIcon
		}
		return FolderIcon
	}).Style(s.FontSize(size), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
}

// TreeDirContent 渲染目录行的开闭文件夹图标与主文字色目录名，返回文本元素以便按需附加提示。
func TreeDirContent[V ui.StringValue](
	open func() bool, label V, m TreeRowMetrics,
) ui.Element {
	FolderStateIcon(open, m.IconSize)
	return ui.Text(label).Style(
		s.FontSize(m.FontSize), s.TextColor(s.Palette.Text),
		s.SingleLine(true), s.Grow(1), s.MinWidth(0),
	)
}

// TreeFileContent 渲染单行文件节点的类型图标与主文字色文件名，返回文本元素以便按需附加提示。
func TreeFileContent[V ui.StringValue](
	rel string, label V, m TreeRowMetrics,
) ui.Element {
	RenderFileIconSized(FileIcon(rel), m.IconSize)
	return ui.Text(label).Style(
		s.FontSize(m.FontSize), s.TextColor(s.Palette.Text),
		s.SingleLine(true), s.Grow(1), s.MinWidth(0),
	)
}

// ChangeEmptyCopy 返回各审阅范围下无改动时的空态标题与提示说明。
func ChangeEmptyCopy(scope ChangeScope, resolvedBase string) (title, hint string) {
	switch scope {
	case ChangeScopeUncommitted:
		return "没有更改", "工作目录与 HEAD 一致"
	case ChangeScopeStaged:
		return "没有已暂存更改", "暂存区与 HEAD 一致"
	case ChangeScopeUnstaged:
		return "没有未暂存更改", "工作区与暂存区一致"
	case ChangeScopeBranch:
		base := cmp.Or(resolvedBase, "基准分支")
		return "没有分支更改", fmt.Sprintf("当前工作区相对 %s 没有差异", base)
	case ChangeScopeCommit:
		return "此提交没有文件更改", "该提交在当前目录下未修改文件"
	default:
		return "没有更改", "当前范围下没有文件差异"
	}
}

// ChangeStatusColor 返回更改语义状态对应的颜色；未知状态回退为次要文字色。
func ChangeStatusColor(status ChangeStatus) s.Color {
	switch status {
	case ChangeStatusAdded:
		return s.Palette.Success
	case ChangeStatusDeleted, ChangeStatusConflict:
		return s.Palette.Danger
	case ChangeStatusRenamed:
		return s.Palette.Accent
	case ChangeStatusModified:
		return s.Palette.Warning
	default:
		return s.Palette.TextMuted
	}
}

// ChangeKindTag 渲染更改列表中按语义状态着色的单字符状态标记。
func ChangeKindTag(
	letter func() string, status func() ChangeStatus, fontSize float32, weight s.Weight,
) {
	ui.Text(letter).Style(
		s.FontSize(fontSize), s.FontWeight(weight),
		s.TextColor(func() s.Color { return ChangeStatusColor(status()) }),
		s.SingleLine(true), s.NoShrink(true),
	)
}
