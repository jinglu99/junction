package watchdog

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// RestartPolicy 是“无响应时自动重启内核”的策略（决策 D42），存在设置里。
type RestartPolicy struct {
	Enabled            bool `json:"enabled"`
	AfterSeconds       int  `json:"afterSeconds"`       // 判定为没有响应后再等多久才重启
	MinIntervalMinutes int  `json:"minIntervalMinutes"` // 两次自动重启的最短间隔，间隔内只告警
}

func DefaultRestartPolicy() RestartPolicy {
	return RestartPolicy{AfterSeconds: 60, MinIntervalMinutes: 10}
}

func (p RestartPolicy) Validate() error {
	switch {
	case p.AfterSeconds < 15 || p.AfterSeconds > 1800:
		return errors.New("无响应多久后重启应在 15 秒～30 分钟之间")
	case p.MinIntervalMinutes < 1 || p.MinIntervalMinutes > 1440:
		return errors.New("两次自动重启的最短间隔应在 1 分钟～24 小时之间")
	}
	return nil
}

// RestartRecord 是最近一次自动重启。
type RestartRecord struct {
	At      int64  `json:"at"`     // 毫秒时间戳
	DownMS  int64  `json:"downMs"` // 重启前已经无响应多久
	OK      bool   `json:"ok"`     // 重启命令是否成功（之后能否恢复看看门狗的状态）
	Message string `json:"message,omitempty"`
}

// AutoRestart 按策略在内核“进程在运行但不响应”时自动重启它。
type AutoRestart struct {
	Policy  func(ctx context.Context) (RestartPolicy, error)
	Restart func(ctx context.Context) error
	// Acquire 占住“控制内核”的权利；别的操作（如内核更新）正在进行时返回 false。成功时重启结束后调用 done 释放。
	Acquire func() (done func(), ok bool)
	Now     func() time.Time
	// OnRestart 在每次自动重启之后调用（写日志）。
	OnRestart func(st State, rec RestartRecord)

	mu   sync.Mutex
	last *RestartRecord
}

func (a *AutoRestart) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *AutoRestart) Last() *RestartRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.last == nil {
		return nil
	}
	r := *a.last
	return &r
}

// Consider 看一眼看门狗的结论，该重启就重启（同步执行，返回时重启命令已经结束）。返回是否重启了。
func (a *AutoRestart) Consider(ctx context.Context, st State) bool {
	if st.Running || st.Service == nil {
		return false
	}
	// 只管“进程在运行但不响应”；正在启动（含重载中）、已经失败交给监管者
	if st.Service.ActiveState != "active" {
		return false
	}
	p, err := a.Policy(ctx)
	if err != nil || !p.Enabled {
		return false
	}
	now := a.now()
	down := now.Sub(time.UnixMilli(st.Since))
	if down < time.Duration(p.AfterSeconds)*time.Second {
		return false
	}
	a.mu.Lock()
	recent := a.last != nil && now.Sub(time.UnixMilli(a.last.At)) < time.Duration(p.MinIntervalMinutes)*time.Minute
	a.mu.Unlock()
	if recent {
		return false
	}
	done, ok := a.Acquire()
	if !ok {
		return false
	}
	defer done()
	rctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	rec := RestartRecord{At: now.UnixMilli(), DownMS: down.Milliseconds(), OK: true}
	if err := a.Restart(rctx); err != nil {
		rec.OK, rec.Message = false, fmt.Sprintf("重启失败：%v", err)
	}
	a.mu.Lock()
	a.last = &rec
	a.mu.Unlock()
	if a.OnRestart != nil {
		a.OnRestart(st, rec)
	}
	return true
}
