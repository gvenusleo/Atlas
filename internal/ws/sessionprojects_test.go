package ws_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/ws"
)

func TestListSessionProjects(t *testing.T) {
	_, addr, _, dir := setupStack(t, func(w http.ResponseWriter, _ *http.Request) {
		writeSSEText(w, "已收到")
	}, ws.ServerOptions{})
	main, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(main, "linked")
	plain := filepath.Join(filepath.Dir(main), "other", "project")
	runGitCmd(t, main, "init", "-b", "main")
	writeFile(t, main, "src/file.txt", "内容")
	runGitCmd(t, main, "add", ".")
	runGitCmd(t, main, "commit", "-m", "初始提交")
	runGitCmd(t, main, "worktree", "add", "-b", "feat/topic", linked)
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	sub := newRecorder()
	cli, err := ws.Dial(t.Context(), addr, sub, ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	key := "git:" + filepath.Join(main, ".git")
	name := filepath.Base(filepath.Dir(main)) + "/project"
	type project struct{ key, name, cwd, branch string }
	want := map[string]project{
		main:                         {key, name, main, "main"},
		filepath.Join(linked, "src"): {key, name, main, "feat/topic"},
		plain:                        {plain, "other/project", plain, ""},
	}
	for cwd := range want {
		created, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cli.SendPrompt(t.Context(), protocol.SendPromptRequest{
			SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("你好")},
		}); err != nil {
			t.Fatal(err)
		}
		if end := sub.waitEnd(t); end.Error != "" {
			t.Fatal(end.Error)
		}
	}
	list, err := cli.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range list.Sessions {
		got := project{info.ProjectKey, info.ProjectName, info.ProjectCwd, info.Branch}
		if expected, ok := want[info.Cwd]; !ok || got != expected {
			t.Errorf("工作目录 %q 的项目为 %+v，预期 %+v", info.Cwd, got, expected)
		}
		delete(want, info.Cwd)
	}
	if len(want) != 0 {
		t.Fatalf("缺少项目 %v", want)
	}
}
