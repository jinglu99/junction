package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/controller"
	"github.com/jinglu99/junction/internal/dialer"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/kernelupdate"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/watchdog"
)

// updateController 假装监管者和更新服务：更新服务写报告并切换 current，重启后“内核”跑 current 指向的版本。
type updateController struct {
	mu        sync.Mutex
	root      string
	reportDir string
	calls     []string
	fail      map[string]kernelupdate.Result // 某个实例的失败结果
	running   string                         // 重启后内核报的版本；stuck 不为空时一直报它
	stuck     string
}

func (c *updateController) Status(context.Context) (controller.Status, error) {
	return controller.Status{}, nil
}
func (c *updateController) Reload(context.Context) error { return nil }

func (c *updateController) Update(_ context.Context, instance string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "update "+instance)
	req, err := kernelupdate.Parse(instance)
	if err != nil {
		return err
	}
	res, failed := c.fail[instance]
	if !failed {
		res = kernelupdate.Result{OK: true, Version: kernels.DirVersion(req.Kernel, req.Tag)}
		dir := filepath.Join(c.root, kernels.DirName(req.Kernel))
		os.MkdirAll(filepath.Join(dir, res.Version), 0o755)
		os.WriteFile(filepath.Join(dir, res.Version, kernels.Binary(req.Kernel)), []byte("bin"), 0o755)
		os.Remove(filepath.Join(dir, "current"))
		os.Symlink(res.Version, filepath.Join(dir, "current"))
	}
	res.FinishedAt = time.Now().UnixMilli()
	kernelupdate.WriteReport(c.reportDir, instance, res)
	if !res.OK {
		return errors.New("单元以失败结束")
	}
	return nil
}

func (c *updateController) Restart(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "restart")
	c.running = kernels.Dir{Root: c.root}.Current("mihomo")
	if c.stuck != "" {
		c.running = c.stuck
	}
	return nil
}

func (c *updateController) version(context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running, nil
}

// updateEnv 在 versionsEnv 的基础上接好更新：假的监管者、报告目录、内核版本和一个能连上的“代理端口”。
func updateEnv(t *testing.T) (*env, *updateController) {
	t.Helper()
	return updateEnvWith(t, nil)
}

// updateEnvWith 同 updateEnv，gh 是假 GitHub 的应答；看门狗读的是假内核此刻报的版本。
func updateEnvWith(t *testing.T, gh func(path string) (int, string)) (*env, *updateController) {
	t.Helper()
	e, _ := versionsEnv(t, gh)
	ctl := &updateController{root: e.api.Kernels.Root, reportDir: t.TempDir(), running: "v1.19.34", fail: map[string]kernelupdate.Result{}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	e.api.Controller, e.api.ReportDir, e.api.Dialer = ctl, ctl.reportDir, dialer.Direct()
	e.api.KernelVersion = ctl.version
	e.api.Watchdog = watchdog.New(ctl.version)
	e.api.Watchdog.Check(context.Background())
	e.api.MixedPort = func(context.Context) (int, error) { return port, nil }
	e.api.HealthTimeout = 500 * time.Millisecond
	return e, ctl
}

func (e *env) updateSSE(path, body string) (int, []sseEvent, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(body))
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		var b []byte
		b, _ = json.Marshal(errCodeFrom(resp))
		return resp.StatusCode, nil, b
	}
	_, evs := readSSE(resp.Body)
	return resp.StatusCode, evs, nil
}

func errCodeFrom(resp *http.Response) apiError {
	var a apiError
	json.NewDecoder(resp.Body).Decode(&a)
	return a
}

func outcomeOf(t *testing.T, evs []sseEvent) (kernelupdate.Outcome, []string) {
	t.Helper()
	if len(evs) == 0 || evs[len(evs)-1].name != "result" {
		t.Fatalf("最后一条应是 result：%v", evs)
	}
	var out kernelupdate.Outcome
	json.Unmarshal([]byte(evs[len(evs)-1].data), &out)
	var steps []string
	for _, ev := range evs[:len(evs)-1] {
		var s kernelupdate.Event
		json.Unmarshal([]byte(ev.data), &s)
		name := s.Step
		switch {
		case s.Failed:
			name += "✗"
		case s.Done:
			name += "✓"
		}
		steps = append(steps, name)
	}
	return out, steps
}

