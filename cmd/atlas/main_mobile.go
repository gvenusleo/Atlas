//go:build ios || android

// Command atlas 启动 Atlas 移动端远程控制应用：经 WebSocket 连接桌面端实例。
package main

import (
	"log"

	"github.com/gvenusleo/atlas/internal/gui/mobile"
)

func main() {
	if err := mobile.Run(); err != nil {
		log.Fatal(err)
	}
}
