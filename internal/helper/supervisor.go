package helper

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Process 是被监管的内核进程（测试里替换成假进程）。
type Process interface {
	Pid() int
	Signal(os.Signal) error
	Wait() error
}

// Supervisor 监管内核进程：意外退出时按退避重启，短时间内连续失败达到上限就放弃并通知（清除系统代理）。
type Supervisor struct {
	Launch      func() (Process, error)
	Backoff     func(failures int) time.Duration // 默认 1、2、4… 秒，最多 30 秒
	MaxFailures int                              // 默认 5
	StableAfter time.Duration                    // 运行超过这个时长再退出不算连续失败，默认 10 秒
	OnGiveUp    func(lastErr string)
	Now         func() time.Time

	mu       sync.Mutex
	want     bool
	proc     Process
	started  time.Time
	failures int
	restarts uint32
	lastErr  string
	gaveUp   bool
	timer    *time.Timer
}

func (s *Supervisor) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Supervisor) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.want, s.gaveUp, s.failures = true, false, 0
	if s.proc != nil {
		return nil
	}
	return s.launchLocked()
}

func (s *Supervisor) launchLocked() error {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	p, err := s.Launch()
	if err != nil {
		s.lastErr = err.Error()
		return fmt.Errorf("启动内核失败：%w", err)
	}
	s.proc, s.started = p, s.now()
	go s.watch(p)
	return nil
}

func (s *Supervisor) watch(p Process) {
	err := p.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != p {
		return
	}
	s.proc = nil
	if !s.want {
		return
	}
	s.lastErr = "内核意外退出"
	if err != nil {
		s.lastErr = "内核意外退出：" + err.Error()
	}
	stable := s.StableAfter
	if stable == 0 {
		stable = 10 * time.Second
	}
	if s.now().Sub(s.started) >= stable {
		s.failures = 0
	}
	s.failures++
	max := s.MaxFailures
	if max == 0 {
		max = 5
	}
	if s.failures >= max {
		s.gaveUp = true
		if s.OnGiveUp != nil {
			go s.OnGiveUp(s.lastErr)
		}
		return
	}
	s.restarts++
	s.timer = time.AfterFunc(s.backoff(s.failures), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.want && s.proc == nil && !s.gaveUp {
			s.launchLocked()
		}
	})
}

func (s *Supervisor) backoff(n int) time.Duration {
	if s.Backoff != nil {
		return s.Backoff(n)
	}
	d := time.Second << (n - 1)
	return min(d, 30*time.Second)
}

// Stop 停止内核并不再拉起：先 SIGTERM，5 秒内没退出就 SIGKILL。
func (s *Supervisor) Stop() {
	s.mu.Lock()
	s.want = false
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	p := s.proc
	s.proc = nil
	s.mu.Unlock()
	if p == nil {
		return
	}
	done := make(chan struct{})
	go func() { p.Wait(); close(done) }()
	p.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		p.Signal(syscall.SIGKILL)
		<-done
	}
}

func (s *Supervisor) Restart() error {
	s.Stop()
	return s.Start()
}

func (s *Supervisor) Wanted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.want
}

func (s *Supervisor) Status() KernelStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := KernelStatus{Restarts: s.restarts, LastErr: s.lastErr}
	switch {
	case s.proc != nil:
		st.ActiveState, st.PID = "active", s.proc.Pid()
	case s.gaveUp:
		st.ActiveState = "failed"
	case s.want:
		st.ActiveState = "activating"
	default:
		st.ActiveState = "inactive"
	}
	return st
}

// ExecLauncher 以 bin -d dir -f conf 启动内核，输出追加到 logPath。
func ExecLauncher(bin, dir, conf, logPath string) func() (Process, error) {
	return func() (Process, error) {
		log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(bin, "-d", dir, "-f", conf)
		cmd.Stdout, cmd.Stderr, cmd.Dir = log, log, dir
		if err := cmd.Start(); err != nil {
			log.Close()
			return nil, err
		}
		return &execProcess{cmd: cmd, log: log}, nil
	}
}

type execProcess struct {
	cmd  *exec.Cmd
	log  *os.File
	once sync.Once
	err  error
}

func (p *execProcess) Pid() int                 { return p.cmd.Process.Pid }
func (p *execProcess) Signal(s os.Signal) error { return p.cmd.Process.Signal(s) }
func (p *execProcess) Wait() error {
	p.once.Do(func() { p.err = p.cmd.Wait(); p.log.Close() })
	return p.err
}
