package desktop

import (
	"time"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/workspace"
)

const (
	walkLimit   = workspace.WalkLimit
	pathsMaxAge = workspace.PathsMaxAge
)

type pathEntry = workspace.PathEntry

// pathIndex 是会话工作目录下的路径列表，@ 补全与文件面板的筛选共用。
type pathIndex struct {
	cwd     string
	entries []pathEntry
	at      time.Time
	gen     uint64
	version int
	loading bool
}

type rankKey struct {
	query   string
	version int
}

func (ix *pathIndex) stale(cwd string) bool {
	if ix.cwd != cwd {
		return true
	}
	return !ix.loading && time.Since(ix.at) > pathsMaxAge
}

func (a *App) loadPaths(ch *chat) {
	if !a.canPost() {
		return
	}
	ix, cwd := &ch.index, ch.cwd
	if ix.loading && ix.cwd == cwd {
		return
	}
	if ix.cwd != cwd {
		ix.entries = nil
		ix.version++
	}
	ix.gen++
	gen := ix.gen
	ix.cwd, ix.at, ix.loading = cwd, time.Now(), true
	go func() {
		entries := workspace.BuildPathEntries(workspace.ListPaths(cwd))
		a.post(func() {
			if ix.gen != gen {
				return
			}
			if ix.cwd != cwd || ch.cwd != cwd {
				ix.loading = false
				return
			}
			ix.entries = entries
			ix.at = time.Now()
			ix.loading = false
			ix.version++
			ch.bump()
			bump(ch.menu.rev)
			a.launch.bump()
		})
	}()
}

func relOrAbs(cwd, p string) string { return kit.RelOrAbs(cwd, p) }
func skipped(name string) bool      { return workspace.Skipped(name) }
func extOf(p string) string         { return workspace.ExtOf(p) }
func listPaths(cwd string) []string { return workspace.ListPaths(cwd) }
