package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Atlas Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Atlas Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadChangesScopesAndRename(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	writeTestFile(t, repo, "a/b/old.txt",
		"line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\n")
	writeTestFile(t, repo, "keep.txt", "alpha\nbeta\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "初始提交")
	firstCommit := runGit(t, repo, "rev-parse", "HEAD")

	// 切到 feature 分支做一次提交，同时在 main 上另做提交以验证三点 merge-base 语义。
	runGit(t, repo, "switch", "-c", "feat")
	writeTestFile(t, repo, "feat.txt", "feature line\n")
	runGit(t, repo, "add", "feat.txt")
	runGit(t, repo, "commit", "-m", "功能提交")
	featCommit := runGit(t, repo, "rev-parse", "HEAD")

	runGit(t, repo, "switch", "main")
	writeTestFile(t, repo, "main_only.txt", "on main\n")
	runGit(t, repo, "add", "main_only.txt")
	runGit(t, repo, "commit", "-m", "主分支推进")

	runGit(t, repo, "switch", "feat")
	// 制造已暂存重命名+微改、未暂存修改、未跟踪文件。
	runGit(t, repo, "mv", "a/b/old.txt", "a/b/new.txt")
	writeTestFile(t, repo, "a/b/new.txt",
		"line1\nline2 changed\nline3\nline4\nline5\nline6\nline7\nline8\nline9\n")
	runGit(t, repo, "add", "a/b/new.txt")
	writeTestFile(t, repo, "keep.txt", "alpha\nbeta modified\n")
	writeTestFile(t, repo, "untracked.txt", "中文一行\n第二行")

	// 1. 未提交更改：包含重命名统计、未暂存、未跟踪，且正确标记 hasStaged/hasUnstaged。
	uncommitted := loadChanges(repo, changeScope{kind: scopeUncommitted})
	if uncommitted.err != "" || !uncommitted.hasStaged || !uncommitted.hasUnstaged {
		t.Fatalf("未提交范围元数据异常：%+v", uncommitted)
	}
	byPath := map[string]fileChange{}
	for _, f := range uncommitted.files {
		byPath[f.path] = f
	}
	rn, ok := byPath["a/b/new.txt"]
	if !ok || rn.kind != changeRenamed || rn.origRel != "a/b/old.txt" {
		t.Fatalf("重命名识别错误：%+v", rn)
	}
	if rn.added != 2 || rn.removed != 1 {
		t.Fatalf("重命名增删行数 = +%d -%d，期望 +2 -1", rn.added, rn.removed)
	}
	if ut := byPath["untracked.txt"]; ut.kind != changeAdded || ut.added != 2 {
		t.Fatalf("未跟踪文件行数统计错误：%+v", ut)
	}

	// 2. 仅已暂存与仅未暂存细分。
	staged := loadChanges(repo, changeScope{kind: scopeStaged})
	if len(staged.files) != 1 || staged.files[0].path != "a/b/new.txt" {
		t.Fatalf("已暂存范围 = %+v，期望仅包含 a/b/new.txt", staged.files)
	}
	unstaged := loadChanges(repo, changeScope{kind: scopeUnstaged})
	var unstagedPaths []string
	for _, f := range unstaged.files {
		unstagedPaths = append(unstagedPaths, f.path)
	}
	if !slices.Equal(unstagedPaths, []string{"keep.txt", "untracked.txt"}) {
		t.Fatalf("未暂存范围 = %v，期望 [keep.txt untracked.txt]", unstagedPaths)
	}

	// 3. 分支全部更改（merge-base 语义）：应包含 feat.txt 与工作区更改，不应把 main_only.txt 算作删除。
	branch := loadChanges(repo, changeScope{kind: scopeBranch, baseRef: "main"})
	if branch.err != "" {
		t.Fatalf("分支对比失败：%s", branch.err)
	}
	var branchPaths []string
	for _, f := range branch.files {
		branchPaths = append(branchPaths, f.path)
	}
	wantBranch := []string{"a/b/new.txt", "feat.txt", "keep.txt", "untracked.txt"}
	if !slices.Equal(branchPaths, wantBranch) {
		t.Fatalf("分支范围 = %v，期望 %v（不应误含 main_only.txt）", branchPaths, wantBranch)
	}

	// 4. 提交范围（普通提交、根提交与合并提交）。
	cm := loadChanges(repo, changeScope{kind: scopeCommit, commit: featCommit})
	if len(cm.files) != 1 || cm.files[0].path != "feat.txt" || cm.files[0].added != 1 {
		t.Fatalf("单提交范围 = %+v", cm.files)
	}
	root := loadChanges(repo, changeScope{kind: scopeCommit, commit: firstCommit})
	if len(root.files) != 2 {
		t.Fatalf("根提交文件数 = %d，期望 2", len(root.files))
	}
	data := readChange(repo, cm.files[0], false)
	if data.kind != diffViewText || data.after != "feature line\n" {
		t.Fatalf("读取提交内容错误：%+v", data)
	}
	// 制造一次非快进合并提交并验证 merge commit 相对第一父提交非空。
	runGit(t, repo, "reset", "--hard", "HEAD")
	runGit(t, repo, "switch", "main")
	runGit(t, repo, "merge", "--no-ff", "feat", "-m", "合并 feat")
	mergeCommit := runGit(t, repo, "rev-parse", "HEAD")
	merged := loadChanges(repo, changeScope{kind: scopeCommit, commit: mergeCommit})
	if len(merged.files) != 1 || merged.files[0].path != "feat.txt" {
		t.Fatalf("合并提交范围 = %+v，期望包含 feat.txt", merged.files)
	}
}

func TestLoadChangesFallsBackToRawWhenNumstatFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("仅在非 root Unix 环境下通过不可读权限触发 --numstat 失败")
	}
	t.Parallel()
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	writeTestFile(t, repo, "secret.txt", "before\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "初始提交")
	writeTestFile(t, repo, "secret.txt", "after\n")
	p := filepath.Join(repo, "secret.txt")
	if err := os.Chmod(p, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o644) })

	// 工作区已跟踪文件不可读时 --numstat 会失败但 --raw 成功；应降级返回文件列表与 0/0 统计。
	uncommitted := loadChanges(repo, changeScope{kind: scopeUncommitted})
	if uncommitted.err != "" {
		t.Fatalf("--numstat 失败时未降级返回：err=%s", uncommitted.err)
	}
	if len(uncommitted.files) != 1 || uncommitted.files[0].path != "secret.txt" ||
		uncommitted.files[0].added != 0 || uncommitted.files[0].removed != 0 {
		t.Fatalf("降级结果异常：%+v", uncommitted.files)
	}
}

