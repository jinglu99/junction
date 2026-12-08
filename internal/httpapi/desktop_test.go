package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/model"
)

type fakeDesktop struct {
	mu       sync.Mutex
	port     int
	sets     []int
	stopped  int
	setErr   error
	stopErr  error
	stateErr error
}

func (d *fakeDesktop) SystemProxy(context.Context) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.port, d.stateErr
}

func (d *fakeDesktop) SetSystemProxy(_ context.Context, port int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.setErr != nil {
		return d.setErr
	}
	d.port = port
	d.sets = append(d.sets, port)
	return nil
}

func (d *fakeDesktop) Stop(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped++
	return d.stopErr
}

// newDesktopEnv 是桌面版的测试环境：已应用过一次，内核代理端口是 7890。
func newDesktopEnv(t *testing.T) (*env, *fakeDesktop) {
	t.Helper()
	e := newEnv(t)
	d := &fakeDesktop{}
	e.api.Desktop = d
	e.api.MixedPort = func(context.Context) (int, error) { return 7890, nil }
	srv := httptest.NewServer(e.api.Handler())
	t.Cleanup(srv.Close)
	e.srv = srv
	e.login()
	if _, err := e.api.Applier.Apply(context.Background(), "首次", nil); err != nil {
		t.Fatal(err)
	}
	return e, d
}

func (e *env) desktopStatus() desktopStatus {
	e.t.Helper()
	code, b := e.do("GET", "/api/desktop", nil)
	if code != 200 {
		e.t.Fatalf("状态 %d %s", code, b)
	}
	var st desktopStatus
	json.Unmarshal(b, &st)
	return st
}

func TestDesktopRoutesOnlyOnDesktop(t *testing.T) {
	e := newEnv(t)
	e.login()
	if code, _ := e.do("GET", "/api/desktop", nil); code != 404 {
		t.Fatalf("不是桌面版时不应有桌面接口：%d", code)
	}
}

func TestDesktopTUNToggle(t *testing.T) {
	e, _ := newDesktopEnv(t)
	if st := e.desktopStatus(); st.TUN || st.Pending {
		t.Fatalf("初始 %+v", st)
	}
	code, b := e.do("PUT", "/api/desktop/tun", map[string]bool{"enabled": true})
	if code != 200 {
		t.Fatalf("开启 TUN：%d %s", code, b)
	}
	if st := e.desktopStatus(); !st.TUN || st.Pending {
		t.Fatalf("开启后 %+v", st)
	}
	revs, _ := e.st.Revisions(context.Background(), 10)
	if revs[0].Message != "托盘：开启 TUN" {
		t.Fatalf("历史 %q", revs[0].Message)
	}
	if code, b = e.do("PUT", "/api/desktop/tun", map[string]bool{"enabled": true}); code != 200 || string(b) != "{\"unchanged\":true}\n" {
		t.Fatalf("重复开启 %d %s", code, b)
	}
	if code, _ = e.do("PUT", "/api/desktop/tun", map[string]bool{"enabled": false}); code != 200 {
		t.Fatal("关闭 TUN")
	}
	if revs, _ = e.st.Revisions(context.Background(), 10); revs[0].Message != "托盘：关闭 TUN" {
		t.Fatalf("历史 %q", revs[0].Message)
	}
}

func TestDesktopTUNRefusesWithDraft(t *testing.T) {
	e, _ := newDesktopEnv(t)
	wk, _ := e.st.Working(context.Background())
	draft := model.Clone(wk.Snapshot)
	draft.Rules[0].Value = "b.com"
	e.st.SaveWorking(context.Background(), draft, wk.Version)
	if !e.desktopStatus().Pending {
		t.Fatal("应显示有未应用的修改")
	}
	code, b := e.do("PUT", "/api/desktop/tun", map[string]bool{"enabled": true})
	if code != 409 || errCode(t, b).Code != "pending" {
		t.Fatalf("有草稿时应拒绝：%d %s", code, b)
	}
	after, _ := e.st.Working(context.Background())
	if after.Snapshot.BaseSettings.TUN.Enable || after.Snapshot.Rules[0].Value != "b.com" {
		t.Fatal("拒绝时不应改动草稿")
	}
}

