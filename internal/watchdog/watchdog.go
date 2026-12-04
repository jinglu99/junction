// Package watchdog 定时探测内核 API，判断内核是否还在响应。
// 进程崩溃由监管者（systemd / s6）拉起；进程还在但不响应时默认只告警，误判时重启会断掉全部连接。
// 用户可以打开自动重启（AutoRestart，决策 D42），按等待时长和最短间隔经监管者重启。
package watchdog

import (
	"context"
	"sync"
	"time"
)

// Service 是内核服务在监管者那里的状态。只在内核没有响应时读取，用来区分“进程没在运行”和“进程在运行但不响应”。
type Service struct {
	ActiveState string `json:"activeState"` // active | reloading | inactive | failed | activating ...
	SubState    string `json:"subState"`
	Restarts    uint32 `json:"restarts"` // 监管者自动拉起的次数
}

type State struct {
	Running  bool     `json:"running"`
	Version  string   `json:"version"`  // 探测成功时读到的内核版本；没有响应时为空
	Since    int64    `json:"since"`    // 最近一次在“正常 / 有失败”之间变化的时间（毫秒时间戳）
	Failures int      `json:"failures"` // 连续失败的次数
	LastErr  string   `json:"lastError,omitempty"`
	Service  *Service `json:"service,omitempty"` // 没有响应时内核服务的状态；读不到时为空
}

type Watchdog struct {
	// Probe 探测内核并返回它的版本；出错说明内核没有响应。
	Probe   func(ctx context.Context) (string, error)
	Service func(ctx context.Context) (Service, error) // 读内核服务的状态；可以为 nil

	Interval  time.Duration // 探测间隔，默认 5 秒
	Timeout   time.Duration // 单次探测的超时，默认 3 秒
	Threshold int           // 连续失败几次判定为没有响应，默认 2
	// OnChange 在“响应 / 没有响应”之间变化时调用（启动后判定为没有响应也算）。
	OnChange func(prev, cur State)
	Now      func() time.Time

	mu       sync.Mutex
	st       State
	checked  bool
	degraded bool // 上次成功之后是否已有失败
	reported bool // 当前的“没有响应”是否已经通过 OnChange 报告过
}

func New(probe func(ctx context.Context) (string, error)) *Watchdog {
	return &Watchdog{Probe: probe}
}

func (w *Watchdog) interval() time.Duration { return orDefault(w.Interval, 5*time.Second) }
func (w *Watchdog) timeout() time.Duration  { return orDefault(w.Timeout, 3*time.Second) }

func (w *Watchdog) threshold() int {
	if w.Threshold > 0 {
		return w.Threshold
	}
	return 2
}

func orDefault(v, def time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return def
}

func (w *Watchdog) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Start 立即探测一次（返回时状态已可用），然后按间隔在后台继续探测，直到 ctx 结束。
func (w *Watchdog) Start(ctx context.Context) {
	w.Check(ctx)
	go func() {
		t := time.NewTicker(w.interval())
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				w.Check(ctx)
			}
		}
	}()
}

// Check 立即探测一次并返回最新状态。连续失败达到 Threshold 次才算没有响应，偶尔失败一次不打扰用户；
// 启动时也按“正常”算，等探测有了结论。
func (w *Watchdog) Check(ctx context.Context) State {
	ctx, cancel := context.WithTimeout(ctx, w.timeout())
	defer cancel()
	version, err := w.Probe(ctx)

	w.mu.Lock()
	now := w.now().UnixMilli()
	prev, cur, streakFailed, first := w.st, w.st, w.degraded, !w.checked
	w.checked, w.degraded = true, err != nil
	if err == nil {
		if streakFailed || first {
			cur.Since = now
		}
		cur.Running, cur.Version, cur.Failures, cur.LastErr, cur.Service = true, version, 0, "", nil
	} else {
		if !streakFailed {
			cur.Since = now
		}
		cur.Version, cur.LastErr = "", err.Error()
		cur.Failures++
		cur.Running = cur.Failures < w.threshold()
		if !cur.Running && w.Service != nil {
			cur.Service = w.serviceStatus(ctx)
		}
	}
	w.st = cur
	notify := false
	switch {
	case cur.Running && (prev.Running || first): // 一直正常；或刚启动
	case cur.Running: // 没有响应 → 恢复
		w.reported = false
		notify = true
	case prev.Running || !w.reported: // 正常 → 没有响应；或启动后判定为没有响应
		w.reported = true
		notify = true
	}
	onChange := w.OnChange
	w.mu.Unlock()

	if notify && onChange != nil {
		onChange(prev, cur)
	}
	return cur
}

// serviceStatus 读内核服务的状态；读不到（没有监管者、没有权限）时返回 nil。探测的 ctx 已经超时，另起一个。
func (w *Watchdog) serviceStatus(ctx context.Context) *Service {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.timeout())
	defer cancel()
	svc, err := w.Service(ctx)
	if err != nil {
		return nil
	}
	return &svc
}

func (w *Watchdog) State() State {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.st
}
