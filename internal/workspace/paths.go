package workspace

import (
	"cmp"
	"context"
	"io/fs"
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
	// MaxSearchLimit 限制单次远程路径检索最多返回条目数，避免构造超大响应。
	MaxSearchLimit = 200
	pathBuildLimit = 10 * time.Second
	pathCacheMax   = 16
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
		dir := dirs[0]
		entries, _ := os.ReadDir(filepath.Join(cwd, dir))
		for _, e := range entries {
			if len(paths) >= WalkLimit {
				break
			}
			if Skipped(e.Name()) {
				continue
			}
			rel := path.Join(dir, e.Name())
			isDir := e.IsDir()
			if e.Type()&fs.ModeSymlink != 0 {
				if info, err := os.Stat(filepath.Join(cwd, rel)); err == nil && info.IsDir() {
					// 跳过指向目录的符号链接，避免循环软链导致无限遍历，同时不误归为文件。
					continue
				}
			}
			if isDir {
				dirs = append(dirs, rel)
			} else {
				paths = append(paths, rel)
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
// 不隐式裁剪 query 首尾空格，保留匹配含空格文件名的能力；需要去空白的调用方自行处理。
func RankPathEntries(entries []PathEntry, query string, limit int, filesOnly bool) []string {
	if limit <= 0 || len(entries) == 0 {
		return nil
	}
	type hit struct {
		path         string
		score, depth int
	}
	query = strings.ToLower(query)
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
	err     error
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
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	limit = min(limit, MaxSearchLimit)
	entries, err := c.entries(ctx, cwd)
	if err != nil {
		return nil, err
	}
	return RankPathEntries(entries, strings.TrimSpace(query), limit, filesOnly), nil
}

func (c *PathCache) entries(ctx context.Context, cwd string) ([]PathEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := filepath.Clean(cwd)
	c.mu.Lock()
	if hit, ok := c.byCwd[key]; ok && time.Since(hit.at) <= PathsMaxAge {
		c.mu.Unlock()
		return hit.entries, nil
	}
	job, busy := c.loading[key]
	if !busy {
		job = &pathBuildJob{done: make(chan struct{})}
		c.loading[key] = job
		go c.buildJob(key, job)
	}
	c.mu.Unlock()

	select {
	case <-job.done:
		return job.entries, job.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// buildJob 使用独立带超时的上下文构建索引，避免单个调用方取消或断连毒化其余健康等待者。
func (c *PathCache) buildJob(key string, job *pathBuildJob) {
	buildCtx, cancel := context.WithTimeout(context.Background(), pathBuildLimit)
	defer cancel()
	built := BuildPathEntries(ListPathsContext(buildCtx, key))
	err := buildCtx.Err()
	job.entries, job.err = built, err

	c.mu.Lock()
	if err == nil {
		now := time.Now()
		if len(c.byCwd) >= pathCacheMax {
			maps.DeleteFunc(c.byCwd, func(_ string, v cachedPaths) bool {
				return now.Sub(v.at) > PathsMaxAge
			})
		}
		if len(c.byCwd) >= pathCacheMax {
			clear(c.byCwd)
		}
		c.byCwd[key] = cachedPaths{entries: built, at: now}
	}
	delete(c.loading, key)
	c.mu.Unlock()
	close(job.done)
}
