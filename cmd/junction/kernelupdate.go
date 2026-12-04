package main

import (
	"context"
	"fmt"
	"io"

	"github.com/jinglu99/junction/internal/config"
	"github.com/jinglu99/junction/internal/kernelupdate"
)

// runKernelUpdate 是更新服务的入口，以 root 运行，由 junction-kernel-update@<实例>.service 启动：
// junction kernel-update <内核>-<版本>[-direct|proxy]。配置来自管理服务用的同一份环境变量；
// 结果写进报告文件给管理服务读。退出码：0 成功，1 失败，2 参数不对。
func runKernelUpdate(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, kernelupdate.ErrInstance)
		return 2
	}
	req, err := kernelupdate.Parse(args[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	cfg := config.Overlay(getenv)
	res := kernelupdate.Run(ctx, req, kernelupdate.Env{
		DataDir: cfg.DataDir, KernelsDir: cfg.KernelsDir,
		APIBase: cfg.ReleaseAPIBase, DownloadBase: cfg.ReleaseBase, Token: cfg.GitHubToken, Proxy: cfg.UpdateProxy,
	})
	// 报告写不下来时管理服务会以为更新服务没有跑：单元按失败退出，日志里能看出来
	if err := kernelupdate.WriteReport(cfg.UpdateReportDir, args[0], res); err != nil {
		fmt.Fprintln(stderr, "写更新报告失败：", err)
		return 1
	}
	if !res.OK {
		fmt.Fprintf(stderr, "内核更新失败（%s）：%s\n", res.Step, res.Message)
		return 1
	}
	fmt.Fprintf(stdout, "%s %s 已安装并切换为当前版本\n", req.Kernel, res.Version)
	if res.Message != "" {
		fmt.Fprintln(stdout, res.Message)
	}
	return 0
}
