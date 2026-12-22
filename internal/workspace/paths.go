package workspace

import (
	"cmp"
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// WalkLimit 限制单次遍历工作区最多收集的文件数，防止大目录耗时与占内存过高。
	WalkLimit = 20000
	// PathsMaxAge 是工作区路径索引缓存的有效期。
	PathsMaxAge = 3 * time.Second
	// DefaultSearchLimit 是远程路径检索的默认返回上限。
	DefaultSearchLimit = 50
)

// PathEntry 预计算路径的小写形式、文件名边界与深度，避免每次筛选重复做字符串处理。
type PathEntry struct {
	Orig      string
	Lower     string
	BaseStart int
	BaseEnd   int
	Depth     int
	IsDir     bool
}

// BuildPathEntries 为路径列表预计算检索元数据。
func BuildPathEntries(paths []string) []PathEntry {
	out := make([]PathEntry, len(paths))
	for i, p := range paths {
		lower := strings.ToLower(p)
		lowerTrimmed, isDir := strings.CutSuffix(lower, "/")
		out[i] = PathEntry{
			Orig:      p,
			Lower:     lower,
			BaseStart: strings.LastIndexByte(lowerTrimmed, '/') + 1,
			BaseEnd:   len(lowerTrimmed),
			Depth:     strings.Count(lowerTrimmed, "/"),
			IsDir:     isDir,
		}
	}
	return out
}

// ListPaths 自浅入深列出工作目录下的文件与各级目录（相对 cwd、/ 分隔、目录以 / 结尾）。
func ListPaths(cwd string) []string {
	return ListPathsContext(context.Background(), cwd)
}

// ListPathsContext 在可取消上下文中列出工作目录路径；ctx 取消时提前停止遍历。
func ListPathsContext(ctx context.Context, cwd string) []string {
	return withDirs(walkPaths(ctx, cwd))
}

func walkPaths(ctx context.Context, cwd string) []string {
	var paths []string
	for dirs := []string{""}; len(dirs) > 0 && len(paths) < WalkLimit; dirs = dirs[1:] {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		entries, _ := os.ReadDir(filepath.Join(cwd, dirs[0]))
		for _, e := range entries {
			rel := path.Join(dirs[0], e.Name())
			switch {
			case Skipped(e.Name()):
			case !e.IsDir():
				paths = append(paths, rel)
			default:
				dirs = append(dirs, rel)
			}
		}
	}
	return paths
}

func withDirs(files []string) []string {
	if len(files) == 0 {
		return nil
	}
	dirs := make(map[string]bool)
	for _, f := range files {
		for dir := path.Dir(f); dir != "." && !dirs[dir+"/"]; dir = path.Dir(dir) {
			dirs[dir+"/"] = true
		}
	}
	return slices.AppendSeq(files, maps.Keys(dirs))
}

// RankPathEntries 按文件名完全匹配 > 前缀匹配 > 文件名包含 > 全路径包含打分并排序。
func RankPathEntries(entries []PathEntry, query string, limit int, filesOnly bool) []string {
	if limit <= 0 || len(entries) == 0 {
		return nil
	}
	type hit struct {
		path         string
		score, depth int
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var hits []hit
	for _, e := range entries {
		if filesOnly && e.IsDir {
			continue
		}
		name := e.Lower[e.BaseStart:e.BaseEnd]
		var score int
		switch {
		case query == "":
			score = 1
		case name == query:
			score = 4
		case strings.HasPrefix(name, query):
			score = 3
		case strings.Contains(name, query):
			score = 2
		case strings.Contains(e.Lower, query):
			score = 1
		default:
			continue
		}
		hits = append(hits, hit{path: e.Orig, score: score, depth: e.Depth})
	}
	slices.SortFunc(hits, func(x, y hit) int {
		return cmp.Or(
			cmp.Compare(y.score, x.score),
			cmp.Compare(x.depth, y.depth),
			cmp.Compare(len(x.path), len(y.path)),
			cmp.Compare(x.path, y.path),
		)
	})
	n := min(len(hits), limit)
	ranked := make([]string, n)
	for i := range n {
		ranked[i] = hits[i].path
	}
	return ranked
}

type cachedPaths struct {
	entries []PathEntry
	at      time.Time
}

type pathBuildJob struct {
	done    chan struct{}
	entries []PathEntry
}

// PathCache 为多个工作目录缓存路径检索索引，避免移动端频繁筛选按键反复遍历磁盘。
type PathCache struct {
	mu      sync.Mutex
	byCwd   map[string]cachedPaths
	loading map[string]*pathBuildJob
}

// NewPathCache 创建空的路径索引缓存。
func NewPathCache() *PathCache {
	return &PathCache{
		byCwd:   make(map[string]cachedPaths),
		loading: make(map[string]*pathBuildJob),
	}
}

// Search 在 cwd 中检索匹配 query 的路径，复用 TTL 内的索引、合并并发重建并响应 ctx 取消。
func (c *PathCache) Search(
	ctx context.Context, cwd, query string, limit int, filesOnly bool,
) ([]string, error) {
	limit = cmp.Or(limit, DefaultSearchLimit)
	entries, err := c.entries(ctx, cwd)
	if err != nil {
		return nil, err
	}
	return RankPathEntries(entries, query, limit, filesOnly), nil
}

func (c *PathCache) entries(ctx context.Context, cwd string) ([]PathEntry, error) {
	c.mu.Lock()
	if hit, ok := c.byCwd[cwd]; ok && time.Since(hit.at) <= PathsMaxAge {
		c.mu.Unlock()
		return hit.entries, nil
	}
	if job, busy := c.loading[cwd]; busy {
		c.mu.Unlock()
		select {
		case <-job.done:
			return job.entries, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	job := &pathBuildJob{done: make(chan struct{})}
	c.loading[cwd] = job
	c.mu.Unlock()

	built := BuildPathEntries(ListPathsContext(ctx, cwd))
	job.entries = built

	c.mu.Lock()
	if ctx.Err() == nil {
		if len(c.byCwd) > 16 {
			clear(c.byCwd)
		}
		c.byCwd[cwd] = cachedPaths{entries: built, at: time.Now()}
	}
	delete(c.loading, cwd)
	c.mu.Unlock()
	close(job.done)

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return built, nil
}
