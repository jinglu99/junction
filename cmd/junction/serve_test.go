package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/config"
	"github.com/jinglu99/junction/internal/controller"
	"github.com/jinglu99/junction/internal/httpapi"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "mihomo"), 0o700); err != nil {
		t.Fatal(err)
	}
	return config.Config{ListenAddr: "127.0.0.1:0", KernelAPI: "http://127.0.0.1:1", DataDir: dir, MihomoBin: "/bin/false", TUNSupported: true}
}

func TestNewHandler(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	st, err := store.Open(ctx, dbPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, _, err := newHandler(ctx, cfg, st, nil, nil); err == nil || !strings.Contains(err.Error(), "junction init") {
		t.Fatalf("未初始化时 err = %v", err)
	}
	st.SetSetting(ctx, KernelSecretKey, "s3cret")
	httpapi.SetPassword(ctx, st, "password1")
	st.SaveWorking(ctx, model.Snapshot{}, 0)
	h, _, err := newHandler(ctx, cfg, st, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 5 * time.Second}

	resp, _ := c.Get(srv.URL + "/")
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("首页：%d", resp.StatusCode)
	}
	resp, _ = c.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"password":"password1"}`))
	if resp.StatusCode != 200 {
		t.Fatalf("登录：%d", resp.StatusCode)
	}
	resp, _ = http.Get(srv.URL + "/kernel/version")
	if resp.StatusCode != 401 {
		t.Errorf("未登录访问 /kernel：%d", resp.StatusCode)
	}
	resp, _ = c.Get(srv.URL + "/kernel/version")
	if resp.StatusCode != 502 {
		t.Errorf("登录后、内核未运行时 /kernel/version：%d", resp.StatusCode)
	}
	req, _ := http.NewRequest("PUT", srv.URL+"/kernel/configs", nil)
	resp, _ = c.Do(req)
	if resp.StatusCode != 403 {
		t.Errorf("PUT /kernel/configs：%d", resp.StatusCode)
	}
	// 启动时的第一次探测已经失败；重试接口立刻再探测一次，连续两次失败就判定为没有响应，并带上原因
	resp, _ = c.Post(srv.URL+"/api/kernel/check", "", nil)
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `"running":false`) || !strings.Contains(string(b), `"failures":2`) || !strings.Contains(string(b), "connection refused") {
		t.Errorf("内核未运行时 /api/kernel/check = %s", b)
	}
	resp, _ = c.Get(srv.URL + "/api/kernel")
	b, _ = io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `"running":false`) || !strings.Contains(string(b), "connection refused") {
		t.Errorf("内核未运行时 /api/kernel = %s", b)
	}
	// 管理端口上的 /sub/ 无需登录：未知 token 统一返回 404（不是 401 或前端 index.html）
	resp, _ = http.Get(srv.URL + "/sub/unknown-token-1234567890abcdef")
	if resp.StatusCode != 404 {
		t.Errorf("未登录访问 /sub/unknown：%d，期望 404", resp.StatusCode)
	}
}

func TestServeErrors(t *testing.T) {
	var stderr bytes.Buffer
	if code := serve(context.Background(), func(string) string { return "" }, &stderr); code != 1 || !strings.Contains(stderr.String(), "LISTEN_ADDR") {
		t.Errorf("缺少配置：%d %s", code, stderr.String())
	}
	cfg := testConfig(t)
	env := map[string]string{"LISTEN_ADDR": "127.0.0.1:1", "DATA_DIR": cfg.DataDir}
	stderr.Reset()
	if code := serve(context.Background(), func(k string) string { return env[k] }, &stderr); code != 1 || !strings.Contains(stderr.String(), "junction init") {
		t.Errorf("未初始化：%d %s", code, stderr.String())
	}
	env["DATA_DIR"] = filepath.Join(cfg.DataDir, "missing")
	stderr.Reset()
	if code := serve(context.Background(), func(k string) string { return env[k] }, &stderr); code != 1 {
		t.Errorf("数据目录不存在：%d %s", code, stderr.String())
	}
}

func TestServeShutdown(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	st, _ := store.Open(ctx, dbPath(cfg))
	st.SetSetting(ctx, KernelSecretKey, "s3cret")
	st.Close()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	env := map[string]string{"LISTEN_ADDR": addr, "DATA_DIR": cfg.DataDir}
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan int)
	var stderr bytes.Buffer
	go func() { done <- serve(cctx, func(k string) string { return env[k] }, &stderr) }()
	for i := 0; i < 50; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("退出码 %d：%s", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消后没有退出")
	}
}

func TestNewController(t *testing.T) {
	if _, ok := newController(config.Config{Controller: config.ControllerSystemd, KernelUnit: "k.service"}).(*controller.Systemd); !ok {
		t.Error("systemd")
	}
	if c, ok := newController(config.Config{Controller: config.ControllerS6, S6ServiceDir: "/run/service"}).(*controller.S6); !ok || c.Dir != "/run/service" {
		t.Errorf("s6：%+v", c)
	}
	if c, ok := newController(config.Config{Controller: config.ControllerCommand, ControlCommand: "/bin/ctl"}).(*controller.Command); !ok || c.Program != "/bin/ctl" {
		t.Errorf("command：%+v", c)
	}
	if c, ok := newController(config.Config{Controller: config.ControllerHelper, HelperSocket: "/tmp/h.sock"}).(*controller.Helper); !ok || c.Client.Socket != "/tmp/h.sock" {
		t.Errorf("helper：%+v", c)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func TestServePublicPort(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	st, _ := store.Open(ctx, dbPath(cfg))
	st.SetSetting(ctx, KernelSecretKey, "s3cret")
	st.Close()
	addr, pub := freeAddr(t), freeAddr(t)
	env := map[string]string{"LISTEN_ADDR": addr, "PUBLIC_LISTEN_ADDR": pub, "DATA_DIR": cfg.DataDir}
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan int)
	var stderr bytes.Buffer
	go func() { done <- serve(cctx, func(k string) string { return env[k] }, &stderr) }()
	// CI 上开 -race 时启动较慢，最多等 10 秒；serve 提前退出就直接报出它的输出
	get := func(u string) int {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			select {
			case code := <-done:
				t.Fatalf("serve 提前退出：%d %s", code, stderr.String())
			default:
			}
			if resp, err := http.Get(u); err == nil {
				resp.Body.Close()
				return resp.StatusCode
			}
		}
		t.Fatalf("%s 连不上", u)
		return 0
	}
	// CI 的单测不构建前端，用需要登录的接口确认管理端口已经起来
	if code := get("http://" + addr + "/api/state"); code != 401 {
		t.Errorf("管理端口未登录访问 /api/state = %d，期望 401", code)
	}
	for _, p := range []string{"/", "/api/state", "/kernel/version", "/sub/unknown0123456789"} {
		if code := get("http://" + pub + p); code != 404 {
			t.Errorf("订阅端口 %s = %d，期望 404", p, code)
		}
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("退出码 %d：%s", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消后没有退出")
	}
}

func TestServePublicPortBusy(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	st, _ := store.Open(ctx, dbPath(cfg))
	st.SetSetting(ctx, KernelSecretKey, "s3cret")
	st.Close()
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	env := map[string]string{"LISTEN_ADDR": freeAddr(t), "PUBLIC_LISTEN_ADDR": busy.Addr().String(), "DATA_DIR": cfg.DataDir}
	var stderr bytes.Buffer
	if code := serve(ctx, func(k string) string { return env[k] }, &stderr); code != 1 || !strings.Contains(stderr.String(), "订阅端口") {
		t.Errorf("订阅端口被占用：%d %s", code, stderr.String())
	}
}

// 没设 PUBLIC_LISTEN_ADDR 时按页面保存的设置启动订阅端口；端口被占用不影响管理端口。
func TestServePublicFromSettings(t *testing.T) {
	ctx := context.Background()
	for _, busy := range []bool{false, true} {
		cfg := testConfig(t)
		st, _ := store.Open(ctx, dbPath(cfg))
		st.SetSetting(ctx, KernelSecretKey, "s3cret")
		pub := freeAddr(t)
		if busy {
			ln, err := net.Listen("tcp", pub)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
		}
		st.SetSetting(ctx, "public_access", `{"enabled":true,"baseUrl":"https://sub.example.com","listen":"`+pub+`","trustedProxies":["127.0.0.1"]}`)
		st.Close()
		addr := freeAddr(t)
		env := map[string]string{"LISTEN_ADDR": addr, "DATA_DIR": cfg.DataDir}
		cctx, cancel := context.WithCancel(ctx)
		done := make(chan int)
		var stderr bytes.Buffer
		go func() { done <- serve(cctx, func(k string) string { return env[k] }, &stderr) }()
		var code int
		for deadline := time.Now().Add(10 * time.Second); code == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if resp, err := http.Get("http://" + addr + "/api/state"); err == nil {
				resp.Body.Close()
				code = resp.StatusCode
			}
		}
		if code != 401 {
			t.Errorf("busy=%v 管理端口未登录访问 /api/state = %d，期望 401", busy, code)
		}
		if busy {
			if !strings.Contains(stderr.String(), "订阅端口没有启动") {
				t.Errorf("端口被占用应记日志：%s", stderr.String())
			}
		} else if resp, err := http.Get("http://" + pub + "/"); err != nil || resp.StatusCode != 404 {
			t.Errorf("订阅端口应按设置启动：%v %v", resp, err)
		} else {
			resp.Body.Close()
		}
		cancel()
		if c := <-done; c != 0 {
			t.Errorf("busy=%v 退出码 %d：%s", busy, c, stderr.String())
		}
	}
}
