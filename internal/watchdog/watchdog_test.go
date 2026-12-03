package watchdog

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// step 是一次探测的结果；成功时带版本，否则带错误。
type step struct {
	version string
	err     error
}

const okV = "v1.19.34"

var (
	t0      = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	errDown = errors.New("连不上")
)

type fake struct {
	steps   []step
	calls   atomic.Int32
	service func(context.Context) (Service, error)
}

// 按顺序给出结果；用完后一直返回最后一个。
func (f *fake) probe(context.Context) (string, error) {
	i := min(int(f.calls.Add(1))-1, len(f.steps)-1)
	return f.steps[i].version, f.steps[i].err
}

// newFake 建一个看门狗：时钟每次探测走 1 秒，OnChange 的调用都记在 changes 里。
func newFake(steps ...step) (*Watchdog, *fake, *[][2]State) {
	f := &fake{steps: steps}
	changes := &[][2]State{}
	clock := t0
	w := New(f.probe)
	w.Service = func(ctx context.Context) (Service, error) {
		if f.service == nil {
			return Service{}, errors.New("没有监管者")
		}
		return f.service(ctx)
	}
	w.Now = func() time.Time { clock = clock.Add(time.Second); return clock }
	w.OnChange = func(prev, cur State) { *changes = append(*changes, [2]State{prev, cur}) }
	return w, f, changes
}

func at(sec int) int64 { return t0.Add(time.Duration(sec) * time.Second).UnixMilli() }

func TestCheckTransitions(t *testing.T) {
	w, f, changes := newFake(
		step{version: okV}, step{err: errDown}, step{version: okV},
		step{err: errDown}, step{err: errDown}, step{err: errDown},
		step{version: "v1.19.35"},
	)
	f.service = func(context.Context) (Service, error) {
		return Service{ActiveState: "active", SubState: "running"}, nil
	}

	steps := []struct {
		what    string
		running bool
		version string
		since   int64
		fails   int
		err     string
		svc     bool
	}{
		{"第一次成功", true, okV, at(1), 0, "", false},
		{"失败一次还不算没有响应", true, "", at(2), 1, "连不上", false},
		{"恢复", true, okV, at(3), 0, "", false},
		{"又一次失败的第一次", true, "", at(4), 1, "连不上", false},
		{"连续失败达到阈值：没有响应，开始时间是第一次失败", false, "", at(4), 2, "连不上", true},
		{"继续失败：开始时间不变", false, "", at(4), 3, "连不上", true},
		{"恢复后版本和服务状态更新", true, "v1.19.35", at(7), 0, "", false},
	}
	for _, s := range steps {
		got := w.Check(context.Background())
		if got.Running != s.running || got.Version != s.version || got.Since != s.since || got.Failures != s.fails || got.LastErr != s.err {
			t.Errorf("%s：State = %+v", s.what, got)
		}
		if s.svc != (got.Service != nil) || (s.svc && *got.Service != (Service{ActiveState: "active", SubState: "running"})) {
			t.Errorf("%s：Service = %+v", s.what, got.Service)
		}
		if w.State() != got {
			t.Errorf("%s：State() 与 Check 返回的不一致", s.what)
		}
	}
	// 只在“响应 / 没有响应”变化时通知：响应 → 没有响应、没有响应 → 响应
	if len(*changes) != 2 {
		t.Fatalf("OnChange 调用了 %d 次，期望 2 次：%+v", len(*changes), *changes)
	}
	down, up := (*changes)[0], (*changes)[1]
	if !down[0].Running || down[1].Running || up[0].Running || !up[1].Running {
		t.Errorf("变化的方向不对：%+v", *changes)
	}
	// 没有响应的时长 = 恢复时间 − 第一次失败的时间 = 第 7 秒 − 第 4 秒
	if up[1].Since-up[0].Since != 3000 {
		t.Errorf("没有响应的时长 = %d 毫秒，期望 3000", up[1].Since-up[0].Since)
	}
}

