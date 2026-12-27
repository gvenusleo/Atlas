package desktop

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	maxImages = 6 // 一条消息最多带几张图片

	// noImagesHint 在当前模型不支持图片输入时提示开启路径。
	noImagesHint = "当前模型不支持图片输入，可在设置的「模型服务」中为此模型开启「图片输入」"
	// noExternalImagesHint 在外部 Agent 未声明图片能力时给出准确提示。
	noExternalImagesHint = "当前外部 Agent 不支持图片输入"
)

func (ch *chat) noImagesHint() string {
	if ch.agentID != "" {
		return noExternalImagesHint
	}
	return noImagesHint
}

// imageExts 是可以当作图片的文件的扩展名（小写，不带点）。
var imageExts = []string{"png", "jpg", "jpeg", "webp", "gif"}

// isImageFile 按扩展名判断路径是否可以当作图片。
func isImageFile(path string) bool {
	return slices.Contains(imageExts, strings.TrimPrefix(extOf(path), "."))
}

// imageFiles 取出这些路径里按扩展名是图片的。
func imageFiles(paths []string) []string {
	return slices.DeleteFunc(slices.Clone(paths), func(path string) bool {
		return !isImageFile(path)
	})
}

// attachment 是输入框里待发送的一张图片。
type attachment struct {
	id     int
	name   string                // 提示与悬停时显示的文件名
	image  protocol.ContentBlock // 整理好的图片
	bitmap *ui.Bitmap            // 缩略图；解码失败时为空
}

// promptDraft 是输入框里尚未提交的文字与图片。
type promptDraft struct {
	input       string
	attachments []*attachment
	preparing   int
}

func (d *promptDraft) hasDraft() bool {
	return strings.TrimSpace(d.input) != "" || len(d.attachments) != 0
}

// draftPrompt 把输入框里的文字与图片排成一条消息的内容：文字在前，图片在后。
func draftPrompt(text string, attachments []*attachment) []protocol.ContentBlock {
	var prompt []protocol.ContentBlock
	if text != "" {
		prompt = append(prompt, protocol.Text(text))
	}
	for _, f := range attachments {
		prompt = append(prompt, f.image)
	}
	return prompt
}

// imageBusy 报告当前会话是否正在选图或后台整理图片，期间禁止切换草稿、发送或淘汰会话。
func (ch *chat) imageBusy() bool {
	return ch.picking > 0 || ch.preparing > 0
}

// pickImages 让用户选图片文件，加进会话的待发送图片。
// 选图对话框打开期间仅记 picking 保护草稿，不渲染加载占位块；用户确认选中文件后才在 addImage 中进入 preparing。
func (a *App) pickImages(ch *chat) {
	if ch.picking > 0 {
		return
	}
	ch.picking++
	ch.bump()
	openDialog := a.openImageDialog
	if openDialog == nil {
		openDialog = func() ([]string, error) {
			return mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:   a.win,
				Title:    "选择图片",
				Filters:  []mygo.FileFilter{{Name: "图片", Extensions: imageExts}},
				Multiple: true,
			})
		}
	}
	go func() {
		paths, err := openDialog()
		a.post(func() {
			ch.picking--
			if !a.chatActive(ch) {
				return
			}
			ch.bump()
			if err == nil {
				a.addImageFiles(ch, paths)
			}
		})
	}()
}

// addImageFiles 把这些文件当作图片加进会话的待发送图片。
func (a *App) addImageFiles(ch *chat, paths []string) {
	for _, path := range paths {
		a.addImage(ch, filepath.Base(path), func() (io.ReadCloser, error) {
			return os.Open(path)
		})
	}
}

// dropFiles 添加拖入的图片，并返回其余要写入草稿的路径。
func (a *App) dropFiles(ch *chat, paths []string) []string {
	var images, mentions []string
	for _, path := range paths {
		if isImageFile(path) {
			images = append(images, path)
		} else {
			mentions = append(mentions, path)
		}
	}
	a.addImageFiles(ch, images)
	return mentions
}

// pasteImages 处理粘贴：剪贴板里有图片文件，或没有文字只有图片（如截图）时，把图片加进
// 待发送图片并返回 true，输入框不再粘贴；其余返回 false，照常粘贴文字。text 是剪贴板里的文字。
// 这里只看剪贴板有哪些格式，图片数据到后台再读，粘贴大截图不会卡住界面。
func (a *App) pasteImages(ch *chat, text string) bool {
	formats := mygo.Clipboard.Formats()
	if slices.Contains(formats, transfer.FileList) || slices.Contains(formats, transfer.URIList) {
		if files, err := mygo.Clipboard.ReadFiles(); err == nil {
			if images := imageFiles(files); len(images) > 0 {
				a.addImageFiles(ch, images)
				return true
			}
		}
	}
	if text != "" || !slices.Contains(formats, transfer.PNG) {
		return false
	}
	a.addImage(ch, "粘贴的图片", func() (io.ReadCloser, error) {
		data, err := mygo.Clipboard.ReadFormat(transfer.PNG)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	})
	return true
}

// addImage 在后台读取并整理一张图片，成功后加进会话的待发送图片，失败时提示原因。
// 整理期间 preparing 不为零，输入框上方显示等待的方块，也不能发送。
func (a *App) addImage(ch *chat, name string, open func() (io.ReadCloser, error)) {
	switch {
	case !ch.acceptsImages():
		a.showToast(ch.noImagesHint())
		return
	case len(ch.attachments)+ch.preparing >= maxImages:
		a.showToast(fmt.Sprintf("一条消息最多带 %d 张图片", maxImages))
		return
	}
	ch.preparing++
	ch.bump()
	go func() {
		img, bitmap, err := loadImage(open)
		a.post(func() {
			ch.preparing--
			if !a.chatActive(ch) {
				return
			}
			if err != nil {
				ch.bump()
				a.showToast(name + "：" + err.Error())
				return
			}
			ch.next++
			ch.attachments = append(ch.attachments,
				&attachment{id: ch.next, name: name, image: img, bitmap: bitmap})
			ch.bump()
		})
	}()
}

// loadImage 读取并整理图片，再解出缩略图；缩略图解不出来不影响发送。
func loadImage(open func() (io.ReadCloser, error)) (protocol.ContentBlock, *ui.Bitmap, error) {
	r, err := open()
	if err != nil {
		return protocol.ContentBlock{}, nil, err
	}
	defer r.Close()
	prepared, err := imaging.Prepare(r)
	if err != nil {
		return protocol.ContentBlock{}, nil, err
	}
	img := protocol.Image(prepared.Data, prepared.MIMEType)
	bitmap, _ := decodePicture(img, userPictureEdge)
	return img, bitmap, nil
}
