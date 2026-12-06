package gui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestRestoreChangeUsesLiteralRepositoryPath(t *testing.T) {
	repo := testRepo(t)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "file*.txt"
	if runtime.GOOS == "windows" {
		name = "file[1].txt"
	}
	selected, neighbor := filepath.Join(sub, name), filepath.Join(sub, "file1.txt")
	for _, file := range []string{selected, neighbor} {
		writeChangeTestFile(t, file, "原文\n")
	}
	testGit(t, repo, "add", ".")
	testGit(t, repo, "commit", "-m", "保存原文")
	for _, file := range []string{selected, neighbor} {
		writeChangeTestFile(t, file, "修改\n")
	}
	files, err := loadRepoChanges(t.Context(), sub)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(files, func(f fileChange) bool { return f.path == name })
	if i < 0 {
		t.Fatal("子目录的修改未列出")
	}
	if err := restoreChange(sub, files[i], func(path string) error {
		t.Fatalf("尝试移走已跟踪文件 %s", path)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	checkChangeTestFile(t, selected, "原文\n")
	checkChangeTestFile(t, neighbor, "修改\n")
}

func TestCommitChangesPreservesOtherStagedFiles(t *testing.T) {
	repo := testRepo(t)
	testGit(t, repo, "config", "user.name", "Atlas Test")
	testGit(t, repo, "config", "user.email", "test@example.invalid")
	testGit(t, repo, "config", "commit.gpgsign", "false")
	testGit(t, repo, "config", "core.hooksPath", t.TempDir())
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"sub/old.txt", "sub/remove.txt", "outside.txt"} {
		writeChangeTestFile(t, filepath.Join(repo, file), file+"\n")
	}
	testGit(t, repo, "add", ".")
	testGit(t, repo, "commit", "-m", "保存原文")
	testGit(t, repo, "mv", "sub/old.txt", "sub/new.txt")
	if err := os.Remove(filepath.Join(sub, "remove.txt")); err != nil {
		t.Fatal(err)
	}
	writeChangeTestFile(t, filepath.Join(sub, "untracked.txt"), "新文件\n")
	writeChangeTestFile(t, filepath.Join(repo, "outside.txt"), "独立修改\n")
	testGit(t, repo, "add", "outside.txt")
	set := loadChanges(sub)
	if set.err != "" || len(set.files) != 3 {
		t.Fatalf("读取更改：%+v", set)
	}
	repos := changesByRepository(set.files)
	repos["不存在的仓库"] = set.files
	message, ok := commitChanges(sub, "提交面板中的文件", repos)
	if ok || !strings.Contains(message, "已提交 .") || !strings.Contains(message, "不存在的仓库") {
		t.Fatalf("跨仓库部分成功时的提示：%s", message)
	}
	if staged := testGit(t, repo, "diff", "--cached", "--name-only"); staged != "outside.txt" {
		t.Fatalf("剩余暂存文件 = %q，期望 outside.txt", staged)
	}
	want := "outside.txt\nsub/new.txt\nsub/untracked.txt"
	if got := testGit(t, repo, "ls-tree", "-r", "--name-only", "HEAD"); got != want {
		t.Fatalf("提交文件树 = %q，期望 %q", got, want)
	}
	if got := testGit(t, repo, "show", "HEAD:outside.txt"); got != "outside.txt" {
		t.Fatalf("提交包含面板以外的修改：%q", got)
	}
}

func TestRevertHunkChecksComparedContentAndPreservesLineEndings(t *testing.T) {
	repo := testRepo(t)
	testGit(t, repo, "config", "core.autocrlf", "false")
	name := filepath.Join(repo, "file.txt")
	before := "原文\r\n" + strings.Repeat("中间\r\n", 10) + "末尾\r\n"
	after := strings.Replace(before, "原文", "修改", 1)
	writeChangeTestFile(t, name, before)
	testGit(t, repo, "add", ".")
	testGit(t, repo, "commit", "-m", "保存原文")
	writeChangeTestFile(t, name, after)
	set := loadChanges(repo)
	if set.err != "" || len(set.files) != 1 {
		t.Fatalf("读取更改：%+v", set)
	}
	file := set.files[0]
	oldText, newText, note, stat := readChange(repo, file)
	if note != "" {
		t.Fatal(note)
	}
	v := &changeView{path: file.path, stat: stat}
	v.show(oldText, newText, "")
	if len(v.diff.Hunks()) != 1 {
		t.Fatal("应读到一处改动")
	}
	apply := v.hunkRevert(repo, file, 0)
	later := strings.Replace(after, "末尾", "新增", 1)
	writeChangeTestFile(t, name, later)
	if err := os.Chtimes(name, stat.mtime, stat.mtime); err != nil {
		t.Fatal(err)
	}
	if err := apply(); !errors.Is(err, errChanged) {
		t.Fatalf("修改后仍可还原旧对比：%v", err)
	}
	checkChangeTestFile(t, name, later)
	oldText, newText, note, v.stat = readChange(repo, file)
	if note != "" {
		t.Fatal(note)
	}
	v.show(oldText, newText, "")
	if err := v.hunkRevert(repo, file, 0)(); err != nil {
		t.Fatal(err)
	}
	checkChangeTestFile(t, name, strings.Replace(before, "末尾", "新增", 1))
	if v.diff.New.String() != editor.NewBuffer(later).String() {
		t.Fatal("还原任务提前改变了在界面显示的缓冲区")
	}
}

func TestRenameWithoutReplaceKeepsExistingDestination(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("平台不提供排他重命名")
	}
	dir := t.TempDir()
	from, to := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
	writeChangeTestFile(t, from, "源内容")
	writeChangeTestFile(t, to, "目标内容")
	if err := renameWithoutReplace(from, to); !errors.Is(err, os.ErrExist) {
		t.Fatalf("遇到已存在的目标时返回 %v", err)
	}
	checkChangeTestFile(t, from, "源内容")
	checkChangeTestFile(t, to, "目标内容")
	absent := filepath.Join(dir, "new-name")
	if err := renameWithoutReplace(from, absent); err != nil {
		t.Fatal(err)
	}
	checkChangeTestFile(t, absent, "源内容")
}

func writeChangeTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkChangeTestFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("读取 %s 得到 %q，期望 %q，错误：%v", path, data, want, err)
	}
}
