package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeBus struct {
	props    map[string]any
	svc      map[string]any
	propsErr error
	svcErr   error
	startErr error
	result   string // 写入任务结果通道；空表示不回复
	calls    []string
	closed   bool
}

func (f *fakeBus) job(name, unit string, ch chan<- string) (int, error) {
	f.calls = append(f.calls, name+" "+unit)
	if f.startErr != nil {
		return 0, f.startErr
	}
	if f.result != "" {
		ch <- f.result
	}
	return 1, nil
}

func (f *fakeBus) ReloadUnitContext(_ context.Context, unit, mode string, ch chan<- string) (int, error) {
	return f.job("reload/"+mode, unit, ch)
}

func (f *fakeBus) RestartUnitContext(_ context.Context, unit, mode string, ch chan<- string) (int, error) {
	return f.job("restart/"+mode, unit, ch)
}

func (f *fakeBus) StartUnitContext(_ context.Context, unit, mode string, ch chan<- string) (int, error) {
	return f.job("start/"+mode, unit, ch)
}

func (f *fakeBus) GetUnitPropertiesContext(context.Context, string) (map[string]any, error) {
	return f.props, f.propsErr
}

func (f *fakeBus) GetUnitTypePropertiesContext(_ context.Context, _, unitType string) (map[string]any, error) {
	if unitType != "Service" {
		return nil, errors.New("unit 类型错误")
	}
	return f.svc, f.svcErr
}

func (f *fakeBus) Close() { f.closed = true }

func withBus(b *fakeBus) *Systemd {
	return &Systemd{Unit: "junction-kernel.service", dial: func(context.Context) (bus, error) { return b, nil }}
}

func TestStatus(t *testing.T) {
	b := &fakeBus{
		props: map[string]any{"LoadState": "loaded", "ActiveState": "active", "SubState": "running"},
		svc:   map[string]any{"MainPID": uint32(1234), "NRestarts": uint32(2)},
	}
	st, err := withBus(b).Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st != (Status{ActiveState: "active", SubState: "running", MainPID: 1234, Restarts: 2}) || !st.Running() {
		t.Errorf("Status = %+v", st)
	}
	if !b.closed {
		t.Error("连接没有关闭")
	}
	if (Status{ActiveState: "failed"}).Running() || !(Status{ActiveState: "reloading"}).Running() {
		t.Error("Running() 判断错误")
	}
}

func TestStatusErrors(t *testing.T) {
	tests := []struct {
		name string
		bus  *fakeBus
		want string
	}{
		{"unit 不存在", &fakeBus{props: map[string]any{"LoadState": "not-found"}}, "找不到内核服务 junction-kernel.service"},
		{"读属性失败", &fakeBus{propsErr: errors.New("boom")}, "操作内核服务 junction-kernel.service 失败：boom"},
		{"读 Service 属性失败", &fakeBus{props: map[string]any{"LoadState": "loaded"}, svcErr: dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}}, "没有权限控制内核服务"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := withBus(tt.bus).Status(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v，期望包含 %q", err, tt.want)
			}
		})
	}
}

func TestJobs(t *testing.T) {
	ctx := context.Background()
	b := &fakeBus{result: "done"}
	s := withBus(b)
	if err := s.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, "mihomo-v1.19.35-proxy"); err != nil {
		t.Fatal(err)
	}
	want := []string{"reload/replace junction-kernel.service", "restart/replace junction-kernel.service",
		"start/replace junction-kernel-update@mihomo-v1.19.35-proxy.service"}
	if strings.Join(b.calls, ";") != strings.Join(want, ";") {
		t.Errorf("调用 = %v，期望 %v", b.calls, want)
	}
}

func TestJobErrors(t *testing.T) {
	tests := []struct {
		name string
		bus  *fakeBus
		want string
	}{
		{"任务失败", &fakeBus{result: "failed"}, "重载内核服务 junction-kernel.service 未成功（failed）：请用 journalctl -u junction-kernel.service"},
		{"polkit 拒绝（值）", &fakeBus{startErr: dbus.Error{Name: "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired"}}, "没有权限控制内核服务"},
		{"polkit 拒绝（指针）", &fakeBus{startErr: &dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}}, "没有权限控制内核服务"},
		{"unit 不存在", &fakeBus{startErr: dbus.Error{Name: "org.freedesktop.systemd1.NoSuchUnit"}}, "找不到内核服务"},
		{"其他错误", &fakeBus{startErr: errors.New("boom")}, "操作内核服务 junction-kernel.service 失败：boom"},
		{"等待超时", &fakeBus{}, "等待重载内核服务 junction-kernel.service 超时"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			err := withBus(tt.bus).Reload(ctx)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v，期望包含 %q", err, tt.want)
			}
		})
	}
}

