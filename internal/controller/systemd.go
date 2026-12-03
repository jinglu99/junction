package controller

import (
	"context"
	"errors"
	"fmt"
	"os/exec"

	sd "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
	"github.com/jinglu99/junction/internal/kernelupdate"
)

// bus 是用到的 systemd D-Bus 方法，单测里替换为假实现。
type bus interface {
	ReloadUnitContext(ctx context.Context, name, mode string, ch chan<- string) (int, error)
	StartUnitContext(ctx context.Context, name, mode string, ch chan<- string) (int, error)
	RestartUnitContext(ctx context.Context, name, mode string, ch chan<- string) (int, error)
	GetUnitPropertiesContext(ctx context.Context, unit string) (map[string]any, error)
	GetUnitTypePropertiesContext(ctx context.Context, unit, unitType string) (map[string]any, error)
	Close()
}

// Systemd 经 systemd D-Bus 控制内核服务；权限由 polkit 规则授予（只放行内核 unit）。
// 没有 polkit 的系统上 D-Bus 会拒绝，这时退回 sudoers 规则放行的 sudo -n systemctl。
type Systemd struct {
	Unit string
	dial func(ctx context.Context) (bus, error)
	sudo func(ctx context.Context, verb, unit string) error
}

var errDenied = errors.New("没有权限")

func NewSystemd(unit string) *Systemd {
	return &Systemd{Unit: unit,
		dial: func(ctx context.Context) (bus, error) { return sd.NewSystemConnectionContext(ctx) },
		sudo: func(ctx context.Context, verb, unit string) error {
			out, err := exec.CommandContext(ctx, "sudo", "-n", "/usr/bin/systemctl", verb, unit).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%w：%s", err, out)
			}
			return nil
		},
	}
}

// UpdateUnitPrefix 是内核更新服务的模板单元，实例就是更新服务的参数。
const UpdateUnitPrefix = "junction-kernel-update@"

// Update 启动更新服务的实例并等它跑完（oneshot：进程退出时任务才结束）。更新服务的参数只接受一种形式，先校验再拼单元名。
func (s *Systemd) Update(ctx context.Context, instance string) error {
	if _, err := kernelupdate.Parse(instance); err != nil {
		return err
	}
	t := target{unit: UpdateUnitPrefix + instance + ".service", name: "更新服务 junction-kernel-update@" + instance + ".service", log: "日志",
		missing: "请检查 junction-kernel-update@.service 有没有安装（重新运行安装脚本即可）"}
	err := s.job(ctx, "更新", t, func(c bus, ch chan<- string) (int, error) {
		return c.StartUnitContext(ctx, t.unit, "replace", ch)
	})
	if !errors.Is(err, errDenied) || s.sudo == nil {
		return err
	}
	if serr := s.sudo(ctx, "start", t.unit); serr != nil {
		return fmt.Errorf("%w；sudoers 退路也失败：%v", err, serr)
	}
	return nil
}

// 每次操作新建连接：调用很少，且不受 dbus 重启影响。
func (s *Systemd) conn(ctx context.Context) (bus, error) {
	c, err := s.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("无法连接 systemd：%w", err)
	}
	return c, nil
}

func (s *Systemd) Status(ctx context.Context) (Status, error) {
	c, err := s.conn(ctx)
	if err != nil {
		return Status{}, err
	}
	defer c.Close()
	props, err := c.GetUnitPropertiesContext(ctx, s.Unit)
	if err != nil {
		return Status{}, s.translate(err)
	}
	if props["LoadState"] == "not-found" {
		return Status{}, s.notFound()
	}
	st := Status{}
	st.ActiveState, _ = props["ActiveState"].(string)
	st.SubState, _ = props["SubState"].(string)
	svc, err := c.GetUnitTypePropertiesContext(ctx, s.Unit, "Service")
	if err != nil {
		return Status{}, s.translate(err)
	}
	st.MainPID, _ = svc["MainPID"].(uint32)
	st.Restarts, _ = svc["NRestarts"].(uint32)
	return st, nil
}

func (s *Systemd) Reload(ctx context.Context) error {
	return s.withSudo(ctx, "reload", s.job(ctx, "重载", s.kernelTarget(), func(c bus, ch chan<- string) (int, error) {
		return c.ReloadUnitContext(ctx, s.Unit, "replace", ch)
	}))
}

func (s *Systemd) Restart(ctx context.Context) error {
	return s.withSudo(ctx, "restart", s.job(ctx, "重启", s.kernelTarget(), func(c bus, ch chan<- string) (int, error) {
		return c.RestartUnitContext(ctx, s.Unit, "replace", ch)
	}))
}

// target 是被操作的 systemd 单元，以及出错时给用户看的说明（内核服务，或更新服务的某个实例）。
type target struct {
	unit    string
	name    string // 如“内核服务 junction-kernel.service”
	log     string // 出错时让用户去看的日志
	missing string // 单元不存在时的处理办法
}

func (s *Systemd) kernelTarget() target {
	return target{unit: s.Unit, name: "内核服务 " + s.Unit, log: "内核日志", missing: "请检查安装或 KERNEL_UNIT 设置"}
}

// withSudo 在 D-Bus 因权限被拒时改用 sudoers 退路；两条路都不通时一起报告。
func (s *Systemd) withSudo(ctx context.Context, verb string, err error) error {
	if !errors.Is(err, errDenied) || s.sudo == nil {
		return err
	}
	if serr := s.sudo(ctx, verb, s.Unit); serr != nil {
		return fmt.Errorf("%w；sudoers 退路也失败：%v", err, serr)
	}
	return nil
}

// job 提交 systemd 任务并等它结束；结果不是 done 就算失败。
func (s *Systemd) job(ctx context.Context, action string, t target, start func(bus, chan<- string) (int, error)) error {
	c, err := s.conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	ch := make(chan string, 1)
	if _, err := start(c, ch); err != nil {
		return s.translateFor(t, err)
	}
	select {
	case result := <-ch:
		if result != "done" {
			return fmt.Errorf("%s%s 未成功（%s）：请用 journalctl -u %s 查看%s", action, t.name, result, t.unit, t.log)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("等待%s%s 超时：%w", action, t.name, ctx.Err())
	}
}

func (s *Systemd) notFound() error {
	return fmt.Errorf("找不到内核服务 %s：%s", s.Unit, s.kernelTarget().missing)
}

func (s *Systemd) translate(err error) error { return s.translateFor(s.kernelTarget(), err) }

func (s *Systemd) translateFor(t target, err error) error {
	switch dbusName(err) {
	case "org.freedesktop.DBus.Error.AccessDenied", "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired":
		return fmt.Errorf("%w控制%s：请检查 polkit 规则 /etc/polkit-1/rules.d/50-junction.rules（或 /etc/sudoers.d/junction）：%w", errDenied, t.name, err)
	case "org.freedesktop.systemd1.NoSuchUnit", "org.freedesktop.systemd1.LoadFailed":
		return fmt.Errorf("找不到%s：%s：%w", t.name, t.missing, err)
	}
	return fmt.Errorf("操作%s 失败：%w", t.name, err)
}

// D-Bus 错误可能以值或指针的形式返回。
func dbusName(err error) string {
	var v dbus.Error
	if errors.As(err, &v) {
		return v.Name
	}
	var p *dbus.Error
	if errors.As(err, &p) {
		return p.Name
	}
	return ""
}
