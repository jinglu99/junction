package watchdog

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRestartPolicyValidate(t *testing.T) {
	if err := DefaultRestartPolicy().Validate(); err != nil {
		t.Fatal(err)
	}
	if p := DefaultRestartPolicy(); p.Enabled || p.AfterSeconds != 60 || p.MinIntervalMinutes != 10 {
		t.Errorf("默认 = %+v", p)
	}
	for _, c := range []struct {
		p    RestartPolicy
		want string
	}{
		{RestartPolicy{AfterSeconds: 14, MinIntervalMinutes: 10}, "15 秒～30 分钟"},
		{RestartPolicy{AfterSeconds: 1801, MinIntervalMinutes: 10}, "15 秒～30 分钟"},
		{RestartPolicy{AfterSeconds: 60, MinIntervalMinutes: 0}, "1 分钟～24 小时"},
		{RestartPolicy{AfterSeconds: 60, MinIntervalMinutes: 1441}, "1 分钟～24 小时"},
	} {
		if err := c.p.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v：%v", c.p, err)
		}
	}
}

type restartFixture struct {
	a        *AutoRestart
	now      time.Time
	policy   RestartPolicy
	restarts int
	err      error
	busy     bool
	released int
	logged   []RestartRecord
}

func newRestartFixture() *restartFixture {
	f := &restartFixture{now: t0, policy: RestartPolicy{Enabled: true, AfterSeconds: 60, MinIntervalMinutes: 10}}
	f.a = &AutoRestart{
		Policy:  func(context.Context) (RestartPolicy, error) { return f.policy, nil },
		Restart: func(context.Context) error { f.restarts++; return f.err },
		Acquire: func() (func(), bool) {
			if f.busy {
				return nil, false
			}
			return func() { f.released++ }, true
		},
		Now:       func() time.Time { return f.now },
		OnRestart: func(_ State, rec RestartRecord) { f.logged = append(f.logged, rec) },
	}
	return f
}

// down 是一个从 since 起没有响应的状态，服务状态为 active。
func down(since time.Time, active string) State {
	return State{Running: false, Since: since.UnixMilli(), Failures: 3, Service: &Service{ActiveState: active, SubState: "running"}}
}

func TestAutoRestart(t *testing.T) {
	f := newRestartFixture()
	ctx := context.Background()
	// 没响应 59 秒：还不到时候
	f.now = t0.Add(59 * time.Second)
	if f.a.Consider(ctx, down(t0, "active")) || f.restarts != 0 {
		t.Fatalf("未到时就重启了")
	}
	if f.a.Last() != nil {
		t.Errorf("还没重启过：%+v", f.a.Last())
	}
	f.now = t0.Add(60 * time.Second)
	if !f.a.Consider(ctx, down(t0, "active")) || f.restarts != 1 || f.released != 1 {
		t.Fatalf("到时应重启：%d 次，释放 %d 次", f.restarts, f.released)
	}
	want := RestartRecord{At: f.now.UnixMilli(), DownMS: 60000, OK: true}
	if *f.a.Last() != want || len(f.logged) != 1 || f.logged[0] != want {
		t.Errorf("记录 = %+v，日志 = %+v", f.a.Last(), f.logged)
	}
	// 间隔内再次无响应：只告警
	f.now = t0.Add(10*time.Minute + 59*time.Second)
	if f.a.Consider(ctx, down(t0.Add(5*time.Minute), "active")) || f.restarts != 1 {
		t.Errorf("最短间隔内不应再重启")
	}
	f.now = t0.Add(11 * time.Minute)
	if !f.a.Consider(ctx, down(t0.Add(5*time.Minute), "active")) || f.restarts != 2 {
		t.Errorf("过了最短间隔应再重启")
	}
}

func TestAutoRestartSkips(t *testing.T) {
	late := t0.Add(time.Hour)
	for _, c := range []struct {
		name string
		st   State
		edit func(f *restartFixture)
	}{
		{"内核在响应", State{Running: true, Since: t0.UnixMilli()}, nil},
		{"读不到服务状态（没有监管者）", State{Since: t0.UnixMilli()}, nil},
		{"正在启动", down(t0, "activating"), nil},
		{"正在重载", down(t0, "reloading"), nil},
		{"已经失败", down(t0, "failed"), nil},
		{"没有在运行", down(t0, "inactive"), nil},
		{"关着", down(t0, "active"), func(f *restartFixture) { f.policy.Enabled = false }},
		{"读不到策略", down(t0, "active"), func(f *restartFixture) {
			f.a.Policy = func(context.Context) (RestartPolicy, error) { return RestartPolicy{}, errors.New("坏了") }
		}},
		{"正在更新内核", down(t0, "active"), func(f *restartFixture) { f.busy = true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRestartFixture()
			f.now = late
			if c.edit != nil {
				c.edit(f)
			}
			if f.a.Consider(context.Background(), c.st) || f.restarts != 0 || f.a.Last() != nil {
				t.Errorf("不应重启：%d 次", f.restarts)
			}
		})
	}
}

func TestAutoRestartFailure(t *testing.T) {
	f := newRestartFixture()
	f.err = errors.New("单元启动失败")
	f.now = t0.Add(2 * time.Minute)
	if !f.a.Consider(context.Background(), down(t0, "active")) {
		t.Fatal("应尝试重启")
	}
	if r := f.a.Last(); r.OK || r.Message != "重启失败：单元启动失败" || r.DownMS != 120000 {
		t.Errorf("记录 = %+v", r)
	}
	// 失败的这次也算一次：间隔内不再重试
	f.err = nil
	f.now = f.now.Add(time.Minute)
	if f.a.Consider(context.Background(), down(t0, "active")) {
		t.Error("间隔内不应重试")
	}
}

func TestAutoRestartDefaultClock(t *testing.T) {
	f := newRestartFixture()
	f.a.Now = nil
	if !f.a.Consider(context.Background(), down(time.Now().Add(-2*time.Minute), "active")) {
		t.Error("应重启")
	}
}
