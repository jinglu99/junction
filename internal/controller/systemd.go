package controller

import (
	"context"
	"errors"
	"fmt"
	"os/exec"

	sd "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"
)

// bus 是用到的 systemd D-Bus 方法，单测里替换为假实现。
type bus interface {
	ReloadUnitContext(ctx context.Context, name, mode string, ch chan<- string) (int, error)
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
	return s.withSudo(ctx, "reload", s.job(ctx, "重载", func(c bus, ch chan<- string) (int, error) {
		return c.ReloadUnitContext(ctx, s.Unit, "replace", ch)
	}))
}

func (s *Systemd) Restart(ctx context.Context) error {
	return s.withSudo(ctx, "restart", s.job(ctx, "重启", func(c bus, ch chan<- string) (int, error) {
		return c.RestartUnitContext(ctx, s.Unit, "replace", ch)
	}))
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
func (s *Systemd) job(ctx context.Context, action string, start func(bus, chan<- string) (int, error)) error {
	c, err := s.conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	ch := make(chan string, 1)
	if _, err := start(c, ch); err != nil {
		return s.translate(err)
	}
	select {
	case result := <-ch:
		if result != "done" {
			return fmt.Errorf("%s内核服务 %s 未成功（%s）：请用 journalctl -u %s 查看内核日志", action, s.Unit, result, s.Unit)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("等待%s内核服务 %s 超时：%w", action, s.Unit, ctx.Err())
	}
}

func (s *Systemd) notFound() error {
	return fmt.Errorf("找不到内核服务 %s：请检查安装或 KERNEL_UNIT 设置", s.Unit)
}

func (s *Systemd) translate(err error) error {
	switch dbusName(err) {
	case "org.freedesktop.DBus.Error.AccessDenied", "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired":
		return fmt.Errorf("%w控制内核服务 %s：请检查 polkit 规则 /etc/polkit-1/rules.d/50-junction.rules（或 /etc/sudoers.d/junction）：%w", errDenied, s.Unit, err)
	case "org.freedesktop.systemd1.NoSuchUnit", "org.freedesktop.systemd1.LoadFailed":
		return fmt.Errorf("%w：%w", s.notFound(), err)
	}
	return fmt.Errorf("操作内核服务 %s 失败：%w", s.Unit, err)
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
