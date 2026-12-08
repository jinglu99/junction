package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"
)

// 发版时经 -ldflags "-X main.version=..." 注入。
var version = "dev"

const usage = `用法：junction <命令>

命令：
  init       初始化数据目录（首次生成配置；配置文件丢失时按已应用版本重写）
  password   设置管理密码（终端上输入两次，或从标准输入读一行）
  kernel-update <内核>-<版本>[-direct|proxy]
             更新服务（以 root 运行，由 junction-kernel-update@.service 启动，不要手工运行）
  serve      启动管理服务（配置见环境变量 LISTEN_ADDR、DATA_DIR 等）
  helper     桌面版（macOS）的特权守护进程：run / install / uninstall（以 root 运行）
  version    显示版本
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "junction %s %s/%s %s\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
		return 0
	case "init":
		return runInit(context.Background(), os.Getenv, stdout, stderr)
	case "password":
		return runPassword(context.Background(), os.Getenv, os.Stdin, stdout, stderr)
	case "kernel-update":
		return runKernelUpdate(context.Background(), args[1:], os.Getenv, os.Stdout, os.Stderr)
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return serve(ctx, os.Getenv, stderr)
	case "helper":
		return runHelper(args[1:], os.Geteuid, stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "未知命令：%s\n\n%s", args[0], usage)
		return 2
	}
}
