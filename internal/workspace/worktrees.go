package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// Worktree 表示 Git 登记的工作树。分离 HEAD 时 Branch 为空。
type Worktree struct {
	Cwd, Branch, Head           string
	Main, Bare, Locked, Missing bool
}

// ParseWorktrees 解析 git worktree list --porcelain -z，并校验磁盘上的目录。
func ParseWorktrees(ctx context.Context, out []byte) ([]Worktree, error) {
	var entries []Worktree
	var entry Worktree
	for line := range strings.SplitSeq(string(out), "\x00") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			entry.Cwd = filepath.Clean(value)
		case "HEAD":
			entry.Head = value
		case "branch":
			entry.Branch = strings.TrimPrefix(value, "refs/heads/")
		case "locked":
			entry.Locked = true
		case "bare":
			entry.Bare = true
		case "prunable":
			entry.Missing = true
		case "":
			if entry.Cwd == "" {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if resolved, err := filepath.EvalSymlinks(entry.Cwd); err == nil {
				entry.Cwd = resolved
			}
			entry.Missing = entry.Missing || !isProjectDir(entry.Cwd)
			entry.Main = len(entries) == 0
			entries = append(entries, entry)
			entry = Worktree{}
		}
	}
	return entries, nil
}

func isProjectDir(cwd string) bool {
	info, err := os.Stat(cwd)
	return err == nil && info.IsDir()
}
