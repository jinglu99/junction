package helper

import (
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

type fakeProc struct {
	pid  int
	exit chan error
	once sync.Once
	sigs []os.Signal
	mu   sync.Mutex
}

func newFakeProc(pid int) *fakeProc { return &fakeProc{pid: pid, exit: make(chan error, 1)} }
func (p *fakeProc) Pid() int        { return p.pid }
func (p *fakeProc) Signal(s os.Signal) error {
	p.mu.Lock()
	p.sigs = append(p.sigs, s)
	p.mu.Unlock()
	p.die(nil)
	return nil
}
func (p *fakeProc) die(err error) { p.once.Do(func() { p.exit <- err; close(p.exit) }) }
func (p *fakeProc) Wait() error {
	err := <-p.exit
	return err
}

type fakeLauncher struct {
	mu    sync.Mutex
	procs []*fakeProc
	fail  error
}

func (l *fakeLauncher) launch() (Process, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail != nil {
		return nil, l.fail
	}
	p := newFakeProc(100 + len(l.procs))
	l.procs = append(l.procs, p)
	return p, nil
}

func (l *fakeLauncher) last() *fakeProc {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.procs[len(l.procs)-1]
}

func (l *fakeLauncher) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.procs)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待超时")
}

func TestSupervisorStartStop(t *testing.T) {
	l := &fakeLauncher{}
	s := &Supervisor{Launch: l.launch}
	if st := s.Status(); st.ActiveState != "inactive" {
		t.Fatalf("初始状态 %q", st.ActiveState)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil || l.count() != 1 {
		t.Fatalf("重复启动不应再拉起：%d %v", l.count(), err)
	}
	if st := s.Status(); st.ActiveState != "active" || st.PID != 100 {
		t.Fatalf("运行中状态 %+v", st)
	}
	s.Stop()
	if st := s.Status(); st.ActiveState != "inactive" || !s.WantedIs(false) {
		t.Fatalf("停止后状态 %+v", st)
	}
	if len(l.last().sigs) == 0 {
		t.Fatal("应发送 SIGTERM")
	}
}

func (s *Supervisor) WantedIs(v bool) bool { return s.Wanted() == v }

func TestSupervisorRestartsCrashed(t *testing.T) {
	l := &fakeLauncher{}
	s := &Supervisor{Launch: l.launch, Backoff: func(int) time.Duration { return time.Millisecond }}
	s.Start()
	l.last().die(errors.New("exit status 1"))
	waitFor(t, func() bool { return l.count() == 2 && s.Status().ActiveState == "active" })
	if st := s.Status(); st.Restarts != 1 || st.LastErr == "" {
		t.Fatalf("重启次数与原因 %+v", st)
	}
}

func TestSupervisorGivesUp(t *testing.T) {
	l := &fakeLauncher{}
	gave := make(chan string, 1)
	s := &Supervisor{Launch: l.launch, MaxFailures: 3, Backoff: func(int) time.Duration { return time.Millisecond },
		OnGiveUp: func(e string) { gave <- e }}
	s.Start()
	for i := 1; i <= 3; i++ {
		waitFor(t, func() bool { return l.count() == i })
		l.last().die(errors.New("bad config"))
	}
	select {
	case e := <-gave:
		if e == "" {
			t.Fatal("放弃时应给出原因")
		}
	case <-time.After(time.Second):
		t.Fatal("连续失败后应放弃")
	}
	if st := s.Status(); st.ActiveState != "failed" {
		t.Fatalf("放弃后状态 %q", st.ActiveState)
	}
	if err := s.Start(); err != nil || s.Status().ActiveState != "active" {
		t.Fatal("放弃后再次 Start 应重新拉起")
	}
}

func TestSupervisorStableRunResetsFailures(t *testing.T) {
	l := &fakeLauncher{}
	now := time.Unix(0, 0)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	gave := false
	s := &Supervisor{Launch: l.launch, MaxFailures: 2, Now: clock, Backoff: func(int) time.Duration { return time.Millisecond },
		OnGiveUp: func(string) { gave = true }}
	s.Start()
	for i := 1; i <= 4; i++ {
		waitFor(t, func() bool { return l.count() == i })
		advance(time.Minute)
		l.last().die(nil)
	}
	waitFor(t, func() bool { return l.count() == 5 })
	if gave {
		t.Fatal("每次都稳定运行过，不应放弃")
	}
}

func TestSupervisorLaunchError(t *testing.T) {
	s := &Supervisor{Launch: (&fakeLauncher{fail: errors.New("no such file")}).launch}
	if err := s.Start(); err == nil {
		t.Fatal("启动失败应返回错误")
	}
	if st := s.Status(); st.ActiveState != "activating" || st.LastErr == "" {
		t.Fatalf("启动失败后的状态 %+v", st)
	}
}

func TestSupervisorStopDuringBackoff(t *testing.T) {
	l := &fakeLauncher{}
	s := &Supervisor{Launch: l.launch, Backoff: func(int) time.Duration { return 50 * time.Millisecond }}
	s.Start()
	l.last().die(errors.New("crash"))
	waitFor(t, func() bool { return s.Status().ActiveState == "activating" })
	s.Stop()
	time.Sleep(100 * time.Millisecond)
	if l.count() != 1 {
		t.Fatal("停止后不应再拉起")
	}
}

func TestDefaultBackoff(t *testing.T) {
	s := &Supervisor{}
	for n, want := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 10: 30 * time.Second} {
		if got := s.backoff(n); got != want {
			t.Errorf("backoff(%d) = %v，期望 %v", n, got, want)
		}
	}
}
