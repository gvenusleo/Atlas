package workspace_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gvenusleo/atlas/internal/workspace"
)

func runWorkspaceGit(t *testing.T, dir string, args ...string) string {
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

func encodePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 100, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWorkspaceReadDirAndFileCache(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	if _, err := workspace.ReadDir(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("不存在目录 ReadDir 应返回错误")
	}

	dirRes := workspace.ReadFile(t.Context(), dir, 0, workspace.FileStat{})
	if dirRes.Kind != workspace.FileDir || dirRes.Stat.Mtime != 0 || dirRes.Note == "" {
		t.Fatalf("读取目录应返回 FileDir 且不回填 Stat：%+v", dirRes)
	}

	imgPath := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(imgPath, encodePNG(t, 200, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	first := workspace.ReadFile(t.Context(), imgPath, 100, workspace.FileStat{})
	if first.Kind != workspace.FileImage || first.Stat.Edge != 100 {
		t.Fatalf("首次图片读取异常：%+v", first)
	}
	sameEdge := workspace.ReadFile(t.Context(), imgPath, 100, first.Stat)
	if !sameEdge.Unchanged {
		t.Fatalf("同 edge 应命中缓存：%+v", sameEdge)
	}
	diffEdge := workspace.ReadFile(t.Context(), imgPath, 200, first.Stat)
	if diffEdge.Unchanged || diffEdge.Kind != workspace.FileImage {
		t.Fatalf("更换 maxEdge 不应误命中缓存：%+v", diffEdge)
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		secret := filepath.Join(dir, "denied.txt")
		if err := os.WriteFile(secret, []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(secret, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(secret, 0o644) })

		denied := workspace.ReadFile(t.Context(), secret, 0, workspace.FileStat{})
		if denied.Kind != workspace.FileNote || denied.Stat.Mtime != 0 {
			t.Fatalf("权限拒绝不应回填 Stat：%+v", denied)
		}
		if err := os.Chmod(secret, 0o644); err != nil {
			t.Fatal(err)
		}
		recovered := workspace.ReadFile(t.Context(), secret, 0, denied.Stat)
		if recovered.Unchanged || recovered.Kind != workspace.FileText || recovered.Text != "ok\n" {
			t.Fatalf("修复权限后重读不应卡在错误缓存：%+v", recovered)
		}
	}

	// 不可内联预览的普通文件（二进制与损坏图片）应回填 Stat 以展示文件大小与支持远程下载。
	binPath := filepath.Join(dir, "archive.bin")
	binData := []byte{0x00, 0x01, 0x02, 0xff, 0xfe, 'a', 'b'}
	if err := os.WriteFile(binPath, binData, 0o644); err != nil {
		t.Fatal(err)
	}
	binRes := workspace.ReadFile(t.Context(), binPath, 0, workspace.FileStat{})
	if binRes.Kind != workspace.FileNote || binRes.Stat.Mtime == 0 ||
		binRes.Stat.Size != int64(len(binData)) {
		t.Fatalf("二进制普通文件应返回 FileNote 并附带准确 Stat：%+v", binRes)
	}

	badPNGPath := filepath.Join(dir, "broken.png")
	badPNGData := []byte("not-a-valid-png-payload")
	if err := os.WriteFile(badPNGPath, badPNGData, 0o644); err != nil {
		t.Fatal(err)
	}
	badPNGRes := workspace.ReadFile(t.Context(), badPNGPath, 100, workspace.FileStat{})
	if badPNGRes.Kind != workspace.FileNote || badPNGRes.Stat.Mtime == 0 ||
		badPNGRes.Stat.Size != int64(len(badPNGData)) {
		t.Fatalf("解码失败的普通图片文件应返回 FileNote 并附带准确 Stat：%+v", badPNGRes)
	}

	// 命名管道（即便扩展名为 .pdf）也不得被识别为 FilePDF 或回填可导出 Stat。
	fifoPDF := filepath.Join(dir, "pipe.pdf")
	if err := makeTestFIFO(fifoPDF); err == nil {
		fifoRes := workspace.ReadFile(t.Context(), fifoPDF, 0, workspace.FileStat{})
		if fifoRes.Kind != workspace.FileNote || fifoRes.Stat.Mtime != 0 {
			t.Fatalf("FIFO .pdf 不得标记为可导出 FilePDF：%+v", fifoRes)
		}
	}
}

func TestPathCacheCancelDoesNotPoisonWaiters(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for i := range 20 {
		p := filepath.Join(dir, "sub", string(rune('a'+i))+".txt")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	spaceFile := filepath.Join(dir, "foo bar.txt")
	if err := os.WriteFile(spaceFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := workspace.BuildPathEntries(workspace.ListPaths(dir))
	hits := workspace.RankPathEntries(entries, " ", 10, true)
	if !slices.Equal(hits, []string{"foo bar.txt"}) {
		t.Fatalf("RankPathEntries 应保留空格查询语义，实际 %v", hits)
	}

	cache := workspace.NewPathCache()
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()

	var wg sync.WaitGroup
	var healthy []string
	var healthyErr error
	wg.Go(func() {
		_, _ = cache.Search(cancelCtx, dir, "a.txt", 10, true)
	})
	wg.Go(func() {
		dirWithSep := dir + string(filepath.Separator)
		healthy, healthyErr = cache.Search(t.Context(), dirWithSep, "a.txt", 10, true)
	})
	wg.Wait()
	if healthyErr != nil || !slices.Contains(healthy, "sub/a.txt") {
		t.Fatalf("已取消请求不应毒化健康检索：paths=%v err=%v", healthy, healthyErr)
	}
}

func TestReadChangeRejectsGitOptionInjectionAndRevalidatesWorktree(t *testing.T) {
	t.Parallel()
	if repos := workspace.ScanRepos("", true); len(repos) != 0 {
		t.Fatalf("空 cwd 不应扫描进程当前目录：%v", repos)
	}
	if workspace.ChangeKind(99).Letter() != "?" || workspace.ChangeKind(-1).Letter() != "?" {
		t.Fatal("越界 ChangeKind.Letter 应安全回退")
	}

	repo := t.TempDir()
	runWorkspaceGit(t, repo, "init", "-b", "main")
	p := filepath.Join(repo, "app.txt")
	if err := os.WriteFile(p, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runWorkspaceGit(t, repo, "add", ".")
	runWorkspaceGit(t, repo, "commit", "-m", "init")
	if err := os.WriteFile(p, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 构造 --output= 选项注入，确认既被拦截又不写入目标磁盘文件。
	target := filepath.Join(t.TempDir(), "injected.txt")
	injected := workspace.ReadChange(t.Context(), repo, workspace.FileChange{
		Path:   "app.txt",
		Repo:   ".",
		OldRef: "--output=" + target,
		Orig:   "app.txt",
		NewRef: workspace.RefWorktree,
	}, false, 0, "")
	if injected.Kind != workspace.DiffViewNote {
		t.Fatalf("选项注入应返回错误提示，实际 %+v", injected)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("只读 ReadChange 绝不应创建文件 %s", target)
	}

	// 2. 未知 ChangeScopeKind 必须明确报错，不得静默返回空更改列表。
	unknown := workspace.LoadChanges(t.Context(), repo, workspace.ChangeScope{Kind: workspace.ChangeScopeKind(99)})
	if unknown.Err == "" {
		t.Fatalf("未知 ChangeScopeKind 应返回错误，实际 %+v", unknown)
	}

	// 3. 磁盘修改后携带旧 FileChange 与旧指纹重读，服务端应现场复算 Lstat 返回新内容。
	cs := workspace.LoadChanges(t.Context(), repo, workspace.ChangeScope{})
	if len(cs.Files) != 1 {
		t.Fatalf("预期 1 项更改，实际 %+v", cs)
	}
	oldChg := cs.Files[0]
	if err := os.WriteFile(p, []byte("v3-updated-longer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := workspace.ReadChange(t.Context(), repo, oldChg, false, 0, oldChg.Fingerprint)
	if res.Unchanged || !strings.Contains(res.After, "v3-updated-longer") {
		t.Fatalf("磁盘修改后携带旧指纹不应返回 Unchanged：%+v", res)
	}
}