func TestKernelUpdateAPI(t *testing.T) {
	e, ctl := updateEnv(t)
	code, evs, _ := e.updateSSE("/api/kernel/update", `{"version":"v1.19.35"}`)
	if code != 200 {
		t.Fatalf("状态码 = %d", code)
	}
	out, steps := outcomeOf(t, evs)
	if !out.OK || out.Result != store.UpdateUpdated || out.From != "v1.19.34" || out.To != "v1.19.35" {
		t.Errorf("结果 = %+v", out)
	}
	if want := []string{"update", "update✓", "restart", "restart✓", "health", "health✓"}; !reflect.DeepEqual(steps, want) {
		t.Errorf("步骤 = %v，期望 %v", steps, want)
	}
	if want := []string{"update mihomo-v1.19.35-direct", "restart"}; !reflect.DeepEqual(ctl.calls, want) {
		t.Errorf("调用 = %v", ctl.calls)
	}
	// 看门狗立即重新探测过：页面上马上看到新版本
	if got := e.api.Kernels.Current("mihomo"); got != "v1.19.35" {
		t.Errorf("current = %s", got)
	}

	// 切回已安装的版本：不下载，不管有没有要求经代理
	code, evs, _ = e.updateSSE("/api/kernel/rollback", `{"version":"v1.19.33","viaProxy":true}`)
	if out, _ := outcomeOf(t, evs); code != 200 || !out.OK || out.From != "v1.19.35" || out.To != "v1.19.33" {
		t.Errorf("切回：%d %+v", code, out)
	}
	if got := ctl.calls[len(ctl.calls)-2]; got != "update mihomo-v1.19.33-direct" {
		t.Errorf("切回的调用 = %s", got)
	}

	// 更新历史：新的在前
	code, b := e.do("GET", "/api/kernel/update-history", nil)
	var list []store.KernelUpdate
	json.Unmarshal(b, &list)
	if code != 200 || len(list) != 2 || list[0].To != "v1.19.33" || list[1].To != "v1.19.35" || list[1].Result != store.UpdateUpdated {
		t.Errorf("历史：%d %s", code, b)
	}
}

func TestKernelUpdateRollsBack(t *testing.T) {
	// 新版本起来后报的还是旧版本号：不用等到超时，立即切回
	e, ctl := updateEnv(t)
	ctl.stuck = "v1.19.34"
	e.api.HealthTimeout = time.Minute
	start := time.Now()
	_, evs, _ := e.updateSSE("/api/kernel/update", `{"version":"v1.19.35","viaProxy":true}`)
	out, steps := outcomeOf(t, evs)
	if out.OK || !out.RolledBack || out.Result != store.UpdateRolledBack || !strings.Contains(out.Message, "内核报的版本是 v1.19.34，不是 v1.19.35") {
		t.Errorf("结果 = %+v", out)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("版本不对时不应等到超时：用了 %s", time.Since(start))
	}
	if want := []string{"update", "update✓", "restart", "restart✓", "health", "health✗", "rollback", "restart", "restart✓", "health", "health✓", "rollback✓"}; !reflect.DeepEqual(steps, want) {
		t.Errorf("步骤 = %v", steps)
	}
	if want := []string{"update mihomo-v1.19.35-proxy", "restart", "update mihomo-v1.19.34-direct", "restart"}; !reflect.DeepEqual(ctl.calls, want) {
		t.Errorf("调用 = %v", ctl.calls)
	}
	if got := e.api.Kernels.Current("mihomo"); got != "v1.19.34" {
		t.Errorf("current = %s", got)
	}
}

func TestKernelUpdateServiceFailure(t *testing.T) {
	e, ctl := updateEnv(t)
	ctl.fail["mihomo-v1.19.35-direct"] = kernelupdate.Result{Step: "download", Message: "sha256 不一致：期望 a，实际 b"}
	_, evs, _ := e.updateSSE("/api/kernel/update", `{"version":"v1.19.35"}`)
	out, steps := outcomeOf(t, evs)
	if out.OK || out.Result != store.UpdateFailed || out.Step != "download" || out.Message != "sha256 不一致：期望 a，实际 b" {
		t.Errorf("结果 = %+v", out)
	}
	if !reflect.DeepEqual(steps, []string{"update"}) || len(ctl.calls) != 1 {
		t.Errorf("步骤 = %v，调用 = %v", steps, ctl.calls)
	}
}

func TestKernelUpdateInstallOnly(t *testing.T) {
	// sing-box 没在运行：只安装，不重启
	e, ctl := updateEnv(t)
	_, evs, _ := e.updateSSE("/api/kernel/update", `{"kernel":"singbox","version":"v1.14.8"}`)
	out, _ := outcomeOf(t, evs)
	if !out.OK || out.Result != store.UpdateInstalled || out.To != "1.14.8" {
		t.Errorf("结果 = %+v", out)
	}
	if !reflect.DeepEqual(ctl.calls, []string{"update singbox-v1.14.8-direct"}) {
		t.Errorf("调用 = %v", ctl.calls)
	}
}

