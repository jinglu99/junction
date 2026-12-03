package autoupdate

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func at(hhmm string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-03 "+hhmm, time.Local)
	return t
}

func TestPolicyValidate(t *testing.T) {
	ok := DefaultPolicy()
	if err := ok.Validate(); err != nil {
		t.Fatalf("默认策略不合法：%v", err)
	}
	if want := (Policy{Notify: true, WindowStart: "03:00", WindowEnd: "06:00", MaxConnections: 20}); ok != want {
		t.Errorf("默认策略 = %+v", ok)
	}
	for _, c := range []struct {
		name string
		edit func(p *Policy)
		want string
	}{
		{"开始格式不对", func(p *Policy) { p.WindowStart = "3点" }, "HH:MM"},
		{"结束超出范围", func(p *Policy) { p.WindowEnd = "24:00" }, "HH:MM"},
		{"开始等于结束", func(p *Policy) { p.WindowEnd = "03:00" }, "不能相同"},
		{"阈值为 0", func(p *Policy) { p.MaxConnections = 0 }, "1–100000"},
		{"阈值太大", func(p *Policy) { p.MaxConnections = 100001 }, "1–100000"},
	} {
		p := DefaultPolicy()
		c.edit(&p)
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s：err = %v", c.name, err)
		}
	}
}

func TestInWindow(t *testing.T) {
	day := Policy{WindowStart: "03:00", WindowEnd: "06:00"}
	night := Policy{WindowStart: "23:30", WindowEnd: "02:00"} // 跨午夜
	for _, c := range []struct {
		p    Policy
		at   string
		want bool
	}{
		{day, "02:59", false}, {day, "03:00", true}, {day, "05:59", true}, {day, "06:00", false},
		{night, "23:29", false}, {night, "23:30", true}, {night, "00:10", true}, {night, "01:59", true}, {night, "02:00", false}, {night, "12:00", false},
	} {
		if got := c.p.InWindow(at(c.at)); got != c.want {
			t.Errorf("%s–%s 在 %s：%v，期望 %v", c.p.WindowStart, c.p.WindowEnd, c.at, got, c.want)
		}
	}
}

// fake 是一台假的机器：有一个最新版本、若干活动连接，自动更新失败过的版本记在 failed 里。
type fake struct {
	mu        sync.Mutex
	policy    Policy
	policyErr error
	latest    string
	latestErr error
	conns     int
	connsErr  error
	failed    map[string]bool
	updateErr error
	now       time.Time
	checks    int
	updates   []string
	onUpdate  func() // 更新成功后的变化（比如最新版不再新）
}

func newFake() *fake {
	p := DefaultPolicy()
	p.Auto = true
	return &fake{policy: p, latest: "v1.19.35", conns: 3, failed: map[string]bool{}, now: at("04:00")}
}

func (f *fake) scheduler() *Scheduler {
	return &Scheduler{
		Policy: func(context.Context) (Policy, error) { return f.policy, f.policyErr },
		Latest: func(context.Context) (string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.checks++
			return f.latest, f.latestErr
		},
		Connections: func(context.Context) (int, error) { return f.conns, f.connsErr },
		Failed:      func(_ context.Context, tag string) (bool, error) { return f.failed[tag], nil },
		Update: func(_ context.Context, tag string, viaProxy bool) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.updateErr != nil {
				return f.updateErr
			}
			name := tag
			if viaProxy {
				name += " 经代理"
			}
			f.updates = append(f.updates, name)
			if f.onUpdate != nil {
				f.onUpdate()
			}
			return nil
		},
		Now: func() time.Time { return f.now },
	}
}

func TestTickUpdatesInIdleWindow(t *testing.T) {
	f := newFake()
	f.onUpdate = func() { f.latest = "" }
	s := f.scheduler()
	s.Tick(context.Background())
	if !reflect.DeepEqual(f.updates, []string{"v1.19.35"}) {
		t.Errorf("更新 = %v", f.updates)
	}
	// 更新完立即重新检查：已经是最新的，没有提醒，也不用等
	if st := s.Status(); st.Latest != "" || st.Waiting != "" || st.CheckedAt != f.now.UnixMilli() || f.checks != 2 {
		t.Errorf("状态 = %+v，检查 %d 次", st, f.checks)
	}
	// 一天之内不再向官方检查
	f.now = f.now.Add(23 * time.Hour)
	s.Tick(context.Background())
	if f.checks != 2 || len(f.updates) != 1 {
		t.Errorf("检查 %d 次，更新 %v", f.checks, f.updates)
	}
	f.now = f.now.Add(time.Hour)
	s.Tick(context.Background())
	if f.checks != 3 {
		t.Errorf("满一天应再检查：%d 次", f.checks)
	}
}

func TestTickViaProxy(t *testing.T) {
	f := newFake()
	f.policy.ViaProxy = true
	f.scheduler().Tick(context.Background())
	if !reflect.DeepEqual(f.updates, []string{"v1.19.35 经代理"}) {
		t.Errorf("更新 = %v", f.updates)
	}
}

