package ws_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/gvenusleo/atlas/internal/ws"
)

func runGitCmd(t *testing.T, dir string, args ...string) string {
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

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func encodeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func setupWorkspaceRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitCmd(t, repo, "init", "-b", "main")
	writeFile(t, repo, "README.md", "# Atlas\nhello\n"+strings.Repeat("payload line\n", 120))
	writeFile(t, repo, "pkg/app.go", "package pkg\n\nfunc Hello() string { return \"old\" }\n")
	if err := os.WriteFile(
		filepath.Join(repo, "logo.png"),
		encodeTestPNG(t, 240, 120, color.RGBA{R: 30, G: 120, B: 220, A: 255}),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "doc.pdf", "%PDF-1.4\nfake\n")
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-m", "初始提交")

	runGitCmd(t, repo, "switch", "-c", "feat/mobile")
	writeFile(t, repo, "pkg/app.go", "package pkg\n\nfunc Hello() string { return \"staged\" }\n")
	runGitCmd(t, repo, "add", "pkg/app.go")
	writeFile(t, repo, "README.md",
		"# Atlas\nhello\nmobile inspector\n"+strings.Repeat("payload line\n", 120))
	writeFile(t, repo, "notes/todo.txt", "first line\nsecond line\n")
	return repo
}

func TestWorkspaceFileAndChangesRPC(t *testing.T) {
	_, wsURL, _, _ := setupStack(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}, ws.ServerOptions{})

	cli, err := ws.Dial(t.Context(), wsURL, newRecorder(), ws.ClientOptions{})
	if err != nil {
		t.Fatalf("Dial 失败：%v", err)
	}
	defer cli.Close()

	// 1. 空 cwd 与非 Git 目录探测。
	if _, err := cli.HasWorkspaceRepos(t.Context(), ws.HasWorkspaceReposRequest{}); err == nil {
		t.Fatal("空 cwd 调用 HasWorkspaceRepos 应返回错误")
	}
	plainDir := t.TempDir()
	hasPlain, err := cli.HasWorkspaceRepos(t.Context(), ws.HasWorkspaceReposRequest{Cwd: plainDir})
	if err != nil || hasPlain.HasRepos {
		t.Fatalf("非 Git 目录探测期望 false，实际 has=%v err=%v", hasPlain.HasRepos, err)
	}

	repo := setupWorkspaceRepo(t)
	hasRepo, err := cli.HasWorkspaceRepos(t.Context(), ws.HasWorkspaceReposRequest{Cwd: repo})
	if err != nil || !hasRepo.HasRepos {
		t.Fatalf("Git 仓库探测期望 true，实际 has=%v err=%v", hasRepo.HasRepos, err)
	}

	// 2. 目录懒加载（含不存在目录报错）与服务端路径模糊搜索。
	if _, err := cli.ReadWorkspaceTree(t.Context(), ws.ReadWorkspaceTreeRequest{
		Cwd: repo, Rel: "does-not-exist",
	}); err == nil {
		t.Fatal("读取不存在目录应返回错误")
	}
	rootTree, err := cli.ReadWorkspaceTree(t.Context(), ws.ReadWorkspaceTreeRequest{Cwd: repo})
	if err != nil {
		t.Fatalf("ReadWorkspaceTree 失败：%v", err)
	}
	var names []string
	for _, e := range rootTree.Entries {
		names = append(names, e.Name)
	}
	if !slices.Contains(names, "pkg") || !slices.Contains(names, "README.md") ||
		slices.Contains(names, ".git") {
		t.Fatalf("根目录条目异常：%v", names)
	}
	searchResp, err := cli.SearchWorkspacePaths(t.Context(), ws.SearchWorkspacePathsRequest{
		Cwd: repo, Query: "app.go", FilesOnly: true,
	})
	if err != nil || len(searchResp.Paths) == 0 || searchResp.Paths[0] != "pkg/app.go" {
		t.Fatalf("SearchWorkspacePaths 结果异常：paths=%v err=%v", searchResp.Paths, err)
	}

	// 3. 只读文件读取（超过压缩阈值 >1 KiB）：文本 + mtime/size 缓存 + 变更失效 + 图片缩放 + PDF。
	fc, err := cli.ReadWorkspaceFile(t.Context(), ws.ReadWorkspaceFileRequest{
		Cwd: repo, Rel: "README.md",
	})
	if err != nil || fc.Kind != ws.FileText || !strings.Contains(fc.Text, "mobile inspector") {
		t.Fatalf("读取文本文件失败：%+v err=%v", fc, err)
	}
	fcHit, err := cli.ReadWorkspaceFile(t.Context(), ws.ReadWorkspaceFileRequest{
		Cwd: repo, Rel: "README.md", Known: fc.Stat,
	})
	if err != nil || !fcHit.Unchanged || fcHit.Text != "" {
		t.Fatalf("未变更文件应命中缓存跳过重传：%+v err=%v", fcHit, err)
	}
	writeFile(t, repo, "README.md", "# Atlas\nmodified-after-cache\n")
	fcMiss, err := cli.ReadWorkspaceFile(t.Context(), ws.ReadWorkspaceFileRequest{
		Cwd: repo, Rel: "README.md", Known: fc.Stat,
	})
	if err != nil || fcMiss.Unchanged || !strings.Contains(fcMiss.Text, "modified-after-cache") {
		t.Fatalf("磁盘修改后应返回最新文本：%+v err=%v", fcMiss, err)
	}

	imgRes, err := cli.ReadWorkspaceFile(t.Context(), ws.ReadWorkspaceFileRequest{
		Cwd: repo, Rel: "logo.png", MaxEdge: 120,
	})
	if err != nil || imgRes.Kind != ws.FileImage || imgRes.Width != 240 || imgRes.Height != 120 {
		t.Fatalf("读取图片元信息异常：%+v err=%v", imgRes, err)
	}
	imgBytes, err := base64.StdEncoding.DecodeString(imgRes.ImageData)
	if err != nil {
		t.Fatalf("解码返回图片 base64 失败：%v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(imgBytes))
	if err != nil || max(cfg.Width, cfg.Height) > 120 {
		t.Fatalf("服务端应将图片缩放到 MaxEdge=120 以内，实际 %dx%d err=%v",
			cfg.Width, cfg.Height, err)
	}
	pdfRes, err := cli.ReadWorkspaceFile(t.Context(), ws.ReadWorkspaceFileRequest{
		Cwd: repo, Rel: "doc.pdf",
	})
	if err != nil || pdfRes.Kind != ws.FilePDF {
		t.Fatalf("PDF 文件应返回 FilePDF 类型：%+v err=%v", pdfRes, err)
	}

	// 4. Git 分支、更改列表、单文件 Diff、指纹命中与参数注入拦截。
	assertWorkspaceChangesAndDiff(t, cli, repo)
}

func assertWorkspaceChangesAndDiff(t *testing.T, cli *ws.Client, repo string) {
	t.Helper()
	branches, err := cli.ListWorkspaceBranches(t.Context(), ws.ListWorkspaceBranchesRequest{
		Cwd: repo,
	})
	if err != nil || len(branches.Options) < 2 {
		t.Fatalf("分支列表异常：%+v err=%v", branches, err)
	}
	uncommitted, err := cli.LoadWorkspaceChanges(t.Context(), ws.LoadWorkspaceChangesRequest{
		Cwd: repo, Scope: ws.ChangeScope{Kind: ws.ScopeUncommitted},
	})
	if err != nil || uncommitted.Err != "" || !uncommitted.HasStaged || !uncommitted.HasUnstaged ||
		len(uncommitted.Files) != 3 {
		t.Fatalf("未提交更改结果异常：%+v err=%v", uncommitted, err)
	}
	staged, err := cli.LoadWorkspaceChanges(t.Context(), ws.LoadWorkspaceChangesRequest{
		Cwd: repo, Scope: ws.ChangeScope{Kind: ws.ScopeStaged},
	})
	if err != nil || len(staged.Files) != 1 || staged.Files[0].Path != "pkg/app.go" {
		t.Fatalf("已暂存范围异常：%+v err=%v", staged, err)
	}
	chg := staged.Files[0]
	diff1, err := cli.ReadWorkspaceDiff(t.Context(), ws.ReadWorkspaceDiffRequest{
		Cwd: repo, Change: chg,
	})
	if err != nil || diff1.Kind != ws.DiffViewText ||
		!strings.Contains(diff1.Before, `"old"`) || !strings.Contains(diff1.After, `"staged"`) {
		t.Fatalf("读取文件 Diff 内容异常：%+v err=%v", diff1, err)
	}
	diffHit, err := cli.ReadWorkspaceDiff(t.Context(), ws.ReadWorkspaceDiffRequest{
		Cwd: repo, Change: chg, KnownFingerprint: diff1.Fingerprint,
	})
	if err != nil || !diffHit.Unchanged || diffHit.Before != "" || diffHit.After != "" {
		t.Fatalf("相同指纹应跳过 Diff 重传：%+v err=%v", diffHit, err)
	}

	// 验证显式禁用压缩的客户端仍可与启用压缩的服务端互通，且单请求取消后连接保持健康。
	injectedTarget := filepath.Join(t.TempDir(), "should-not-exist")
	badDiff, err := cli.ReadWorkspaceDiff(t.Context(), ws.ReadWorkspaceDiffRequest{
		Cwd: repo,
		Change: ws.FileChange{
			Path: "pkg/app.go", Repo: ".", OldRef: "--output=" + injectedTarget,
			Orig: "pkg/app.go", NewRef: ws.RefWorktree,
		},
	})
	if err != nil || badDiff.Kind != ws.DiffViewNote {
		t.Fatalf("选项注入应安全拒绝：%+v err=%v", badDiff, err)
	}
	if _, statErr := os.Stat(injectedTarget); !os.IsNotExist(statErr) {
		t.Fatalf("选项注入不应写盘：%s", injectedTarget)
	}
}

func TestWorkspaceCompressionDisabledClientAndCancel(t *testing.T) {
	_, wsURL, _, _ := setupStack(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}, ws.ServerOptions{})

	cli, err := ws.Dial(t.Context(), wsURL, newRecorder(), ws.ClientOptions{
		DialOptions: &websocket.DialOptions{CompressionMode: websocket.CompressionDisabled},
	})
	if err != nil {
		t.Fatalf("无压缩客户端 Dial 失败：%v", err)
	}
	defer cli.Close()

	dir := t.TempDir()
	writeFile(t, dir, "big.txt", strings.Repeat("hello world\n", 200))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cli.ReadWorkspaceFile(ctx, ws.ReadWorkspaceFileRequest{
		Cwd: dir, Rel: "big.txt",
	}); err == nil {
		t.Fatal("已取消请求应返回错误")
	}
	// 取消单请求后，连接仍应可正常服务后续请求。
	fc, err := cli.ReadWorkspaceFile(t.Context(), ws.ReadWorkspaceFileRequest{
		Cwd: dir, Rel: "big.txt",
	})
	if err != nil || fc.Kind != ws.FileText || !strings.Contains(fc.Text, "hello world") {
		t.Fatalf("单请求取消后后续读取失败：%+v err=%v", fc, err)
	}
}