func TestKernelUpdateRejects(t *testing.T) {
	e, _ := updateEnv(t)
	for _, c := range []struct {
		path, body string
		code       int
		want       string
	}{
		{"/api/kernel/update", `{"version":"v1.19.35; rm -rf /"}`, 400, "版本号不合法"},
		{"/api/kernel/update", `{"kernel":"xray","version":"v1.0.0"}`, 400, "版本号不合法"},
		{"/api/kernel/update", `{"version":""}`, 400, "版本号不合法"},
		{"/api/kernel/update", `not json`, 400, "不是合法的 JSON"},
		{"/api/kernel/update", `{"version":"v1.19.34"}`, 422, "已经在用 v1.19.34"},
		{"/api/kernel/rollback", `{"version":"v1.19.30"}`, 422, "v1.19.30 没有安装"},
		{"/api/kernel/rollback", `{"kernel":"singbox","version":"1.14.6"}`, 422, "1.14.6 没有安装"},
	} {
		code, _, b := e.updateSSE(c.path, c.body)
		var a apiError
		json.Unmarshal(b, &a)
		if code != c.code || !strings.Contains(a.Message, c.want) {
			t.Errorf("%s %s：%d %+v，期望 %d %q", c.path, c.body, code, a, c.code, c.want)
		}
	}

	// 已经有一次更新在跑
	e.api.updating.Lock()
	code, _, b := e.updateSSE("/api/kernel/update", `{"version":"v1.19.35"}`)
	e.api.updating.Unlock()
	if code != http.StatusLocked || !strings.Contains(string(b), "正在更新内核") {
		t.Errorf("并发：%d %s", code, b)
	}

	// 没有监管者
	e.api.Controller = nil
	code, _, b = e.updateSSE("/api/kernel/update", `{"version":"v1.19.35"}`)
	if code != 422 || !strings.Contains(string(b), "不能在线更新内核") {
		t.Errorf("没有监管者：%d %s", code, b)
	}
}

func TestKernelHealth(t *testing.T) {
	open, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	openPort := open.Addr().(*net.TCPAddr).Port
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	closedPort := closed.Addr().(*net.TCPAddr).Port
	closed.Close()

	version := func(v string, err error) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return v, err }
	}
	port := func(p int, err error) func(context.Context) (int, error) {
		return func(context.Context) (int, error) { return p, err }
	}
	type probe struct {
		v func(context.Context) (string, error)
		p func(context.Context) (int, error)
	}
	for _, c := range []struct {
		name    string
		probe   probe
		want    string
		wantErr string
	}{
		{"正常", probe{version("v1.19.35", nil), port(openPort, nil)}, "v1.19.35", ""},
		{"sing-box 的版本带不带 v 都算", probe{version("1.14.8", nil), port(openPort, nil)}, "v1.14.8", ""},
		{"版本不对", probe{version("v1.19.34", nil), port(openPort, nil)}, "v1.19.35", "内核报的版本是 v1.19.34，不是 v1.19.35"},
		{"API 不通", probe{version("", errors.New("connection refused")), port(openPort, nil)}, "v1.19.35", "内没有恢复：内核 API 没有响应：connection refused"},
		{"读不到代理端口", probe{version("v1.19.35", nil), port(0, errors.New("坏了"))}, "v1.19.35", "读不到代理端口：坏了"},
		{"没开代理端口", probe{version("v1.19.35", nil), port(0, nil)}, "v1.19.35", "内核没有开代理端口"},
		{"代理端口连不上", probe{version("v1.19.35", nil), port(closedPort, nil)}, "v1.19.35", "连不上"},
		{"读不到内核状态", probe{}, "v1.19.35", "读不到内核的状态"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &Server{KernelVersion: c.probe.v, MixedPort: c.probe.p, HealthTimeout: 200 * time.Millisecond}
			if c.probe.v != nil {
				s.Dialer = dialer.Direct()
			}
			err := s.kernelHealth(context.Background(), "mihomo", c.want)
			if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Errorf("err = %v，期望含 %q", err, c.wantErr)
			}
		})
	}
}

func TestKernelHealthWaitsForRecovery(t *testing.T) {
	// 重启后内核 API 要过一会儿才通：在超时之内恢复就算正常
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	var mu sync.Mutex
	tries := 0
	s := &Server{Dialer: dialer.Direct(), HealthTimeout: 5 * time.Second,
		KernelVersion: func(context.Context) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if tries++; tries < 3 {
				return "", errors.New("connection refused")
			}
			return "v1.19.35", nil
		},
		MixedPort: func(context.Context) (int, error) { return ln.Addr().(*net.TCPAddr).Port, nil }}
	if err := s.kernelHealth(context.Background(), "mihomo", "v1.19.35"); err != nil || tries != 3 {
		t.Errorf("err = %v，尝试 %d 次", err, tries)
	}
}