func TestTickWaits(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(f *fake)
		want string
	}{
		{"不在时间窗口", func(f *fake) { f.now = at("12:00") }, "等空闲时段 03:00–06:00 再更新到 v1.19.35"},
		{"连接太多", func(f *fake) { f.conns = 20 }, "当前有 20 个活动连接（阈值 20），等连接少的时候再更新到 v1.19.35"},
		{"内核没有响应", func(f *fake) { f.connsErr = errors.New("refused") }, "内核没有响应"},
		{"这个版本自动更新失败过", func(f *fake) { f.failed["v1.19.35"] = true }, "自动更新到 v1.19.35 没有成功过，不再自动重试"},
		{"正有一次更新在跑", func(f *fake) { f.updateErr = errors.New("正在更新内核") }, "这次没能开始自动更新到 v1.19.35：正在更新内核"},
		{"读不到策略", func(f *fake) { f.policyErr = errors.New("数据库坏了") }, "读不到更新策略：数据库坏了"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			c.edit(f)
			s := f.scheduler()
			s.Tick(context.Background())
			if len(f.updates) != 0 || !strings.Contains(s.Status().Waiting, c.want) {
				t.Errorf("更新 = %v，状态 = %+v", f.updates, s.Status())
			}
		})
	}
}

func TestTickFailedUpdateExplainsAtOnce(t *testing.T) {
	// 自动更新没成功（被切回）：这一轮结束时就说明不再重试，不等下一轮
	f := newFake()
	f.onUpdate = func() { f.failed["v1.19.35"] = true }
	s := f.scheduler()
	s.Tick(context.Background())
	if w := s.Status().Waiting; !strings.Contains(w, "自动更新到 v1.19.35 没有成功过") {
		t.Errorf("状态 = %q", w)
	}
}

func TestTickHistoryUnreadable(t *testing.T) {
	f := newFake()
	s := f.scheduler()
	s.Failed = func(context.Context, string) (bool, error) { return false, errors.New("数据库坏了") }
	s.Tick(context.Background())
	if w := s.Status().Waiting; w != "读不到更新历史：数据库坏了" || len(f.updates) != 0 {
		t.Errorf("状态 = %q，更新 %v", w, f.updates)
	}
}

func TestTickNotifyOnly(t *testing.T) {
	// 只提醒：检查并记下新版本，不更新
	f := newFake()
	f.policy.Auto = false
	s := f.scheduler()
	s.Tick(context.Background())
	if st := s.Status(); st.Latest != "v1.19.35" || st.Waiting != "" || len(f.updates) != 0 {
		t.Errorf("状态 = %+v，更新 = %v", st, f.updates)
	}
	// 提醒和自动更新都关掉：不再向官方检查
	f.policy.Notify = false
	f.now = f.now.Add(48 * time.Hour)
	s.Tick(context.Background())
	if f.checks != 1 {
		t.Errorf("检查 %d 次", f.checks)
	}
}

func TestTickNoNewVersion(t *testing.T) {
	f := newFake()
	f.latest = ""
	s := f.scheduler()
	s.Tick(context.Background())
	if st := s.Status(); st.Waiting != "" || len(f.updates) != 0 {
		t.Errorf("状态 = %+v", st)
	}
}

func TestTickCheckErrorRetriesSooner(t *testing.T) {
	f := newFake()
	f.latestErr = errors.New("连不上 GitHub")
	s := f.scheduler()
	s.Tick(context.Background())
	if st := s.Status(); st.CheckError != "连不上 GitHub" || len(f.updates) != 0 {
		t.Errorf("状态 = %+v", st)
	}
	f.now = f.now.Add(59 * time.Minute)
	s.Tick(context.Background())
	if f.checks != 1 {
		t.Errorf("一小时内不应重试：%d", f.checks)
	}
	f.latestErr = nil
	f.now = f.now.Add(time.Minute)
	s.Tick(context.Background())
	if st := s.Status(); f.checks != 3 || st.CheckError != "" || len(f.updates) != 1 { // 更新后又检查一次
		t.Errorf("一小时后重试：检查 %d 次，状态 %+v，更新 %v", f.checks, st, f.updates)
	}
}

func TestRecheck(t *testing.T) {
	f := newFake()
	f.policy.Auto = false
	s := f.scheduler()
	s.Tick(context.Background())
	s.Tick(context.Background())
	if f.checks != 1 {
		t.Fatalf("检查 %d 次", f.checks)
	}
	s.Recheck()
	s.Tick(context.Background())
	if f.checks != 2 {
		t.Errorf("Recheck 后应重新检查：%d 次", f.checks)
	}
}

func TestTickSkipsWhileRunning(t *testing.T) {
	f := newFake()
	s := f.scheduler()
	s.tick.Lock()
	s.Tick(context.Background())
	s.tick.Unlock()
	if f.checks != 0 {
		t.Errorf("上一轮没结束时不应检查：%d", f.checks)
	}
}

func TestStartAndKick(t *testing.T) {
	f := newFake()
	f.policy.Auto = false
	s := f.scheduler()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx, time.Hour)
	waitFor(t, func() bool { return s.Status().Latest == "v1.19.35" })
	f.mu.Lock()
	f.latest = "v1.19.36"
	f.mu.Unlock()
	s.Recheck()
	s.Kick(ctx)
	waitFor(t, func() bool { return s.Status().Latest == "v1.19.36" })
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待超时")
}
