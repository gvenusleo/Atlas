package gui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/schedule"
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

// 同一工作树的子目录、符号链接共享运行保护，独立 worktree 不受影响。
func TestBranchBusyAcrossDirectories(t *testing.T) {
	cwd := testRepo(t)
	sub := filepath.Join(cwd, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(cwd, alias); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "worktree")
	testGit(t, cwd, "worktree", "add", "-b", "independent", linked)
	for _, target := range []struct {
		cwd  string
		busy bool
	}{{cwd, true}, {sub, true}, {alias, true}, {linked, false}} {
		running := &chat{cwd: sub, run: protocol.RunStateUpdate{Running: true},
			branch: testBranch(t, sub)}
		idle := &chat{cwd: target.cwd, branch: testBranch(t, target.cwd)}
		a := &App{chats: map[string]*chat{"running": running}}
		if _, got := a.branchBusySession(idle); got != target.busy {
			t.Errorf("工作目录 %s：禁止切换=%v，期望 %v", target.cwd, got, target.busy)
		}
	}
}

func TestBranchBusyWhileStartingTurn(t *testing.T) {
	cwd := testRepo(t)
	ch := &chat{cwd: cwd, branch: testBranch(t, cwd)}
	other := &chat{cwd: cwd}
	a := &App{chats: map[string]*chat{"other": other}}
	for _, start := range []func(){
		func() { other.submissions = []promptSubmission{{}} },
		func() { other.resuming = true },
		func() { a.tasks.launched = map[string]*chat{"task": {cwd: cwd, job: &taskRun{}}} },
	} {
		start()
		if _, busy := a.branchBusySession(ch); !busy {
			t.Error("同一工作树开始处理用户消息时仍可切换分支")
		}
		other.submissions, other.resuming, a.tasks.launched = nil, false, nil
	}
	if _, busy := a.branchBusySession(ch); busy {
		t.Fatal("工作树空闲后仍无法切换分支")
	}
}

func TestBranchSwitchBlocksNewTurns(t *testing.T) {
	cwd := testRepo(t)
	sub := filepath.Join(cwd, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(sub, alias); err != nil {
		t.Fatal(err)
	}
	ch := &chat{cwd: alias, cwdGone: true}
	a := &App{
		current: ch,
		wt:      worktreeState{switching: map[string]string{testBranch(t, cwd).dir: cwd}},
	}
	const waiting = "分支正在切换，请稍后再试"
	if a.send(ch, "继续", false) || a.toast != waiting {
		t.Error("切换期间发送入口未提示等待")
	}
	// 旧代码会在目录不可用时提前返回，避免向核心发起请求。
	ch.cwd = filepath.Join(alias, "missing")
	ch.cwdGone = true
	a.toast = ""
	a.resumePromptQueue(ch)
	if a.toast != waiting || ch.resuming {
		t.Error("切换期间恢复队列未提示等待")
	}

	a.tasks.errs, a.tasks.launched = make(map[string]string), make(map[string]*chat)
	a.toast = ""
	a.runTask(schedule.Task{ID: "task", Cwd: alias}, time.Now())
	if a.toast != waiting || a.tasks.launched["task"] != nil {
		t.Error("切换期间仍能手动运行定时任务")
	}
}

func testBranch(t *testing.T, cwd string) branchState {
	t.Helper()
	dir, err := gitDir(cwd)
	if err != nil {
		t.Fatal(err)
	}
	return branchState{dir: dir}
}

// 同一工作树中的刷新请求必须合并到每个正在读取的会话与面板。
func TestBranchChangedCoalescesWorktreeRefresh(t *testing.T) {
	cwd := testRepo(t)
	sub := filepath.Join(cwd, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ch := &chat{cwd: cwd, branch: testBranch(t, cwd)}
	other := &chat{cwd: sub, branch: testBranch(t, sub), changes: &changePanel{loading: true}}
	other.branch.loading = true
	other.inspectorOpen, other.inspectorTab = true, changesPanel
	a := &App{chats: map[string]*chat{"other": other}}
	a.branchChanged(ch)
	if !other.branch.again || !other.changes.again {
		t.Fatal("同一工作树的分支或面板刷新请求丢失")
	}
}

func TestLeavingStartingTaskKeepsSessionOpenRequest(t *testing.T) {
	task := schedule.Task{ID: "task", Cwd: t.TempDir()}
	ch := &chat{starts: 1, cwd: task.Cwd, job: &taskRun{task: task}}
	a := &App{current: ch}
	a.tasks.launched = map[string]*chat{task.ID: ch}
	if !a.leave() {
		t.Fatal("无法离开正在启动的任务会话")
	}
	if ch.starts != 1 || a.tasks.launched[task.ID] != ch {
		t.Fatal("离开任务会话使在途的打开请求失效")
	}
}

type closeService struct{ protocol.Service }

func (closeService) CloseSession(context.Context, protocol.CloseSessionRequest) error { return nil }

// 任务失败与会话丢弃必须同时取消监视、使异步分支结果失效。
func TestFailedTaskDiscardsBranch(t *testing.T) {
	for _, created := range []bool{false, true} {
		ch := &chat{starts: 3, job: &taskRun{}}
		if created {
			ch.id = "task-session"
		}
		stopped := false
		ch.unwatchHead = func() { stopped = true }
		a := &App{chats: map[string]*chat{ch.id: ch}, service: closeService{}}
		a.tasks.errs = map[string]string{}
		a.failTask(ch, errors.New("任务失败"))
		if !stopped || ch.unwatchHead != nil || ch.starts <= 3 {
			t.Fatalf("已建立会话=%v：监视未停止或在途结果未失效", created)
		}
		if created && a.chats[ch.id] != nil {
			t.Fatal("失败的任务会话仍在已打开列表中")
		}
	}
}
