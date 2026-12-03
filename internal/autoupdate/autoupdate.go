// Package autoupdate 是内核的自动更新：每天检查一次最新稳定版（页面据此提醒），
// 开启自动更新后在空闲时段（时间窗口内且活动连接少）更新过去。更新本身走与手动更新相同的编排。
package autoupdate

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Policy 是更新策略，存在设置里。
type Policy struct {
	Notify         bool   `json:"notify"`         // 有新稳定版时提醒
	Auto           bool   `json:"auto"`           // 在空闲时段自动更新到最新稳定版
	WindowStart    string `json:"windowStart"`    // 空闲时段的开始（服务器时间 HH:MM，含）
	WindowEnd      string `json:"windowEnd"`      // 结束（不含）；早于开始表示跨午夜
	MaxConnections int    `json:"maxConnections"` // 活动连接数低于它才算空闲
	ViaProxy       bool   `json:"viaProxy"`       // 只经内核的代理端口下载（手动更新也用）
}

func DefaultPolicy() Policy {
	return Policy{Notify: true, WindowStart: "03:00", WindowEnd: "06:00", MaxConnections: 20}
}

func parseClock(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// Validate 检查策略，错误信息给页面看。
func (p Policy) Validate() error {
	start, ok1 := parseClock(p.WindowStart)
	end, ok2 := parseClock(p.WindowEnd)
	switch {
	case !ok1 || !ok2:
		return errors.New("空闲时段的时间格式应为 HH:MM，例如 03:00")
	case start == end:
		return errors.New("空闲时段的开始和结束不能相同")
	case p.MaxConnections < 1 || p.MaxConnections > 100000:
		return errors.New("连接数阈值应在 1–100000 之间")
	}
	return nil
}

// InWindow 判断 t（服务器本地时间）是否在空闲时段里。
func (p Policy) InWindow(t time.Time) bool {
	start, _ := parseClock(p.WindowStart)
	end, _ := parseClock(p.WindowEnd)
	m := t.Hour()*60 + t.Minute()
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end
}

// Status 是调度的现状，页面上显示。
type Status struct {
	CheckedAt  int64  `json:"checkedAt,omitempty"`  // 最近一次检查的时间（毫秒）
	Latest     string `json:"latest,omitempty"`     // 比正在用的新的最新稳定版；没有新版本时为空
	CheckError string `json:"checkError,omitempty"` // 最近一次检查失败的原因
	Waiting    string `json:"waiting,omitempty"`    // 开了自动更新、有新版本，但还没更新的原因
}

// 检查的间隔：正常每天一次，失败一小时后重试。
const (
	checkEvery = 24 * time.Hour
	retryEvery = time.Hour
)

// Scheduler 按策略检查和执行自动更新。所有外部能力都由调用方注入。
type Scheduler struct {
	Policy func(ctx context.Context) (Policy, error)
	// Latest 向官方取最新的、比正在用的新的稳定版（能装到这台机器上的）；没有时返回空。
	Latest func(ctx context.Context) (string, error)
	// Connections 是内核当前的活动连接数；内核没有响应时返回错误。
	Connections func(ctx context.Context) (int, error)
	// Failed 判断自动更新到这个版本是不是没成功过（查更新历史）。
	Failed func(ctx context.Context, tag string) (bool, error)
	// Update 执行一次自动更新（结果由它写进更新历史）；已经有一次更新在跑时返回错误。
	Update func(ctx context.Context, tag string, viaProxy bool) error
	Now    func() time.Time

	tick   sync.Mutex // 同一时间只跑一轮
	mu     sync.Mutex
	status Status
	next   time.Time // 下一次该检查的时间
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Scheduler) setWaiting(w string) {
	s.mu.Lock()
	s.status.Waiting = w
	s.mu.Unlock()
}

// Start 立即跑一轮，之后每隔 every 跑一轮，直到 ctx 结束。
func (s *Scheduler) Start(ctx context.Context, every time.Duration) {
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			s.Tick(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// Kick 在后台立即跑一轮（保存策略后用），不等它结束。
func (s *Scheduler) Kick(ctx context.Context) {
	go s.Tick(context.WithoutCancel(ctx))
}

// Recheck 让下一轮重新检查（例如手动更新过之后，原来的“新版本”可能已经不新了）。
func (s *Scheduler) Recheck() {
	s.mu.Lock()
	s.next = time.Time{}
	s.mu.Unlock()
}

// Tick 跑一轮：该检查时检查，满足条件时自动更新。上一轮还没结束时什么都不做。
func (s *Scheduler) Tick(ctx context.Context) {
	if !s.tick.TryLock() {
		return
	}
	defer s.tick.Unlock()
	p, err := s.Policy(ctx)
	if err != nil {
		s.setWaiting("读不到更新策略：" + err.Error())
		return
	}
	if !p.Notify && !p.Auto {
		s.setWaiting("")
		return
	}
	now := s.now()
	s.mu.Lock()
	due := !now.Before(s.next)
	s.mu.Unlock()
	if due {
		s.check(ctx, now)
	}
	latest := s.Status().Latest
	if !p.Auto || latest == "" {
		s.setWaiting("")
		return
	}
	if s.failedBefore(ctx, latest) {
		return
	}
	if !p.InWindow(now) {
		s.setWaiting(fmt.Sprintf("等空闲时段 %s–%s 再更新到 %s", p.WindowStart, p.WindowEnd, latest))
		return
	}
	n, err := s.Connections(ctx)
	switch {
	case err != nil:
		s.setWaiting("内核没有响应，暂不自动更新")
		return
	case n >= p.MaxConnections:
		s.setWaiting(fmt.Sprintf("当前有 %d 个活动连接（阈值 %d），等连接少的时候再更新到 %s", n, p.MaxConnections, latest))
		return
	}
	s.setWaiting(fmt.Sprintf("正在自动更新到 %s", latest))
	if err := s.Update(ctx, latest, p.ViaProxy); err != nil {
		s.setWaiting(fmt.Sprintf("这次没能开始自动更新到 %s：%v", latest, err))
		return
	}
	s.setWaiting("")
	// 更新过（无论成败）就重新检查：成功了“最新版”就不新了，失败了由更新历史拦住不再重试
	s.check(ctx, s.now())
	if latest := s.Status().Latest; latest != "" {
		s.failedBefore(ctx, latest)
	}
}

// failedBefore 判断自动更新到 tag 是不是没成功过，是的话记下原因。
func (s *Scheduler) failedBefore(ctx context.Context, tag string) bool {
	failed, err := s.Failed(ctx, tag)
	switch {
	case err != nil:
		s.setWaiting("读不到更新历史：" + err.Error())
	case failed:
		s.setWaiting(fmt.Sprintf("自动更新到 %s 没有成功过，不再自动重试；可以在下面手动更新", tag))
	}
	return err != nil || failed
}

func (s *Scheduler) check(ctx context.Context, now time.Time) {
	latest, err := s.Latest(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.CheckedAt = now.UnixMilli()
	if err != nil {
		s.status.CheckError, s.next = err.Error(), now.Add(retryEvery)
		return
	}
	s.status.Latest, s.status.CheckError, s.next = latest, "", now.Add(checkEvery)
}