func TestDesktopTUNApplyFailureRestoresWorking(t *testing.T) {
	e, _ := newDesktopEnv(t)
	e.k.applyErr = errors.New("内核拒绝")
	code, b := e.do("PUT", "/api/desktop/tun", map[string]bool{"enabled": true})
	if code != 422 || errCode(t, b).Code != "apply_failed" {
		t.Fatalf("应用失败：%d %s", code, b)
	}
	if st := e.desktopStatus(); st.TUN || st.Pending {
		t.Fatalf("失败后不应留下草稿：%+v", st)
	}
	e.k.applyErr = nil
	e.k.validateErr = []model.ValidationError{{Entity: model.ValidateBase, Message: "TUN 配置不对"}}
	code, b = e.do("PUT", "/api/desktop/tun", map[string]bool{"enabled": true})
	if code != 422 || errCode(t, b).Code != "invalid" {
		t.Fatalf("校验失败：%d %s", code, b)
	}
	if e.desktopStatus().Pending {
		t.Fatal("校验失败后不应留下草稿")
	}
}

func TestDesktopSystemProxy(t *testing.T) {
	e, d := newDesktopEnv(t)
	if code, b := e.do("PUT", "/api/desktop/system-proxy", map[string]bool{"enabled": true}); code != 200 {
		t.Fatalf("开启：%d %s", code, b)
	}
	if st := e.desktopStatus(); !st.SystemProxy || st.SystemProxyPort != 7890 {
		t.Fatalf("开启后 %+v", st)
	}
	// 代理端口改了，系统代理跟着改
	wk, _ := e.st.Working(context.Background())
	next := model.Clone(wk.Snapshot)
	next.BaseSettings.MixedPort = 7891
	e.st.SaveWorking(context.Background(), next, wk.Version)
	if _, _, evs := e.applySSE(`{}`); !lastResult(t, evs).OK {
		t.Fatal("应用失败")
	}
	if d.port != 7891 {
		t.Fatalf("系统代理应跟到新端口：%d", d.port)
	}
	if code, _ := e.do("PUT", "/api/desktop/system-proxy", map[string]bool{"enabled": false}); code != 200 {
		t.Fatal("关闭")
	}
	if st := e.desktopStatus(); st.SystemProxy || st.SystemProxyPort != 0 {
		t.Fatalf("关闭后 %+v", st)
	}

	e.api.MixedPort = func(context.Context) (int, error) { return 0, errors.New("connection refused") }
	if code, b := e.do("PUT", "/api/desktop/system-proxy", map[string]bool{"enabled": true}); code != 409 || errCode(t, b).Code != "kernel_down" {
		t.Fatalf("内核没运行：%d %s", code, b)
	}
	d.setErr = errors.New("networksetup 失败")
	if code, _ := e.do("PUT", "/api/desktop/system-proxy", map[string]bool{"enabled": false}); code != 502 {
		t.Fatal("helper 出错应返回 502")
	}
	d.stateErr = errors.New("helper 没有运行")
	if code, _ := e.do("GET", "/api/desktop", nil); code != 502 {
		t.Fatal("读不到系统代理状态应返回 502")
	}
}

func TestDesktopQuitKeepsWish(t *testing.T) {
	e, d := newDesktopEnv(t)
	e.do("PUT", "/api/desktop/system-proxy", map[string]bool{"enabled": true})
	if code, _ := e.do("POST", "/api/desktop/quit", nil); code != 200 {
		t.Fatal("退出")
	}
	if d.port != 0 || d.stopped != 1 {
		t.Fatalf("退出应关闭系统代理并停内核：port=%d stopped=%d", d.port, d.stopped)
	}
	if !e.desktopStatus().SystemProxy {
		t.Fatal("退出后仍应记住用户想开系统代理")
	}
	if err := e.api.RestoreSystemProxy(context.Background(), time.Second); err != nil || d.port != 7890 {
		t.Fatalf("恢复系统代理：%v port=%d", err, d.port)
	}
	d.stopErr = errors.New("helper 没有运行")
	if code, _ := e.do("POST", "/api/desktop/quit", nil); code != 502 {
		t.Fatal("停内核失败应报错")
	}
}

