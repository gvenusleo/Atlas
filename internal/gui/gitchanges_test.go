package gui

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
	data := readChange(repo, cm.files[0], false, false)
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

func TestReadChangeWhitespaceLargeAndPureRename(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	writeTestFile(t, repo, "ws.go", "package p\n\nfunc f() {\n\ta := 1\n\tb := 2\n}\n")
	writeTestFile(t, repo, "app/[id]/page.tsx", "export const x = 1\n")
	writeTestFile(t, repo, "pure.txt", "same content\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "init")

	// 纯空白改动、含 glob 特殊字符路径的实质改动与纯重命名。
	writeTestFile(t, repo, "ws.go", "package p\n\nfunc f() {\n    a := 1\n    b := 2\n}\n")
	writeTestFile(t, repo, "app/[id]/page.tsx", "export const x = 2\n")
	runGit(t, repo, "mv", "pure.txt", "pure_renamed.txt")
	// 大于 1 MiB 软上限的未跟踪文本文件。
	big := strings.Repeat("0123456789abcdef\n", 70000)
	writeTestFile(t, repo, "big.txt", big)

	set := loadChanges(repo, changeScope{kind: scopeUncommitted})
	byPath := map[string]fileChange{}
	for _, f := range set.files {
		byPath[f.path] = f
	}

	// 忽略空白后无差异。
	wsOnly := readChange(repo, byPath["ws.go"], true, false)
	if wsOnly.kind != diffViewInfo || !wsOnly.wsNoDiff {
		t.Fatalf("纯空白改动忽略空白结果 = %+v，期望 wsNoDiff=true", wsOnly)
	}
	// 加入实质修改后，忽略空白应返回补丁且行号映射到真实行。
	writeTestFile(t, repo, "ws.go", "package p\n\nfunc f() {\n    a := 1\n    b := 99\n}\n")
	set = loadChanges(repo, changeScope{kind: scopeUncommitted})
	for _, f := range set.files {
		byPath[f.path] = f
	}
	wsPatch := readChange(repo, byPath["ws.go"], true, false)
	if wsPatch.kind != diffViewText || wsPatch.patch == nil || len(wsPatch.newLines) == 0 {
		t.Fatalf("忽略空白实质改动结果 = %+v，期望返回补丁与行号映射", wsPatch)
	}
	// 校验补丁里的行号能映射回 b := 99 所在的 0 基第 4 行。
	if !slices.Contains(wsPatch.newLines, 4) {
		t.Fatalf("newLines = %v，期望包含 0 基第 4 行", wsPatch.newLines)
	}

	// 含 [id] 路径开启忽略空白时不应被 glob 误吞。
	bracketPatch := readChange(repo, byPath["app/[id]/page.tsx"], true, false)
	if bracketPatch.kind != diffViewText || bracketPatch.patch == nil {
		t.Fatalf("含 [id] 路径忽略空白失败：%+v", bracketPatch)
	}

	// 纯重命名返回信息卡片。
	pure := readChange(repo, byPath["pure_renamed.txt"], false, false)
	if pure.kind != diffViewInfo || !strings.Contains(pure.detail, "pure.txt") {
		t.Fatalf("纯重命名结果 = %+v", pure)
	}

	// 大文件默认拦截但允许强制加载。
	soft := readChange(repo, byPath["big.txt"], false, false)
	if soft.kind != diffViewNote || !soft.canForce {
		t.Fatalf("超软上限大文件 = %+v，期望 canForce=true", soft)
	}
	forced := readChange(repo, byPath["big.txt"], false, true)
	if forced.kind != diffViewText || len(forced.after) != len(big) {
		t.Fatalf("强制加载大文件失败：kind=%v len=%d", forced.kind, len(forced.after))
	}
}

func TestCompactTreeStreamCountAndViewLRU(t *testing.T) {
	// 1. 单支目录压缩，以及同名文件与目录共存不冲突。
	cp := &changePanel{seen: map[string]bool{}}
	cp.buildCompactTree([]fileChange{
		{path: "a/b/c/one.go"},
		{path: "a/b/c/two.go"},
		{path: "foo"},
		{path: "foo/bar.go"},
		{path: "x/y/only.go"},
	})
	if !slices.Equal(cp.roots, []string{"a/b/c/", "foo/", "x/y/", "foo"}) {
		t.Fatalf("压缩根目录 = %v，期望 [a/b/c/ foo/ x/y/ foo]", cp.roots)
	}
	if cp.nodeLabel("a/b/c/") != "a/b/c" || cp.nodeLabel("x/y/") != "x/y" {
		t.Fatalf("压缩标签 = %v", cp.labels)
	}
	cp.paths = nil
	cp.appendFiles(cp.roots)
	if !slices.Contains(cp.paths, "foo") || !slices.Contains(cp.paths, "foo/bar.go") {
		t.Fatalf("同名文件与目录共存时 paths 丢失项：%v", cp.paths)
	}

	// 2. 流式计数排除二进制并遵守预算。
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(bin, bytes.Repeat([]byte{0x00, 'a', '\n'}, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := streamLineCount(bin); n != 0 {
		t.Fatalf("二进制文件计数 = %d，期望 0", n)
	}
	txt := filepath.Join(dir, "u.txt")
	if err := os.WriteFile(txt, []byte("第一行\n第二行\n第三行"), 0o644); err != nil {
		t.Fatal(err)
	}
	budget := &untrackedBudget{files: 1, bytes: 1024}
	if n := budget.count(txt); n != 3 {
		t.Fatalf("UTF-8 文本计数 = %d，期望 3", n)
	}
	if n := budget.count(txt); n != 0 {
		t.Fatalf("预算耗尽后计数 = %d，期望 0", n)
	}

	// 3. LRU 缓存淘汰并保留滚动位置。
	cp = &changePanel{
		selected: "keep.go",
		views:    map[string]*changeView{},
		scrollY:  map[string]float64{},
	}
	for i := range changeViewCacheLimit + 5 {
		p := filepath.ToSlash(filepath.Join("f", string(rune('a'+i))+".go"))
		d := &editor.DiffState{Old: editor.NewBuffer("a"), New: editor.NewBuffer("b")}
		d.SetScrollY(float64(i * 10))
		cp.views[p] = &changeView{path: p, used: uint64(i + 1), diff: d}
	}
	cp.views["keep.go"] = &changeView{path: "keep.go", used: 1}
	cp.pruneViews(false)
	if len(cp.views) != changeViewCacheLimit {
		t.Fatalf("LRU 裁剪后缓存数 = %d，期望 %d", len(cp.views), changeViewCacheLimit)
	}
	if _, ok := cp.views["keep.go"]; !ok {
		t.Fatal("当前选中的 keep.go 不应被淘汰")
	}
	if len(cp.scrollY) == 0 {
		t.Fatal("淘汰的视图应记录滚动位置")
	}
}
