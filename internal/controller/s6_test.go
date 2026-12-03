package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS6 模拟 s6-svc / s6-svstat：记下每次调用，状态按服务名给出。
type fakeS6 struct {
	mu    sync.Mutex
	calls []string
	stat  map[string]string // 服务名 → s6-svstat 的输出
	fail  map[string]error  // "s6-svc -r" 这样的命令 → 错误
	onSvc func(flag, service string)
}

func (f *fakeS6) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	service := filepath.Base(args[len(args)-1])
	call := name + " " + strings.Join(args[:len(args)-1], " ") + " " + service
	f.calls = append(f.calls, call)
	out, err := f.stat[service], f.fail[name+" "+args[0]]
	hook := f.onSvc
	f.mu.Unlock()
	if err != nil {
		return []byte("s6-svc: fatal: unable to control"), err
	}
	if name == "s6-svc" {
		if hook != nil {
			hook(args[0], service)
		}
		return nil, nil
	}
	return []byte(out + "\n"), nil
}

func (f *fakeS6) set(service, stat string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stat[service] = stat
}

func (f *fakeS6) svcCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "s6-svc ") {
			out = append(out, c)
		}
	}
	return out
}

func newFakeS6(t *testing.T) (*S6, *fakeS6) {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{s6Kernel, filepath.Join(s6Update, "request")} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeS6{stat: map[string]string{}, fail: map[string]error{}}
	return &S6{Dir: dir, Poll: 5 * time.Millisecond, StartWait: 200 * time.Millisecond, run: f.run}, f
}

func TestS6Status(t *testing.T) {
	tests := []struct {
		name, stat, restarts string
		want                 Status
	}{
		{"运行中", "true true 42 -1 -1", "", Status{ActiveState: "active", SubState: "running", MainPID: 42}},
		{"运行中且被拉起过", "true true 42 -1 -1", "3\n", Status{ActiveState: "active", SubState: "running", MainPID: 42, Restarts: 3}},
		{"被停掉", "false false -1 -1 15", "", Status{ActiveState: "inactive", SubState: "dead"}},
		{"异常退出、等待拉起", "false true -1 1 -1", "5", Status{ActiveState: "failed", SubState: "auto-restart", Restarts: 5}},
		{"被信号杀死、等待拉起", "false true -1 -1 9", "", Status{ActiveState: "failed", SubState: "auto-restart"}},
		{"重启中（SIGTERM）", "false true -1 -1 15", "", Status{ActiveState: "activating", SubState: "auto-restart"}},
		{"正常退出、等待拉起", "false true -1 0 -1", "", Status{ActiveState: "activating", SubState: "auto-restart"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, f := newFakeS6(t)
			f.set(s6Kernel, tt.stat)
			if tt.restarts != "" {
				if err := os.WriteFile(filepath.Join(s.Dir, s6Kernel, s6Restarts), []byte(tt.restarts), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Status() = %+v，期望 %+v", got, tt.want)
			}
		})
	}
}

func TestS6StatusErrors(t *testing.T) {
	s, f := newFakeS6(t)
	f.set(s6Kernel, "true true")
	if _, err := s.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "看不懂") {
		t.Errorf("字段数不对：err = %v", err)
	}
	f.set(s6Kernel, "true true x -1 -1")
	if _, err := s.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "看不懂") {
		t.Errorf("pid 不是数字：err = %v", err)
	}
	f.fail["s6-svstat -o"] = errors.New("exit status 1")
	if _, err := s.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "读不到内核服务") {
		t.Errorf("s6-svstat 失败：err = %v", err)
	}
}

func TestS6ReloadRestart(t *testing.T) {
	s, f := newFakeS6(t)
	f.set(s6Kernel, "true true 42 -1 -1")
	// s6-svc 只是发信号：过一会儿才出现新进程
	f.onSvc = func(flag, _ string) {
		if flag != "-r" && flag != "-u" {
			return
		}
		go func() {
			if flag == "-r" {
				f.set(s6Kernel, "false true -1 0 -1")
			}
			time.Sleep(20 * time.Millisecond)
			f.set(s6Kernel, "true true 43 -1 -1")
		}()
	}
	ctx := context.Background()
	if err := s.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Status(ctx); st.MainPID != 43 {
		t.Errorf("Restart 应等到新进程起来才返回：%+v", st)
	}
	// 内核没在运行时把它拉起来
	f.set(s6Kernel, "false false -1 -1 15")
	if err := s.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"s6-svc -h kernel", "s6-svc -r kernel", "s6-svc -u kernel"}
	if got := f.svcCalls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("调用 = %q，期望 %q", got, want)
	}

	// 新进程一直没起来：超时
	f.onSvc = nil
	f.set(s6Kernel, "true true 43 -1 -1")
	tctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := s.Restart(tctx); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Errorf("重启没完成：err = %v", err)
	}

	f.fail["s6-svc -h"] = errors.New("exit status 111")
	if err := s.Reload(ctx); err == nil || !strings.Contains(err.Error(), "重载内核服务") || !strings.Contains(err.Error(), "unable to control") {
		t.Errorf("s6-svc 失败：err = %v", err)
	}
}