func TestDialError(t *testing.T) {
	s := &Systemd{Unit: "u", dial: func(context.Context) (bus, error) { return nil, errors.New("no bus") }}
	if _, err := s.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "无法连接 systemd") {
		t.Errorf("Status err = %v", err)
	}
	if err := s.Restart(context.Background()); err == nil || !strings.Contains(err.Error(), "无法连接 systemd") {
		t.Errorf("Restart err = %v", err)
	}
}

func TestNewSystemd(t *testing.T) {
	if s := NewSystemd("x.service"); s.Unit != "x.service" || s.dial == nil || s.sudo == nil {
		t.Errorf("NewSystemd = %+v", s)
	}
}

func TestSudoFallback(t *testing.T) {
	denied := dbus.Error{Name: "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired"}
	var got []string
	s := withBus(&fakeBus{startErr: denied})
	s.sudo = func(_ context.Context, verb, unit string) error {
		got = append(got, verb+" "+unit)
		return nil
	}
	if err := s.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Restart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ";") != "reload junction-kernel.service;restart junction-kernel.service" {
		t.Errorf("sudo 调用 = %v", got)
	}

	s.sudo = func(context.Context, string, string) error { return errors.New("a password is required") }
	if err := s.Reload(context.Background()); err == nil || !strings.Contains(err.Error(), "没有权限控制内核服务") || !strings.Contains(err.Error(), "sudoers 退路也失败") {
		t.Errorf("两条路都不通：%v", err)
	}

	// 其他错误不走 sudo
	called := false
	s = withBus(&fakeBus{result: "failed"})
	s.sudo = func(context.Context, string, string) error { called = true; return nil }
	if err := s.Reload(context.Background()); err == nil || called {
		t.Errorf("任务失败不应退回 sudo：%v %v", err, called)
	}
}

func TestUpdate(t *testing.T) {
	ctx := context.Background()
	// polkit 拒绝时退回 sudoers：执行 systemctl start <更新服务的实例>
	b := &fakeBus{startErr: dbus.Error{Name: "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired"}}
	s := withBus(b)
	var sudo []string
	s.sudo = func(_ context.Context, verb, unit string) error {
		sudo = append(sudo, verb+" "+unit)
		return nil
	}
	if err := s.Update(ctx, "mihomo-v1.19.35-direct"); err != nil || len(sudo) != 1 || sudo[0] != "start junction-kernel-update@mihomo-v1.19.35-direct.service" {
		t.Errorf("err = %v，sudo = %v", err, sudo)
	}
	// 两条路都不通时一起报告
	s.sudo = func(context.Context, string, string) error { return errors.New("sudo: a password is required") }
	if err := s.Update(ctx, "mihomo-v1.19.35-direct"); err == nil || !strings.Contains(err.Error(), "sudoers 退路也失败") {
		t.Errorf("err = %v", err)
	}
	// 实例名不合法：不碰 systemd
	strict := &fakeBus{result: "done"}
	if err := withBus(strict).Update(ctx, "mihomo-../x"); err == nil || len(strict.calls) != 0 {
		t.Errorf("err = %v，调用 = %v", err, strict.calls)
	}
	// 更新服务自己失败（任务结果是 failed）
	failed := &fakeBus{result: "failed"}
	if err := withBus(failed).Update(ctx, "singbox-v1.14.8-proxy"); err == nil || !strings.Contains(err.Error(), "junction-kernel-update@singbox-v1.14.8-proxy.service 未成功") {
		t.Errorf("err = %v", err)
	}
}

func TestUpdateErrorsNameTheUpdateUnit(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		bus  *fakeBus
		want []string
	}{
		{&fakeBus{startErr: dbus.Error{Name: "org.freedesktop.systemd1.NoSuchUnit"}}, []string{"找不到更新服务 junction-kernel-update@mihomo-v1.19.35.service", "重新运行安装脚本"}},
		{&fakeBus{startErr: dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}}, []string{"没有权限控制更新服务 junction-kernel-update@mihomo-v1.19.35.service"}},
		{&fakeBus{startErr: errors.New("boom")}, []string{"操作更新服务 junction-kernel-update@mihomo-v1.19.35.service 失败：boom"}},
	} {
		err := withBus(c.bus).Update(ctx, "mihomo-v1.19.35")
		if err == nil {
			t.Fatalf("期望报错：%v", c.want)
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("err = %v，期望包含 %q", err, w)
			}
		}
		if strings.Contains(err.Error(), "junction-kernel.service") {
			t.Errorf("报错里不该出现内核服务的单元名：%v", err)
		}
	}
}
