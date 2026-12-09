package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jinglu99/junction/internal/helper"
)

const helperUsage = `用法：junction helper <run|install|uninstall>（桌面版，以 root 运行）
  run        launchd 启动的守护进程，不要手工运行
  install    --from <含 junction 与 mihomo 的目录> --uid <用户 uid> --user-dir <管理服务的内核目录>
  uninstall  关闭系统代理、停止内核并删除 helper
`

// runHelper 是桌面版 helper 的入口；geteuid 可替换以便测试参数检查。
func runHelper(args []string, geteuid func() int, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, helperUsage)
		return 2
	}
	if geteuid() != 0 {
		fmt.Fprintln(stderr, "junction helper 需要以 root 运行")
		return 1
	}
	l := helper.DefaultLayout()
	switch args[0] {
	case "run":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := helper.Run(ctx, l, version, slog.New(slog.NewTextHandler(stderr, nil))); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	case "install":
		fs := flag.NewFlagSet("install", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var opt helper.InstallOptions
		fs.StringVar(&opt.From, "from", "", "")
		fs.IntVar(&opt.UID, "uid", 0, "")
		fs.StringVar(&opt.UserDir, "user-dir", "", "")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if err := helper.Install(context.Background(), l, opt, helper.RunLaunchctl); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, "helper 已安装并启动")
		return 0
	case "uninstall":
		if err := helper.Uninstall(context.Background(), l, helper.RunLaunchctl); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, "helper 已卸载")
		return 0
	}
	fmt.Fprint(stderr, helperUsage)
	return 2
}