func TestS6Update(t *testing.T) {
	ctx := context.Background()
	const inst = "mihomo-v1.19.35-direct"

	t.Run("写请求、启动一次、等它退出", func(t *testing.T) {
		s, f := newFakeS6(t)
		req := filepath.Join(s.Dir, s6Update, s6Request)
		f.set(s6Update, "false false -1 0 -1")
		f.onSvc = func(flag, service string) {
			if flag != "-o" {
				return
			}
			b, _ := os.ReadFile(req)
			if string(b) != inst+"\n" {
				t.Errorf("请求文件内容 = %q", b)
			}
			// 更新服务启动：取走请求、运行一会儿、正常退出
			go func() {
				f.set(s6Update, "true false 99 -1 -1")
				os.Remove(req)
				time.Sleep(30 * time.Millisecond)
				f.set(s6Update, "false false -1 0 -1")
			}()
		}
		if err := s.Update(ctx, inst); err != nil {
			t.Fatal(err)
		}
		if got := f.svcCalls(); len(got) != 1 || got[0] != "s6-svc -o kernel-update" {
			t.Errorf("调用 = %q", got)
		}
	})

	t.Run("更新服务失败退出", func(t *testing.T) {
		s, f := newFakeS6(t)
		req := filepath.Join(s.Dir, s6Update, s6Request)
		f.onSvc = func(flag, _ string) {
			if flag == "-o" {
				os.Remove(req)
				f.set(s6Update, "false false -1 1 -1")
			}
		}
		if err := s.Update(ctx, inst); err == nil || !strings.Contains(err.Error(), "退出码 1") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("请求一直没被取走：停掉服务、删掉请求", func(t *testing.T) {
		s, f := newFakeS6(t)
		err := s.Update(ctx, inst)
		if err == nil || !strings.Contains(err.Error(), "没有启动") {
			t.Errorf("err = %v", err)
		}
		if _, err := os.Stat(filepath.Join(s.Dir, s6Update, s6Request)); !os.IsNotExist(err) {
			t.Errorf("请求文件没有删掉：%v", err)
		}
		if got := f.svcCalls(); strings.Join(got, "|") != "s6-svc -o kernel-update|s6-svc -d kernel-update" {
			t.Errorf("调用 = %q", got)
		}
	})

	t.Run("超时：停掉服务", func(t *testing.T) {
		s, f := newFakeS6(t)
		req := filepath.Join(s.Dir, s6Update, s6Request)
		f.onSvc = func(flag, _ string) {
			if flag == "-o" {
				os.Remove(req)
				f.set(s6Update, "true false 99 -1 -1")
			}
		}
		tctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		if err := s.Update(tctx, inst); err == nil || !strings.Contains(err.Error(), "超时") {
			t.Errorf("err = %v", err)
		}
		if got := f.svcCalls(); len(got) != 2 || got[1] != "s6-svc -d kernel-update" {
			t.Errorf("调用 = %q", got)
		}
	})

	t.Run("启动失败时删掉请求", func(t *testing.T) {
		s, f := newFakeS6(t)
		f.fail["s6-svc -o"] = errors.New("exit status 102")
		if err := s.Update(ctx, inst); err == nil || !strings.Contains(err.Error(), "启动更新服务") {
			t.Errorf("err = %v", err)
		}
		if _, err := os.Stat(filepath.Join(s.Dir, s6Update, s6Request)); !os.IsNotExist(err) {
			t.Errorf("请求文件没有删掉：%v", err)
		}
	})

	t.Run("实例名不合法时什么都不做", func(t *testing.T) {
		s, f := newFakeS6(t)
		if err := s.Update(ctx, "mihomo-../../x"); err == nil {
			t.Error("期望出错")
		}
		if len(f.svcCalls()) != 0 {
			t.Errorf("不应调用 s6-svc：%q", f.svcCalls())
		}
	})
}