func TestReadChangeFlagsMergeConflictMarkers(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	writeTestFile(t, repo, "conflict.txt", "head\nline\ntail\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "初始提交")

	runGit(t, repo, "switch", "-c", "side")
	writeTestFile(t, repo, "conflict.txt", "head\nside\ntail\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "侧支提交")

	runGit(t, repo, "switch", "main")
	writeTestFile(t, repo, "conflict.txt", "head\nmain\ntail\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "主支提交")

	mergeCmd := exec.CommandContext(t.Context(), "git", "-C", repo, "merge", "side")
	mergeCmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Atlas Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Atlas Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	if err := mergeCmd.Run(); err == nil {
		t.Fatal("预期 git merge 产生冲突，实际却成功合并")
	}

	cs := loadChanges(repo, changeScope{kind: scopeUncommitted})
	if len(cs.files) != 1 || cs.files[0].kind != changeConflict {
		t.Fatalf("冲突识别异常：%+v", cs.files)
	}
	data := readChange(repo, cs.files[0], false)
	want := []editor.DiffFlag{{Side: editor.DiffNew, First: 1, Last: 5}}
	if data.kind != diffViewText || !slices.Equal(data.flags, want) {
		t.Fatalf("冲突标记行区间 = %+v (kind=%v)，期望 %+v", data.flags, data.kind, want)
	}

	// 含孤立未闭合起始标记后再接正常冲突块时，不应把中间正常正文一并吞并标黄。
	writeTestFile(
		t, repo, "conflict.txt",
		"<<<<<<< orphan\nnormal line\n<<<<<<< HEAD\na\n=======\nb\n>>>>>>> side\n",
	)
	data = readChange(repo, cs.files[0], false)
	wantTwo := []editor.DiffFlag{
		{Side: editor.DiffNew, First: 0, Last: 0},
		{Side: editor.DiffNew, First: 2, Last: 6},
	}
	if !slices.Equal(data.flags, wantTwo) {
		t.Fatalf("未闭合标记后冲突区间 = %+v，期望 %+v", data.flags, wantTwo)
	}

	// 解决冲突清除标记后不应再产出警告行区间。
	writeTestFile(t, repo, "conflict.txt", "head\nresolved\ntail\n")
	data = readChange(repo, cs.files[0], false)
	if len(data.flags) != 0 {
		t.Fatalf("已清除冲突标记仍残留 flags：%+v", data.flags)
	}
}
