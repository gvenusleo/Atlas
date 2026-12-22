package ws_test

import (
	"bytes"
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

func TestWorkspaceFileAndChangesRPC(t *testing.T) {
	_, wsURL, _, _ := setupStack(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}, ws.ServerOptions{})

	cli, err := ws.Dial(t.Context(), wsURL, newRecorder(), ws.ClientOptions{})
	if err != nil {
		t.Fatalf("Dial 失败：%v", err)
	}
	defer cli.Close()

	// 1. 非 Git 目录探测。
	plainDir := t.TempDir()
	hasPlain, err := cli.HasWorkspaceRepos(t.Context(), ws.WorkspaceHasReposRequest{Cwd: plainDir})
	if err != nil || hasPlain.HasRepos {
		t.Fatalf("非 Git 目录探测期望 false，实际 has=%v err=%v", hasPlain.HasRepos, err)
	}

	// 2. 构建真实 Git 工作区（含子目录、图片、PDF、已暂存/未暂存/未跟踪改动、分支）。
	repo := t.TempDir()
	runGitCmd(t, repo, "init", "-b", "main")
	writeFile(t, repo, "README.md", "# Atlas\nhello\n")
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
	writeFile(t, repo, "README.md", "# Atlas\nhello\nmobile inspector\n")
	writeFile(t, repo, "notes/todo.txt", "first line\nsecond line\n")

	hasRepo, err := cli.HasWorkspaceRepos(t.Context(), ws.WorkspaceHasReposRequest{Cwd: repo})
	if err != nil || !hasRepo.HasRepos {
		t.Fatalf("Git 仓库探测期望 true，实际 has=%v err=%v", hasRepo.HasRepos, err)
	}

	// 3. 目录懒加载与服务端路径模糊搜索。
	rootTree, err := cli.ReadWorkspaceTree(t.Context(), ws.WorkspaceTreeRequest{Cwd: repo})
	if err != nil {
		t.Fatalf("ReadWorkspaceTree 失败：%v", err)
	}
	var names []string
	for _, e := range rootTree.Entries {
		names = append(names, e.Name)
	}
	if !slices.Contains(names, "pkg") || !slices.Contains(names, "README.md") {
		t.Fatalf("根目录条目异常：%v", names)
	}
	if slices.Contains(names, ".git") {
		t.Fatalf("根目录不应包含 .git：%v", names)
	}

	searchResp, err := cli.SearchWorkspacePaths(t.Context(), ws.WorkspaceSearchRequest{
		Cwd:       repo,
		Query:     "app.go",
		FilesOnly: true,
	})
	if err != nil || len(searchResp.Paths) == 0 || searchResp.Paths[0] != "pkg/app.go" {
		t.Fatalf("SearchWorkspacePaths 结果异常：paths=%v err=%v", searchResp.Paths, err)
	}

	// 4. 只读文件读取：文本 + mtime/size 跳过重传 + 图片缩放 + PDF 提示。
	fc, err := cli.ReadWorkspaceFile(t.Context(), ws.WorkspaceReadRequest{
		Cwd: repo,
		Rel: "README.md",
	})
	if err != nil || fc.Kind != ws.FileText || !strings.Contains(fc.Text, "mobile inspector") {
		t.Fatalf("读取文本文件失败：%+v err=%v", fc, err)
	}
	fcHit, err := cli.ReadWorkspaceFile(t.Context(), ws.WorkspaceReadRequest{
		Cwd:   repo,
		Rel:   "README.md",
		Known: fc.Stat,
	})
	if err != nil || !fcHit.Unchanged || fcHit.Text != "" {
		t.Fatalf("未变更文件应命中缓存跳过重传：%+v err=%v", fcHit, err)
	}

	imgRes, err := cli.ReadWorkspaceFile(t.Context(), ws.WorkspaceReadRequest{
		Cwd:     repo,
		Rel:     "logo.png",
		MaxEdge: 120,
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

	pdfRes, err := cli.ReadWorkspaceFile(t.Context(), ws.WorkspaceReadRequest{
		Cwd: repo,
		Rel: "doc.pdf",
	})
	if err != nil || pdfRes.Kind != ws.FilePDF || pdfRes.Note == "" {
		t.Fatalf("PDF 文件应返回移动端只读提示：%+v err=%v", pdfRes, err)
	}

	// 5. Git 分支、更改列表与单文件 Diff + 指纹跳过重传。
	branches, err := cli.ListWorkspaceBranches(t.Context(), ws.WorkspaceBranchesRequest{Cwd: repo})
	if err != nil || len(branches.Options) < 2 {
		t.Fatalf("分支列表异常：%+v err=%v", branches, err)
	}

	uncommitted, err := cli.LoadWorkspaceChanges(t.Context(), ws.WorkspaceChangesRequest{
		Cwd:   repo,
		Scope: ws.ChangeScope{Kind: ws.ScopeUncommitted},
	})
	if err != nil || uncommitted.Err != "" || !uncommitted.HasStaged || !uncommitted.HasUnstaged {
		t.Fatalf("未提交更改元信息异常：%+v err=%v", uncommitted, err)
	}
	if len(uncommitted.Files) != 3 {
		t.Fatalf("未提交更改文件数 = %d，期望 3：%v", len(uncommitted.Files), uncommitted.Files)
	}

	staged, err := cli.LoadWorkspaceChanges(t.Context(), ws.WorkspaceChangesRequest{
		Cwd:   repo,
		Scope: ws.ChangeScope{Kind: ws.ScopeStaged},
	})
	if err != nil || len(staged.Files) != 1 || staged.Files[0].Path != "pkg/app.go" {
		t.Fatalf("已暂存范围异常：%+v err=%v", staged, err)
	}

	chg := staged.Files[0]
	diff1, err := cli.ReadWorkspaceDiff(t.Context(), ws.WorkspaceDiffRequest{
		Cwd:    repo,
		Change: chg,
	})
	if err != nil || diff1.Kind != ws.DiffViewText ||
		!strings.Contains(diff1.Before, `"old"`) || !strings.Contains(diff1.After, `"staged"`) {
		t.Fatalf("读取文件 Diff 内容异常：%+v err=%v", diff1, err)
	}
	diffHit, err := cli.ReadWorkspaceDiff(t.Context(), ws.WorkspaceDiffRequest{
		Cwd:              repo,
		Change:           chg,
		KnownFingerprint: chg.Fingerprint,
	})
	if err != nil || !diffHit.Unchanged || diffHit.Before != "" || diffHit.After != "" {
		t.Fatalf("相同指纹应跳过 Diff 重传：%+v err=%v", diffHit, err)
	}
}
