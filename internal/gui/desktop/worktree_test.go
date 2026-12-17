package desktop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gvenusleo/atlas/internal/protocol"
)

func testGit(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	base := []string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false",
		"-c", "user.name=Atlas Test", "-c", "user.email=test@example.invalid", "-C", cwd}
	out, err := exec.CommandContext(t.Context(), "git", append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func testRepo(t *testing.T) string {
	t.Helper()
	cwd := t.TempDir()
	testGit(t, cwd, "init", "-b", "main")
	testGit(t, cwd, "commit", "--allow-empty", "-m", "初始提交")
	return cwd
}

func testWorktreeRemoval(t *testing.T) (worktreeRecovery, worktreeEntry) {
	t.Helper()
	cwd := testRepo(t)
	if err := os.WriteFile(filepath.Join(cwd, ".gitignore"), []byte(".env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testGit(t, cwd, "add", ".gitignore")
	testGit(t, cwd, "commit", "-m", "忽略本机设置")
	list, err := readWorktrees(t.Context(), cwd)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "工作树 with space")
	target, err := createAtlasWorktree(t.Context(), cwd, dir, list.common, "demo", "atlas/demo")
	if err != nil {
		t.Fatal(err)
	}
	list, err = readWorktrees(t.Context(), cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.entries) != 2 || list.entries[1].cwd != target {
		t.Fatalf("工作树清单错误：%+v", list)
	}
	entry := list.entries[1]
	return worktreeRecovery{Root: target, Main: list.main, Common: list.common,
		Branch: entry.branch, Head: entry.head}, entry
}

func TestWorktreeRemovalPreservesFilesAndRecovery(t *testing.T) {
	record, entry := testWorktreeRemoval(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(record.Root, alias); err != nil {
		t.Fatal(err)
	}
	dir, kept := t.TempDir(), filepath.Join(t.TempDir(), "废纸篓")
	refs := []protocol.SessionInfo{{SessionID: "old", Cwd: alias}}
	// 最后一次检查之后才出现的本地文件也必须随检出一起保留。
	trash := func(staged string) error {
		if err := os.WriteFile(filepath.Join(staged, ".env"), []byte("local"), 0o600); err != nil {
			return err
		}
		return os.Rename(staged, kept)
	}
	saved, err := persistAndTrashWorktree(t.Context(), record.Main, dir, record, entry, refs,
		trash)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(kept, ".env"))
	if err != nil || string(data) != "local" {
		t.Fatalf("移除后未保留本地文件：%v", err)
	}
	loaded, err := loadWorktreeRecoveries(dir)
	if err != nil || loaded["old"] != saved || loaded["new"].Root != "" {
		t.Fatalf("恢复记录未限定到原会话：%+v，%v", loaded, err)
	}
	assertWorktreePathReuse(t, saved, loaded, alias)
	if err := restoreWorktreeSession(t.Context(), dir, "old", alias, saved); err != nil {
		t.Fatal(err)
	}
	if head := testGit(t, alias, "rev-parse", "HEAD"); head != record.Head {
		t.Fatalf("恢复到错误的提交：%s", head)
	}
	if loaded, err := loadWorktreeRecoveries(dir); err != nil || len(loaded) != 0 {
		t.Fatalf("恢复完成后仍有待恢复的会话：%+v，%v", loaded, err)
	}
}

func TestWorktreeRecoveryKeepsOtherSessionRecords(t *testing.T) {
	record, entry := testWorktreeRemoval(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(record.Root, alias); err != nil {
		t.Fatal(err)
	}
	dir, kept := t.TempDir(), filepath.Join(t.TempDir(), "废纸篓")
	refs := []protocol.SessionInfo{{SessionID: "root", Cwd: record.Root}, {SessionID: "alias", Cwd: alias}}
	saved, err := persistAndTrashWorktree(t.Context(), record.Main, dir, record, entry, refs,
		func(staged string) error { return os.Rename(staged, kept) })
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(testRepo(t), alias); err != nil {
		t.Fatal(err)
	}
	if err := restoreWorktreeSession(t.Context(), dir, "root", record.Root, saved); err != nil {
		t.Fatal(err)
	}
	if err := restoreWorktreeSession(t.Context(), dir, "alias", alias, saved); err == nil {
		t.Fatal("恢复时接受了已指向其他仓库的符号链接")
	}
	loaded, err := loadWorktreeRecoveries(dir)
	if err != nil || len(loaded) != 1 || loaded["alias"] != saved {
		t.Fatalf("未校验的会话丢失了恢复记录：%+v，%v", loaded, err)
	}
}

func assertWorktreePathReuse(
	t *testing.T, record worktreeRecovery, loaded map[string]worktreeRecovery, alias string,
) {
	t.Helper()
	newRepo := testRepo(t)
	newList, err := readWorktrees(t.Context(), newRepo)
	if err != nil {
		t.Fatal(err)
	}
	newRoot, err := createAtlasWorktree(t.Context(), newRepo, filepath.Dir(record.Root),
		newList.common, filepath.Base(record.Root), "new")
	if err != nil || newRoot != record.Root {
		t.Fatalf("同名工作树创建失败：%s，%v", newRoot, err)
	}
	if err := requireWorktreeRecovery(loaded["new"], newRoot); err != nil {
		t.Fatalf("旧记录阻止了新会话：%v", err)
	}
	if err := restoreWorktree(t.Context(), record, alias); err == nil {
		t.Fatal("恢复接受了同一路径的其他仓库")
	}
	testGit(t, newRepo, "worktree", "remove", "--", newRoot)
	testGit(t, record.Main, "worktree", "add", "-b", "other", "--", record.Root, "HEAD")
	if err := restoreWorktree(t.Context(), record, alias); err == nil {
		t.Fatal("恢复接受了同一路径的其他分支")
	}
	testGit(t, record.Main, "worktree", "remove", "--", record.Root)
}

func TestWorktreeRemovalStopsOrRollsBackOnFailure(t *testing.T) {
	record, entry := testWorktreeRemoval(t)
	refs := []protocol.SessionInfo{{SessionID: "old", Cwd: record.Root}}
	trash := func(string) error { t.Fatal("检出目录不应移入废纸篓"); return nil }
	untracked := filepath.Join(record.Root, "untracked.txt")
	if err := os.WriteFile(untracked, []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := persistAndTrashWorktree(t.Context(), record.Main, dir, record, entry, refs,
		trash); err == nil {
		t.Fatal("含未跟踪文件的工作树通过移除检查")
	}
	if err := os.Remove(untracked); err != nil {
		t.Fatal(err)
	}
	testGit(t, record.Root, "update-index", "--assume-unchanged", ".gitignore")
	if _, err := persistAndTrashWorktree(t.Context(), record.Main, dir, record, entry, refs,
		trash); err == nil {
		t.Fatal("无法检查本地改动的工作树通过移除检查")
	}
	testGit(t, record.Root, "update-index", "--no-assume-unchanged", ".gitignore")
	badDir := t.TempDir()
	badFile := filepath.Join(badDir, worktreeRecoveryFile)
	if err := os.WriteFile(badFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := persistAndTrashWorktree(t.Context(), record.Main, badDir, record, entry, refs,
		trash); err == nil {
		t.Fatal("恢复记录无法写入时仍继续移除")
	}
	trashErr := errors.New("废纸篓不可用")
	saved, err := persistAndTrashWorktree(t.Context(), record.Main, dir, record, entry, refs,
		func(string) error { return trashErr })
	if saved.Root != "" || !errors.Is(err, trashErr) {
		t.Fatalf("移入废纸篓失败后未回退：%+v，%v", saved, err)
	}
	if err := checkRestoredWorktree(t.Context(), record, record.Root); err != nil {
		t.Fatal(err)
	}
	if loaded, err := loadWorktreeRecoveries(dir); err != nil || len(loaded) != 0 {
		t.Fatalf("回退后仍有待恢复的会话：%+v，%v", loaded, err)
	}

	// 仅含被 Git 忽略文件的工作树允许移除，且忽略文件随检出目录一并移入废纸篓。
	ignored := filepath.Join(record.Root, ".env")
	if err := os.WriteFile(ignored, []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(t.TempDir(), "废纸篓")
	if count, err := countIgnoredFiles(t.Context(), record.Root); err != nil || count != 1 {
		t.Fatalf("移除确认框的忽略条目数 = %d，错误：%v", count, err)
	}
	if _, err := persistAndTrashWorktree(t.Context(), record.Main, dir, record, entry, refs,
		func(staged string) error { return os.Rename(staged, kept) }); err != nil {
		t.Fatalf("仅含被 Git 忽略文件的工作树未通过移除检查：%v", err)
	}
	data, err := os.ReadFile(filepath.Join(kept, ".env"))
	if err != nil || string(data) != "local" {
		t.Fatalf("移除后未保留被忽略的文件：%v", err)
	}
}
