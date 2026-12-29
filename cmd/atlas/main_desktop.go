//go:build !ios && !android

// Command atlas 启动 Atlas 桌面应用：打开数据库，建核心，桌面界面作为它的客户端。
package main

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/gui/desktop"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/store"
	"github.com/gvenusleo/atlas/internal/tools"
	"github.com/gvenusleo/atlas/internal/ws"
)

func main() {
	if runtime.GOOS == "windows" && len(os.Args) == 2 && os.Args[1] == "--uninstall-cli" {
		if err := desktop.UninstallCLI(); err != nil {
			log.Fatal(err)
		}
		return
	}
	// 在打开数据库、执行迁移与读取配置之前先判定更新启动状态，确保启动早期失败退出时
	// 下次启动也能自动回滚到上一版本，不必等到进入 mygo.App.Run()。
	mygo.Updater.JudgeStart()
	dir, err := config.Dir()
	if err != nil {
		log.Fatal(err)
	}
	db, err := store.Open(context.Background(), filepath.Join(dir, "atlas.db"))
	if err != nil {
		log.Fatal(err)
	}
	version := cmp.Or(mygo.App.Version(), "dev")
	// 默认的传输层只认 HTTP(S)_PROXY 环境变量，而从 Dock 启动的应用拿不到 shell 里设的；
	// netproxy 在没有环境变量时按系统设置里的代理走，与浏览器一致。不设整体超时，流可以很长。
	c := core.New(db, core.Options{
		HTTPClient: &http.Client{Transport: netproxy.Transport()},
		UserAgent:  "Atlas/" + version,
	})
	h := hub.New(c.Connect, hub.Options{
		ConfigDir:     dir,
		ClientName:    "atlas",
		ClientVersion: version,
	})
	go func() {
		if err := tools.PruneShellLogs(time.Now()); err != nil {
			log.Printf("清理命令日志失败: %v", err)
		}
	}()
	remoteAuth, err := ws.OpenAuthStore(dir)
	if err != nil {
		log.Fatal(err)
	}
	remote := ws.NewServer(h.Connect, ws.ServerOptions{
		CertDir: dir,
		Auth:    remoteAuth,
		DefaultCwd: func() string {
			home, _ := os.UserHomeDir()
			return home
		},
	})
	shutdown := func(ctx context.Context) error {
		return errors.Join(remote.Close(ctx), h.Close(ctx), c.Close(ctx))
	}
	if err := desktop.Run(h.Connect, remote, shutdown); err != nil {
		log.Fatal(err)
	}
}
