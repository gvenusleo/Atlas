package gui

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type fileCreateForm struct {
	ch       *chat
	cwd      string
	gen      int
	parent   string
	dir      bool
	name     string
	err      string
	creating bool
}

type fileDeleteAsk struct {
	ch    *chat
	cwd   string
	gen   int
	rel   string
	isDir bool
}

type fileRenameForm struct {
	ch   *chat
	cwd  string
	gen  int
	rel  string
	name string
	err  string
	busy bool
}

func (f *fileCreateForm) matchesChat(ch *chat) bool {
	return ch == f.ch && ch.cwd == f.cwd && ch.files != nil && ch.files.gen == f.gen
}

func (f *fileDeleteAsk) matchesChat(ch *chat) bool {
	return ch == f.ch && ch.cwd == f.cwd && ch.files != nil && ch.files.gen == f.gen
}

func (f *fileRenameForm) matchesChat(ch *chat) bool {
	return ch == f.ch && ch.cwd == f.cwd && ch.files != nil && ch.files.gen == f.gen
}

func (a *App) beginFileCreate(ch *chat, parent string, dir bool) {
	if parent == "." {
		parent = ""
	}
	a.fileCreate = &fileCreateForm{
		ch: ch, cwd: ch.cwd, gen: ch.files.gen, parent: parent, dir: dir,
	}
}

func (a *App) beginFileDelete(ch *chat, rel string) {
	a.fileDelete = &fileDeleteAsk{
		ch: ch, cwd: ch.cwd, gen: ch.files.gen, rel: rel, isDir: ch.files.isDir[rel],
	}
}

func (a *App) beginFileRename(ch *chat, rel string) {
	a.fileRename = &fileRenameForm{
		ch: ch, cwd: ch.cwd, gen: ch.files.gen, rel: rel, name: path.Base(rel),
	}
}

func (a *App) createEntry(f *fileCreateForm) {
	if a.fileCreate != f || !f.matchesChat(a.current) || f.creating {
		return
	}
	name := strings.TrimSpace(f.name)
	switch {
	case name == "":
		f.err = "请输入名称"
		return
	case name == "." || !fs.ValidPath(name) || !filepath.IsLocal(filepath.FromSlash(name)) ||
		strings.ContainsAny(name, "\\\x00"):
		f.err = "请输入相对路径，各级名称之间使用 /，不能包含空名称、. 或 .."
		return
	}
	for part := range strings.SplitSeq(name, "/") {
		if skipped(part) {
			f.err = "文件树不显示路径中的名称，请使用其他名称"
			return
		}
	}
	rel := path.Join(f.parent, name)
	abs, dir := filepath.Join(f.cwd, rel), f.dir
	if a.wt.recoveries[f.ch.id].Root != "" || !a.beginFileWrite(abs) {
		f.err = "工作树不可用，请稍后再试或先恢复工作树"
		return
	}
	f.creating, f.err = true, ""
	go func() {
		err := createPath(abs, dir)
		a.win.Update(func() {
			a.endFileWrite(abs)
			a.finishFileCreate(f, rel, err)
		})
	}()
}

func createPath(abs string, dir bool) error {
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	if dir {
		return os.Mkdir(abs, 0o755)
	}
	file, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	return file.Close()
}

func (a *App) finishFileCreate(f *fileCreateForm, rel string, err error) {
	if a.fileCreate != f || !f.matchesChat(a.current) {
		return
	}
	f.creating = false
	if err != nil {
		f.err = "创建失败：" + err.Error()
		if errors.Is(err, fs.ErrExist) {
			f.err = "已存在同名文件或目录，请使用其他名称"
		}
		return
	}
	ch, fp := f.ch, f.ch.files
	fp.filter = ""
	fp.isDir[rel] = f.dir
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		fp.isDir[dir] = true
		fp.tree.Open.Add(dir)
		a.readDir(ch, dir)
	}
	a.readDir(ch, "")
	a.loadPaths(ch)
	fp.shown = fp.activeRel(ch.cwd)
	fp.chosen.Clear()
	fp.chosen.Add(rel)
	fp.reveal = rel
	if !f.dir {
		a.openFile(ch, rel)
	}
	a.fileCreate = nil
}

func (a *App) renameEntry(f *fileRenameForm) {
	if a.fileRename != f || !f.matchesChat(a.current) || f.busy {
		return
	}
	name := strings.TrimSpace(f.name)
	switch {
	case name == "":
		f.err = "请输入新名称"
		return
	case name == "." || !filepath.IsLocal(name) ||
		strings.ContainsAny(name, "/\\\x00") || skipped(name):
		f.err = "名称格式不合法或属于隐藏过滤名称"
		return
	}
	if name == path.Base(f.rel) {
		a.fileRename = nil
		return
	}
	parent := path.Dir(f.rel)
	if parent == "." {
		parent = ""
	}
	newRel := path.Join(parent, name)
	oldAbs := filepath.Join(f.cwd, filepath.FromSlash(f.rel))
	newAbs := filepath.Join(f.cwd, filepath.FromSlash(newRel))
	for file := range a.fileWrites {
		if insideWorktree(oldAbs, file) || insideWorktree(newAbs, file) {
			f.err = "请等待相关文件写入完成"
			return
		}
	}
	for _, tb := range f.ch.files.tabs {
		if (tb.loading || tb.reloading) && insideWorktree(oldAbs, tb.path) {
			f.err = "请等待相关文件读取完成"
			return
		}
	}
	if a.wt.recoveries[f.ch.id].Root != "" || a.worktreeBlocked(newAbs) ||
		!a.beginFileWrite(oldAbs) {
		f.err = "工作树不可用，请稍后再试或先恢复工作树"
		return
	}
	a.beginFileWrite(newAbs)
	f.busy, f.err = true, ""
	go func() {
		err := renameWithoutReplace(oldAbs, newAbs)
		a.win.Update(func() {
			a.endFileWrite(oldAbs)
			a.endFileWrite(newAbs)
			a.finishFileRename(f, oldAbs, newAbs, newRel, parent, err)
		})
	}()
}

func (a *App) finishFileRename(
	f *fileRenameForm, oldAbs, newAbs, newRel, parent string, err error,
) {
	current := a.fileRename == f
	f.busy = false
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			f.err = "目标路径已存在同名文件或目录"
		} else {
			f.err = "重命名失败：" + err.Error()
		}
		if !current {
			a.toast = f.err
		}
		return
	}
	ch := f.ch
	if !f.matchesChat(ch) || !a.chatActive(ch) {
		return
	}
	fp := ch.files
	for _, tb := range fp.tabs {
		if tb.path == oldAbs {
			tb.path = newAbs
			tb.onSave = func() { a.saveTab(ch, tb, nil) }
		} else if strings.HasPrefix(tb.path, oldAbs+string(filepath.Separator)) {
			relSub := strings.TrimPrefix(tb.path, oldAbs)
			tb.path = newAbs + relSub
			tb.onSave = func() { a.saveTab(ch, tb, nil) }
		}
	}
	a.readDir(ch, parent)
	a.loadPaths(ch)
	fp.chosen.Clear()
	fp.chosen.Add(newRel)
	fp.reveal = newRel
	if current {
		a.fileRename = nil
	}
}
