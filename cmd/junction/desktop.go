package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jinglu99/junction/internal/config"
	"github.com/jinglu99/junction/internal/controller"
	"github.com/jinglu99/junction/internal/dialer"
	"github.com/jinglu99/junction/internal/httpapi"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
)

// helperKernel 是桌面版的内核：内核（root）只能读它自己运行目录里的配置，
// 应用时先请 helper 把管理服务写好的配置和缓存复制过去，再让内核热加载那份副本。
type helperKernel struct {
	*mihomo.Adapter
	sync func(context.Context) (string, error)
}

func (k helperKernel) Apply(ctx context.Context, _ string) error {
	conf, err := k.sync(ctx)
	if err != nil {
		return fmt.Errorf("把配置交给内核失败：%w", err)
	}
	return k.Adapter.Apply(ctx, conf)
}

func kernelAdapter(a *mihomo.Adapter, ctl controller.KernelController) kernel.Adapter {
	if h, ok := ctl.(*controller.Helper); ok {
		return helperKernel{Adapter: a, sync: h.Sync}
	}
	return a
}

// directDialer：helper 托管内核时内核就在本机开 TUN，macOS 没有 exclude-uid，管理服务的直连改为绑定物理网卡。
func directDialer(cfg config.Config) dialer.DirectDialer {
	if cfg.Controller == config.ControllerHelper {
		return dialer.Physical()
	}
	return dialer.Direct()
}

// startHelperKernel 在管理服务启动时把内核拉起来（已在运行则只同步配置），再按上次的选择恢复系统代理：
// 桌面版退出 App 会停掉内核、关闭系统代理。
func startHelperKernel(ctx context.Context, api *httpapi.Server, log *slog.Logger) {
	h, ok := api.Controller.(*controller.Helper)
	if !ok {
		return
	}
	if _, err := h.Start(ctx); err != nil {
		log.Error("启动内核失败", "err", err)
		return
	}
	go func() {
		if err := api.RestoreSystemProxy(ctx, 30*time.Second); err != nil {
			log.Error("恢复系统代理失败", "err", err)
		}
	}()
}