func TestRestoreSystemProxy(t *testing.T) {
	e, d := newDesktopEnv(t)
	if err := e.api.RestoreSystemProxy(context.Background(), time.Second); err != nil || len(d.sets) != 0 {
		t.Fatalf("没开过系统代理时不应操作：%v %v", err, d.sets)
	}
	e.st.SetSetting(context.Background(), SystemProxyKey, "true")
	calls := 0
	e.api.MixedPort = func(context.Context) (int, error) {
		if calls++; calls < 3 {
			return 0, errors.New("还没就绪")
		}
		return 7890, nil
	}
	if err := e.api.RestoreSystemProxy(context.Background(), 5*time.Second); err != nil || d.port != 7890 {
		t.Fatalf("内核就绪后应恢复：%v %d", err, d.port)
	}
	e.api.MixedPort = func(context.Context) (int, error) { return 0, errors.New("没有响应") }
	if err := e.api.RestoreSystemProxy(context.Background(), 0); err == nil {
		t.Fatal("内核一直没就绪应报错")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.api.RestoreSystemProxy(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消：%v", err)
	}
	if err := (&Server{}).RestoreSystemProxy(context.Background(), 0); err != nil {
		t.Fatal("不是桌面版时什么都不做")
	}
}

func TestDesktopTokenAuth(t *testing.T) {
	e := newEnv(t)
	const tok = "0123456789abcdef0123456789abcdef"
	e.api.DesktopToken = tok
	srv := httptest.NewServer(e.api.Handler())
	t.Cleanup(srv.Close)
	e.srv = srv

	if code, _ := e.do("GET", "/api/state", nil, "Authorization", "Bearer wrong-token"); code != 401 {
		t.Fatalf("错误的 token 应拒绝：%d", code)
	}
	code, b := e.do("GET", "/api/state", nil, "Authorization", "Bearer "+tok)
	if code != 200 || !strings.Contains(string(b), `"desktop":true`) {
		t.Fatalf("壳带 token 直接调用：%d %s", code, b)
	}
	if code, _ := e.do("GET", "/api/desktop/session?token=nope", nil); code != 401 {
		t.Fatalf("错误的 token 不能换会话：%d", code)
	}
	noRedirect := *e.c
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noRedirect.Get(srv.URL + "/api/desktop/session?token=" + tok)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/?desktop=1" {
		t.Fatalf("换会话：%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if code, _ := e.do("GET", "/api/state", nil); code != 200 {
		t.Fatalf("换到的会话应能访问接口：%d", code)
	}
}

func TestNotDesktopHasNoTokenLogin(t *testing.T) {
	e := newEnv(t)
	if code, _ := e.do("GET", "/api/desktop/session?token=", nil); code != 401 {
		t.Fatalf("不是桌面版时没有换会话入口：%d", code)
	}
	if code, _ := e.do("GET", "/api/state", nil, "Authorization", "Bearer "); code != 401 {
		t.Fatalf("空 token 不能通过：%d", code)
	}
	e.login()
	if _, b := e.do("GET", "/api/state", nil); !strings.Contains(string(b), `"desktop":false`) {
		t.Fatalf("旁路由版：%s", b)
	}
}

func TestTUNSwitchOutsideDesktop(t *testing.T) {
	e := newEnv(t)
	e.login()
	if _, err := e.api.Applier.Apply(context.Background(), "首次", nil); err != nil {
		t.Fatal(err)
	}
	code, b := e.do("PUT", "/api/tun", map[string]bool{"enabled": true})
	if code != 200 {
		t.Fatalf("开启 TUN：%d %s", code, b)
	}
	revs, _ := e.st.Revisions(context.Background(), 10)
	if revs[0].Message != "概览：开启 TUN" {
		t.Fatalf("历史 %q", revs[0].Message)
	}
	wk, _ := e.st.Working(context.Background())
	if !wk.Snapshot.BaseSettings.TUN.Enable {
		t.Fatal("工作副本应开着 TUN")
	}
}

func TestTUNSwitchUnsupported(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.api.Applier.NoTUN = true
	code, b := e.do("PUT", "/api/tun", map[string]bool{"enabled": true})
	if code != 409 || errCode(t, b).Code != "unsupported" {
		t.Fatalf("docker 部署应拒绝开启 TUN：%d %s", code, b)
	}
	wk, _ := e.st.Working(context.Background())
	if wk.Snapshot.BaseSettings.TUN.Enable {
		t.Fatal("拒绝时不应改动草稿")
	}
}
