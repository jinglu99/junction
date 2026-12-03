// Package controller 控制内核进程。内核由 systemd（native）或 s6（docker）监管，
// 管理服务只经 KernelController 操作它，不假设具体部署模式。
package controller

import "context"

type KernelController interface {
	Status(ctx context.Context) (Status, error)
	// Reload 让内核重读配置文件（mihomo 走热加载，不调用这里；sing-box 用它发 SIGHUP）。
	Reload(ctx context.Context) error
	Restart(ctx context.Context) error
	// Update 启动一次内核更新服务并等它结束（native：junction-kernel-update@<实例>.service；docker：s6 的 kernel-update 服务）；
	// 实例就是更新服务的参数“内核-版本[-direct|proxy]”，由管理服务先校验。结果由更新服务写进报告文件。
	Update(ctx context.Context, instance string) error
}

type Status struct {
	ActiveState string // active | reloading | inactive | failed | activating | deactivating
	SubState    string
	MainPID     uint32
	Restarts    uint32 // 监管者自动拉起的次数
}

func (s Status) Running() bool {
	return s.ActiveState == "active" || s.ActiveState == "reloading"
}
