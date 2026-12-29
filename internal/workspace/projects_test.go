package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gvenusleo/atlas/internal/workspace"
)

func TestSessionProjectRecovery(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, "repo")
	common := filepath.Join(main, ".git")
	reused := filepath.Join(root, "reused")
	runWorkspaceGit(t, root, "init", "-b", "main", main)
	runWorkspaceGit(t, root, "init", "-b", "new", reused)
	sources := []workspace.ProjectSource{
		{Cwd: reused, Common: common, Main: main, Branch: "original"},
		{Cwd: reused},
	}
	projects, uncertain := workspace.ResolveSessionProjects(t.Context(), sources)
	if uncertain || projects[0].Key != "git:"+common || projects[0].Cwd != main ||
		projects[0].Branch != "original" || projects[1].Branch != "new" ||
		projects[1].Key != "git:"+filepath.Join(reused, ".git") {
		t.Fatalf("恢复记录与复用路径的仓库归属不符：%+v", projects)
	}
	if err := os.Rename(main, main+"-moved"); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"缺失", "被其他目录替代"} {
		projects, uncertain = workspace.ResolveSessionProjects(t.Context(), sources)
		if uncertain || projects[0].Cwd != "" || projects[0].Name != "repo" ||
			projects[0].Key != "git:"+common {
			t.Fatalf("原仓库%s时应保留已知归属并禁用新建：%+v", state, projects[0])
		}
		if state == "缺失" {
			if err := os.Symlink(reused, main); err != nil {
				t.Skipf("无法创建符号链接：%v", err)
			}
		}
	}
}

func TestSessionProjectDetachedAndPrunableWorktrees(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "repo.git")
	stale := filepath.Join(root, "first")
	live := filepath.Join(root, "second")
	runWorkspaceGit(t, root, "init", "-b", "main", "source")
	runWorkspaceGit(t, filepath.Join(root, "source"), "commit", "--allow-empty", "-m", "初始提交")
	runWorkspaceGit(t, root, "clone", "--bare", "source", repo)
	runWorkspaceGit(t, repo, "worktree", "add", "--detach", stale)
	runWorkspaceGit(t, repo, "worktree", "add", "--detach", live)
	if err := os.Rename(stale, stale+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	head := runWorkspaceGit(t, live, "rev-parse", "HEAD")
	sources := []workspace.ProjectSource{{Cwd: live}, {Cwd: live}}
	projects, uncertain := workspace.ResolveSessionProjects(t.Context(), sources)
	if uncertain || projects[0] != projects[1] || projects[0].Cwd != live ||
		projects[0].Name != "repo.git" || projects[0].Branch != head[:8] {
		t.Fatalf("裸仓库应跳过失效登记并显示分离 HEAD：%+v", projects)
	}
}

func TestSessionProjectSymlinkAndMissingCwd(t *testing.T) {
	t.Parallel()
	main, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runWorkspaceGit(t, main, "init", "-b", "main")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(main, alias); err != nil {
		t.Skipf("无法创建符号链接：%v", err)
	}
	missing := filepath.Join(main, "missing")
	sources := []workspace.ProjectSource{{Cwd: alias}, {Cwd: main}, {Cwd: missing}}
	projects, uncertain := workspace.ResolveSessionProjects(t.Context(), sources)
	if !uncertain || projects[0] != projects[1] || projects[0].RealCwd != main ||
		projects[0].Main != main || projects[0].Name != filepath.Base(main) ||
		projects[2].Key != missing || projects[2].Cwd != "" || projects[2].Name != "missing" {
		t.Fatalf("符号链接或缺失目录识别错误：%+v", projects)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	projects, uncertain = workspace.ResolveSessionProjects(ctx, sources[:1])
	if !uncertain || projects[0].Branch != "" || projects[0].Key != alias {
		t.Fatalf("已取消的查询不应继续探测仓库：%+v", projects)
	}
}
