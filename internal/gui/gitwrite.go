package gui

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (f fileChange) sameTarget(other fileChange) bool {
	return f.repoPath != "" && f.repoPath == other.repoPath && f.orig == other.orig &&
		f.kind == other.kind && f.status == other.status && f.head == other.head
}

func restoreChange(cwd string, file fileChange, trash func(string) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	dir := filepath.Join(cwd, file.repo)
	files, err := readRepoStatus(ctx, dir)
	if err != nil {
		return err
	}
	head, err := readRepoHead(ctx, dir)
	if err != nil {
		return err
	}
	if file.head != head || !slices.ContainsFunc(files, func(f fileChange) bool {
		f.head = head
		return file.sameTarget(f)
	}) {
		return errChanged
	}
	abs := filepath.Join(cwd, file.path)
	info, statErr := os.Lstat(abs)
	if statErr == nil && info.IsDir() {
		return errors.New("无法将目录作为单个文件还原")
	}
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if file.untracked {
		if statErr != nil {
			return errChanged
		}
		return trash(abs)
	}
	repo, err := readRepoRoot(ctx, dir)
	if err != nil {
		return err
	}
	paths := []string{file.repoPath}
	if file.kind == changeRenamed {
		if _, err := os.Lstat(filepath.Join(repo, file.orig)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("重命名前的路径仍存在，请先处理该路径")
		}
		paths = append(paths, file.orig)
	}
	if file.head != "" {
		args := []string{"--literal-pathspecs", "restore", "--source=" + file.head,
			"--staged", "--worktree", "--"}
		_, err = gitOut(ctx, repo, append(args, paths...)...)
	} else {
		_, err = gitOut(ctx, repo, "--literal-pathspecs", "rm", "-f", "--", file.repoPath)
	}
	if err != nil {
		return errors.New(gitError(err))
	}
	return nil
}

func changesByRepository(files []fileChange) map[string][]fileChange {
	byRepo := make(map[string][]fileChange)
	for _, f := range files {
		repo := cmp.Or(f.repo, ".")
		byRepo[repo] = append(byRepo[repo], f)
	}
	return byRepo
}

func commitChanges(cwd, message string, repos map[string][]fileChange) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	var committed, failed []string
	for _, repo := range slices.Sorted(maps.Keys(repos)) {
		dir := filepath.Join(cwd, repo)
		if err := commitRepoChanges(ctx, dir, message, repos[repo]); err != nil {
			failed = append(failed, repo+"："+err.Error())
		} else {
			committed = append(committed, repo)
		}
	}
	if len(failed) == 0 {
		return "已提交所列更改", true
	}
	failure := "提交失败：" + strings.Join(failed, "。")
	if len(committed) > 0 {
		failure = "已提交 " + strings.Join(committed, "、") + "。" + failure
	}
	return failure, false
}

func commitRepoChanges(ctx context.Context, dir, message string, selected []fileChange) error {
	repo, err := readRepoRoot(ctx, dir)
	if err != nil {
		return err
	}
	files, err := readRepoStatus(ctx, dir)
	if err != nil {
		return err
	}
	byPath := make(map[string]fileChange, len(files))
	for _, f := range files {
		byPath[f.repoPath] = f
	}
	head, err := readRepoHead(ctx, dir)
	if err != nil {
		return err
	}
	var paths, untracked []string
	for _, f := range selected {
		current := byPath[f.repoPath]
		current.head = head
		if !f.sameTarget(current) || strings.HasSuffix(f.repoPath, "/") {
			return errors.New("更改列表已变化，请刷新后再试")
		}
		if _, reappeared := byPath[f.orig]; f.kind == changeRenamed && reappeared {
			return errors.New("重命名前的路径有新的改动，请先处理该路径")
		}
		paths = append(paths, f.repoPath)
		if f.kind == changeRenamed {
			paths = append(paths, f.orig)
		}
		if current.untracked {
			untracked = append(untracked, f.repoPath)
		}
	}
	// 仅登记新文件，随后由 commit --only 提交所列路径，保留其他已暂存更改。
	if len(untracked) > 0 {
		args := []string{"--literal-pathspecs", "add", "-N",
			"--pathspec-from-file=-", "--pathspec-file-nul"}
		if _, err := gitOutWithInput(ctx, repo, strings.Join(untracked, "\x00")+"\x00",
			args...); err != nil {
			return errors.New(gitError(err))
		}
	}
	_, err = gitOutWithInput(ctx, repo, strings.Join(paths, "\x00")+"\x00",
		"--literal-pathspecs", "commit", "--only", "-m", message,
		"--pathspec-from-file=-", "--pathspec-file-nul")
	if err != nil {
		return errors.New(gitError(err))
	}
	return nil
}

func readRepoRoot(ctx context.Context, dir string) (string, error) {
	out, err := gitOut(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New(gitError(err))
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}
