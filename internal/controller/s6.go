package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/atomicfile"
	"github.com/jinglu99/junction/internal/kernelupdate"
)

// S6 经 s6-svc / s6-svstat 控制 s6 监管的内核（docker 模式）。控制权限由容器启动时的 s6-svperms 只授予 junction 组，
// 范围是 kernel 和 kernel-update 两个服务。
type S6 struct {
	Dir       string        // s6 的服务目录，内含 kernel、kernel-update
	Poll      time.Duration // 等内核重启、等更新服务时查看状态的间隔，默认 500 毫秒
	StartWait time.Duration // 更新服务多久没接走请求就算没有启动，默认 30 秒
	run       func(ctx context.Context, name string, args ...string) ([]byte, error)
}

const (
	s6Kernel = "kernel"
	s6Update = "kernel-update"
	// 更新服务（root）从这里读这一次的实例名；目录属 junction，只有管理服务能写
	s6Request = "request/instance"
	// 内核的 finish 脚本记下被自动拉起的次数
	s6Restarts = "restarts"
)

func NewS6(dir string) *S6 {
	return &S6{Dir: dir, run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, name, args...).CombinedOutput()
	}}
}

func (s *S6) svc(ctx context.Context, action, flag, service string) error {
	out, err := s.run(ctx, "s6-svc", flag, filepath.Join(s.Dir, service))
	if err != nil {
		return fmt.Errorf("%s%s失败：%w：%s（用 docker logs 查看容器日志）", action, s6Name(service), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func s6Name(service string) string {
	if service == s6Update {
		return "更新服务 "
	}
	return "内核服务 "
}

type svstat struct {
	up, wantedUp     bool
	pid              int
	exitCode, signum int
}

func (s *S6) stat(ctx context.Context, service string) (svstat, error) {
	out, err := s.run(ctx, "s6-svstat", "-o", "up,wantedup,pid,exitcode,signum", filepath.Join(s.Dir, service))
	if err != nil {
		return svstat{}, fmt.Errorf("读不到%s的状态：%w：%s", s6Name(service), err, strings.TrimSpace(string(out)))
	}
	f := strings.Fields(string(out))
	if len(f) != 5 {
		return svstat{}, fmt.Errorf("看不懂 s6-svstat 的输出：%q", out)
	}
	st := svstat{up: f[0] == "true", wantedUp: f[1] == "true"}
	for i, p := range []*int{&st.pid, &st.exitCode, &st.signum} {
		if *p, err = strconv.Atoi(f[i+2]); err != nil {
			return svstat{}, fmt.Errorf("看不懂 s6-svstat 的输出：%q", out)
		}
	}
	return st, nil
}

// Status 把 s6 的状态对应到 systemd 的说法：s6 没有“失败”状态，内核上次异常退出、正在等待被拉起时记为 failed。
func (s *S6) Status(ctx context.Context) (Status, error) {
	st, err := s.stat(ctx, s6Kernel)
	if err != nil {
		return Status{}, err
	}
	out := Status{}
	b, _ := os.ReadFile(filepath.Join(s.Dir, s6Kernel, s6Restarts))
	if n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32); err == nil {
		out.Restarts = uint32(n)
	}
	switch {
	case st.up:
		out.ActiveState, out.SubState, out.MainPID = "active", "running", uint32(st.pid)
	case !st.wantedUp:
		out.ActiveState, out.SubState = "inactive", "dead"
	case st.exitCode > 0 || (st.signum > 0 && st.signum != 15):
		// SIGTERM 是重启时 s6 自己发的，不算异常
		out.ActiveState, out.SubState = "failed", "auto-restart"
	default:
		out.ActiveState, out.SubState = "activating", "auto-restart"
	}
	return out, nil
}

func (s *S6) Reload(ctx context.Context) error { return s.svc(ctx, "重载", "-h", s6Kernel) }

// Restart 在内核运行时重启它；内核没在运行（比如被停掉）时把它拉起来，与 systemd 的 restart 一致。
// 和 systemd 一样等新进程起来才返回：s6-svc 只是发信号，紧接着的健康检查可能还连到正在退出的旧进程。
func (s *S6) Restart(ctx context.Context) error {
	st, err := s.stat(ctx, s6Kernel)
	if err != nil {
		return err
	}
	action, flag := "启动", "-u"
	if st.up {
		action, flag = "重启", "-r"
	}
	if err := s.svc(ctx, action, flag, s6Kernel); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	t := time.NewTicker(s.poll())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待内核服务%s超时：用 docker logs 查看容器日志", action)
		case <-t.C:
		}
		now, err := s.stat(ctx, s6Kernel)
		if err != nil {
			return err
		}
		if now.up && (!st.up || now.pid != st.pid) {
			return nil
		}
	}
}

func (s *S6) poll() time.Duration {
	if s.Poll > 0 {
		return s.Poll
	}
	return 500 * time.Millisecond
}

// Update 把实例名写进请求文件，让更新服务（root，平时不运行）跑一次，等它退出。
// 更新服务一启动就取走请求文件；请求一直没被取走说明它没有启动。
func (s *S6) Update(ctx context.Context, instance string) error {
	if _, err := kernelupdate.Parse(instance); err != nil {
		return err
	}
	req := filepath.Join(s.Dir, s6Update, s6Request)
	if err := atomicfile.WriteFile(req, []byte(instance+"\n"), 0o600); err != nil {
		return fmt.Errorf("写更新请求失败：%w", err)
	}
	abort := func() {
		dctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.svc(dctx, "停止", "-d", s6Update)
		_ = os.Remove(req)
	}
	if err := s.svc(ctx, "启动", "-o", s6Update); err != nil {
		_ = os.Remove(req)
		return err
	}
	poll, startWait := s.poll(), s.StartWait
	if startWait <= 0 {
		startWait = 30 * time.Second
	}
	started := time.Now()
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			abort()
			return fmt.Errorf("等待更新服务超时：%w", ctx.Err())
		case <-t.C:
		}
		_, err := os.Stat(req)
		pending := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读更新请求失败：%w", err)
		}
		if pending {
			if time.Since(started) > startWait {
				abort()
				return errors.New("更新服务没有启动：请用 docker logs 查看容器日志")
			}
			continue
		}
		st, err := s.stat(ctx, s6Update)
		if err != nil {
			return err
		}
		if st.up {
			continue
		}
		if st.exitCode != 0 {
			return fmt.Errorf("更新服务异常退出（退出码 %d，信号 %d）：请用 docker logs 查看容器日志", st.exitCode, st.signum)
		}
		return nil
	}
}
