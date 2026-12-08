// Package shellenv 向用户的登录 shell 取一份环境，给 shell 工具启动的子进程用。
//
// 从 Dock 或 Finder 启动的应用只有系统给的最小环境，没有 shell 配置文件里设置的 PATH 等变量，
// 找不到 brew、mise、nvm 装的命令；从终端启动的应用则继承了终端的环境。
package shellenv

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// timeout 限制登录 shell 取环境的耗时；配置文件很重的 shell 可能超时，超时就用当前环境。
const timeout = 5 * time.Second

var (
	warmed atomic.Bool
	once   sync.Once
	done   = make(chan struct{}) // 取完环境（成败都算）后关闭
	extra  []string              // 登录 shell 的环境，done 关闭之后只读
)

// Warm 在后台开始向登录 shell 取环境，应用启动时调用一次。没有调用过时（比如测试），
// 不会去问 shell，Environ 就是当前进程的环境。
func Warm() {
	once.Do(func() {
		warmed.Store(true)
		go func() {
			defer close(done)
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			var err error
			if extra, err = load(ctx); err != nil {
				log.Printf("向登录 shell 取环境失败，使用当前环境: %v", err)
			}
		}()
	})
}

// Environ 返回子进程该用的环境：当前进程的，加上登录 shell 的，同名的以后者为准。
// Warm 之后的第一次调用要等取环境结束，最多等 timeout 那么久。
func Environ() []string {
	if !warmed.Load() {
		return os.Environ()
	}
	<-done
	return overlay(os.Environ(), extra)
}

// Merge 在登录 shell 环境基础上追加或覆盖 extra 中的变量。
func Merge(extra map[string]string) []string {
	base := Environ()
	if len(extra) == 0 {
		return base
	}
	pairs := make([]string, 0, len(extra))
	for k, v := range extra {
		pairs = append(pairs, k+"="+v)
	}
	return overlay(base, pairs)
}

// LookPath 在 env 指定的 PATH 中查找可执行文件，避免 GUI 启动时仅搜索进程默认 PATH。
func LookPath(file string, env []string) (string, error) {
	if file == "" {
		return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
	}
	if strings.ContainsAny(file, `/\`) {
		return exec.LookPath(file)
	}
	pathVal := lookupEnv(env, "PATH")
	if pathVal == "" {
		return exec.LookPath(file)
	}
	exts := pathExts(env)
	for _, dir := range filepath.SplitList(pathVal) {
		if dir == "" {
			dir = "."
		}
		if found, ok := findExecutable(dir, file, exts); ok {
			return found, nil
		}
	}
	return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
}

func lookupEnv(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		k, v, ok := strings.Cut(env[i], "=")
		if !ok {
			continue
		}
		if runtime.GOOS == "windows" {
			if strings.EqualFold(k, name) {
				return v
			}
		} else if k == name {
			return v
		}
	}
	return ""
}

func pathExts(env []string) []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	raw := lookupEnv(env, "PATHEXT")
	if raw == "" {
		return []string{".COM", ".EXE", ".BAT", ".CMD"}
	}
	var exts []string
	for ext := range strings.SplitSeq(raw, ";") {
		if ext == "" {
			continue
		}
		if ext[0] != '.' {
			ext = "." + ext
		}
		exts = append(exts, ext)
	}
	return exts
}

func findExecutable(dir, file string, exts []string) (string, bool) {
	if runtime.GOOS != "windows" {
		p := filepath.Join(dir, file)
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return p, true
		}
		return "", false
	}
	candidates := make([]string, 0, len(exts)+1)
	if filepath.Ext(file) != "" {
		candidates = append(candidates, file)
	}
	for _, ext := range exts {
		candidates = append(candidates, file+ext)
	}
	for _, name := range candidates {
		p := filepath.Join(dir, name)
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			return p, true
		}
	}
	return "", false
}

// overlay 把 extra 叠在 base 上：同名的替换，没有的追加。
func overlay(base, extra []string) []string {
	env := slices.Clone(base)
	index := make(map[string]int, len(env))
	norm := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	for i, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		index[norm(key)] = i
	}
	for _, kv := range extra {
		key, _, _ := strings.Cut(kv, "=")
		nk := norm(key)
		if i, ok := index[nk]; ok {
			env[i] = kv
		} else {
			index[nk] = len(env)
			env = append(env, kv)
		}
	}
	return env
}
