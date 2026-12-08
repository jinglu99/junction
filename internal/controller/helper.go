package controller

import (
	"context"
	"errors"

	"github.com/jinglu99/junction/internal/helper"
)

// Helper 经桌面版（macOS）的 root helper 控制内核：内核是 helper 的子进程，管理服务退出不影响它。
// 内核读取的是 helper 运行目录里的配置副本，所以每次应用前都要先 Sync。
type Helper struct {
	Client *helper.Client
}

// ErrDesktopUpdate 是桌面版不支持在线更新内核时的说明。
var ErrDesktopUpdate = errors.New("桌面版随 App 更新内核，不支持在线更新")

func (h *Helper) Status(ctx context.Context) (Status, error) {
	resp, err := h.Client.Call(ctx, helper.Request{Op: helper.OpStatus})
	if err != nil {
		return Status{}, err
	}
	k := resp.Kernel
	if k == nil {
		return Status{}, errors.New("helper 没有返回内核状态")
	}
	sub := map[string]string{"active": "running", "activating": "auto-restart", "failed": "failed"}[k.ActiveState]
	if sub == "" {
		sub = "dead"
	}
	return Status{ActiveState: k.ActiveState, SubState: sub, MainPID: uint32(k.PID), Restarts: k.Restarts}, nil
}

// Reload 只给 sing-box 用（mihomo 走热加载）；桌面版只支持 mihomo，按重启处理。
func (h *Helper) Reload(ctx context.Context) error { return h.Restart(ctx) }

func (h *Helper) Restart(ctx context.Context) error {
	_, err := h.Client.Call(ctx, helper.Request{Op: helper.OpRestart})
	return err
}

func (h *Helper) Update(context.Context, string) error { return ErrDesktopUpdate }

// Start 同步配置后启动内核（已在运行则只同步），返回内核读取的配置路径。
func (h *Helper) Start(ctx context.Context) (string, error) {
	return h.config(ctx, helper.OpStart)
}

// Sync 把管理服务写好的配置复制到内核运行目录，返回内核读取的配置路径（热加载时交给内核 API）。
func (h *Helper) Sync(ctx context.Context) (string, error) {
	return h.config(ctx, helper.OpSync)
}

func (h *Helper) Stop(ctx context.Context) error {
	_, err := h.Client.Call(ctx, helper.Request{Op: helper.OpStop})
	return err
}

func (h *Helper) config(ctx context.Context, op string) (string, error) {
	resp, err := h.Client.Call(ctx, helper.Request{Op: op})
	if err != nil {
		return "", err
	}
	if resp.Config == "" {
		return "", errors.New("helper 没有返回配置路径")
	}
	return resp.Config, nil
}

// SystemProxy 返回系统代理当前指向的端口，0 表示没开。
func (h *Helper) SystemProxy(ctx context.Context) (int, error) {
	resp, err := h.Client.Call(ctx, helper.Request{Op: helper.OpProxyState})
	if err != nil {
		return 0, err
	}
	if resp.Proxy == nil {
		return 0, errors.New("helper 没有返回系统代理状态")
	}
	return *resp.Proxy, nil
}

// SetSystemProxy 把系统代理指向 port；port 为 0 时关闭并恢复开启前的设置。
func (h *Helper) SetSystemProxy(ctx context.Context, port int) error {
	req := helper.Request{Op: helper.OpProxyOff}
	if port > 0 {
		req = helper.Request{Op: helper.OpProxyOn, Port: port}
	}
	_, err := h.Client.Call(ctx, req)
	return err
}
