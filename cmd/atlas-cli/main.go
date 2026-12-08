// Command atlas-cli 提供独立于桌面界面的 Atlas 命令行工具（编译产物为 atlas）。
package main

import (
	"fmt"
	"io"
	"os"
)

var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, "atlas "+version)
		return 0
	case "history":
		return runHistory(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "未知命令 %q，请运行 atlas --help 查看用法\n", args[0])
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `用法：atlas <命令> [参数]

命令：
  history    只读查询会话历史（list / search / show / tool）
  version    显示版本信息`)
}