func TestStartupDown(t *testing.T) {
	w, f, changes := newFake(step{err: errDown})
	f.service = func(context.Context) (Service, error) {
		return Service{ActiveState: "failed", SubState: "failed", Restarts: 2}, nil
	}

	// 启动时先按“正常”算：第一次失败不打扰用户，连续失败达到阈值才判定为没有响应
	for i, want := range []struct {
		running bool
		fails   int
		svc     *Service
	}{
		{true, 1, nil},
		{false, 2, &Service{ActiveState: "failed", SubState: "failed", Restarts: 2}},
	} {
		got := w.Check(context.Background())
		if got.Running != want.running || got.Failures != want.fails || got.Since != at(1) {
			t.Errorf("第 %d 次：State = %+v", i+1, got)
		}
		if want.svc == nil {
			if got.Service != nil {
				t.Errorf("第 %d 次：阈值没到就读了服务状态：%+v", i+1, got.Service)
			}
		} else if got.Service == nil || *got.Service != *want.svc {
			t.Errorf("第 %d 次：Service = %+v", i+1, got.Service)
		}
	}
	// 判定为没有响应时通知一次，之后不再重复
	w.Check(context.Background())
	if len(*changes) != 1 || (*changes)[0][1].Running {
		t.Errorf("OnChange 调用 = %+v", *changes)
	}
}

func TestThreshold(t *testing.T) {
	for _, c := range []struct {
		threshold int
		need      int // 连续失败几次才算没有响应
	}{
		{0, 2}, {1, 1}, {3, 3},
	} {
		w, _, _ := newFake(step{version: okV}, step{err: errDown})
		w.Threshold = c.threshold
		w.Check(context.Background())
		for i := 1; i <= c.need; i++ {
			if got := w.Check(context.Background()); got.Running != (i < c.need) {
				t.Errorf("阈值 %d：第 %d 次失败后 Running = %v", c.threshold, i, got.Running)
			}
		}
	}
}

func TestServiceUnavailable(t *testing.T) {
	for _, c := range []struct {
		what string
		svc  func(context.Context) (Service, error)
	}{
		{"没有监管者（nil）", nil},
		{"读不到（没有 systemd 或没有权限）", func(context.Context) (Service, error) { return Service{}, errors.New("无法连接 systemd") }},
	} {
		w, f, _ := newFake(step{err: errDown})
		f.service = c.svc
		w.Check(context.Background())
		if got := w.Check(context.Background()); got.Running || got.Service != nil {
			t.Errorf("%s：State = %+v", c.what, got)
		}
	}
}

func TestProbeTimeout(t *testing.T) {
	w, f, _ := newFake(step{err: context.DeadlineExceeded})
	f.service = func(ctx context.Context) (Service, error) {
		// 探测的 ctx 已经超时，读服务状态时要另起一个
		if err := ctx.Err(); err != nil {
			t.Errorf("读服务状态时拿到的是已经结束的 ctx：%v", err)
		}
		return Service{ActiveState: "active"}, nil
	}
	w.Timeout = 20 * time.Millisecond
	w.Check(context.Background())
	got := w.Check(context.Background())
	if got.Running || !strings.Contains(got.LastErr, "deadline exceeded") || got.Service == nil {
		t.Errorf("State = %+v", got)
	}
}

func TestStart(t *testing.T) {
	var down atomic.Bool
	var calls atomic.Int32
	w := New(func(context.Context) (string, error) {
		calls.Add(1)
		if down.Load() {
			return "", errDown
		}
		return okV, nil
	})
	w.Interval, w.Timeout = 5*time.Millisecond, time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.Start(ctx)
	if st := w.State(); !st.Running || st.Version != okV {
		t.Fatalf("Start 返回时状态应已可用：%+v", st)
	}

	down.Store(true)
	deadline := time.Now().Add(3 * time.Second)
	for w.State().Running {
		if time.Now().After(deadline) {
			t.Fatalf("后台没有继续探测：%+v", w.State())
		}
		time.Sleep(2 * time.Millisecond)
	}

	cancel()
	n := calls.Load()
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != n {
		t.Errorf("ctx 结束后仍在探测：%d → %d", n, calls.Load())
	}
}
