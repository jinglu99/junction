// Package controller 控制内核进程。内核由 systemd（native）或 s6（docker）监管，
// 管理服务只经 KernelController 操作它，不假设具体部署模式。
package controller

import "context"

type KernelController interface {
	Status(ctx context.Context) (Status, error)
	// Reload 让内核重读配置文件（mihomo 走热加载，不调用这里；sing-box 用它发 SIGHUP）。
	Reload(ctx context.Context) error
	Restart(ctx context.Context) error
}

type Status struct {
	ActiveState string // active | reloading | inactive | failed | activating | deactivating
	SubState    string
	MainPID     uint32
	Restarts    uint32 // systemd 自动拉起的次数
}

func (s Status) Running() bool {
	return s.ActiveState == "active" || s.ActiveState == "reloading"
}
