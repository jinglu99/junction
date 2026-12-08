package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/config"
	"github.com/jinglu99/junction/internal/controller"
	"github.com/jinglu99/junction/internal/helper"
	"github.com/jinglu99/junction/internal/httpapi"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
)

// fakeHelperSocket 按操作名返回预设应答，记下收到的操作。
func fakeHelperSocket(t *testing.T, resps map[string]helper.Response) (string, func() []string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "jd")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var ops []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			var req helper.Request
			json.NewDecoder(c).Decode(&req)
			mu.Lock()
			ops = append(ops, req.Op)
			mu.Unlock()
			resp, ok := resps[req.Op]
			if !ok {
				resp = helper.Response{OK: "ok"}
			}
			json.NewEncoder(c).Encode(resp)
			c.Close()
		}
	}()
	t.Cleanup(func() { ln.Close(); os.RemoveAll(dir) })
	return sock, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ops...)
	}
}

func TestHelperKernelApplySyncsFirst(t *testing.T) {
	var reloaded string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Path string }
		json.NewDecoder(r.Body).Decode(&body)
		reloaded = body.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer api.Close()
	sock, ops := fakeHelperSocket(t, map[string]helper.Response{helper.OpSync: {OK: "ok", Config: "/run/junction/config.yaml"}})
	ctl := newController(config.Config{Controller: config.ControllerHelper, HelperSocket: sock})
	k := kernelAdapter(&mihomo.Adapter{Client: &mihomo.Client{BaseURL: api.URL}}, ctl)
	if _, ok := k.(helperKernel); !ok {
		t.Fatalf("helper 控制器应包一层同步：%T", k)
	}
	if err := k.Apply(context.Background(), "/user/config.yaml"); err != nil {
		t.Fatal(err)
	}
	if reloaded != "/run/junction/config.yaml" {
		t.Fatalf("应热加载运行目录里的副本，实际 %q", reloaded)
	}
	if got := ops(); len(got) != 1 || got[0] != helper.OpSync {
		t.Fatalf("helper 操作 %v", got)
	}

	failing := helperKernel{Adapter: &mihomo.Adapter{Client: &mihomo.Client{BaseURL: api.URL}}, sync: func(context.Context) (string, error) {
		return "", errors.New("拒绝复制")
	}}
	reloaded = ""
	if err := failing.Apply(context.Background(), "/x"); err == nil || !strings.Contains(err.Error(), "拒绝复制") || reloaded != "" {
		t.Fatalf("同步失败时不应热加载：%v %q", err, reloaded)
	}
}

func TestKernelAdapterKeepsPlainAdapter(t *testing.T) {
	a := &mihomo.Adapter{}
	if k := kernelAdapter(a, &controller.Command{Program: "/bin/true"}); k != a {
		t.Fatalf("非 helper 控制器不应改变适配器：%T", k)
	}
}

func TestStartHelperKernel(t *testing.T) {
	sock, ops := fakeHelperSocket(t, map[string]helper.Response{helper.OpStart: {OK: "ok", Config: "/run/c.yaml"}})
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	startHelperKernel(context.Background(), &httpapi.Server{Controller: newController(config.Config{Controller: config.ControllerHelper, HelperSocket: sock})}, log)
	if got := ops(); len(got) != 1 || got[0] != helper.OpStart {
		t.Fatalf("应启动内核：%v", got)
	}
	startHelperKernel(context.Background(), &httpapi.Server{Controller: &controller.Helper{Client: &helper.Client{Socket: "/tmp/nonexistent-junction.sock", Timeout: time.Second}}}, log)
	if !strings.Contains(logs.String(), "启动内核失败") {
		t.Fatalf("helper 不在时应记日志：%s", logs.String())
	}
	startHelperKernel(context.Background(), &httpapi.Server{Controller: &controller.Command{Program: "/bin/true"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestDesktopDefaults(t *testing.T) {
	desktop := config.Config{TUNSupported: true, Desktop: true, Controller: config.ControllerHelper}
	s := defaultSnapshot(desktop)
	if s.BaseSettings.AllowLAN || s.BaseSettings.TUN.AutoRedirect || s.BaseSettings.DNS.Listen != "127.0.0.1:1053" {
		t.Fatalf("桌面版默认值：%+v", s.BaseSettings)
	}
	native := defaultSnapshot(config.Config{TUNSupported: true})
	if !native.BaseSettings.AllowLAN || !native.BaseSettings.TUN.AutoRedirect || native.BaseSettings.DNS.Listen != "0.0.0.0:53" {
		t.Fatalf("旁路由默认值不应变：%+v", native.BaseSettings)
	}
	u, _ := url.Parse("http://127.0.0.1:9090")
	if !renderOptions(desktop, u, "s").Desktop || renderOptions(config.Config{Controller: config.ControllerSystemd}, u, "s").Desktop {
		t.Fatal("只有 helper 托管内核时才按桌面版渲染")
	}
	if directDialer(desktop) == nil || directDialer(config.Config{}) == nil {
		t.Fatal("拨号器不应为空")
	}
}

func TestWatchParent(t *testing.T) {
	var ppid atomic.Int32
	ppid.Store(100)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		watchParent(ctx, cancel, func() int { return int(ppid.Load()) }, time.Millisecond)
		close(done)
	}()
	time.Sleep(10 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("父进程没变时不应退出")
	}
	ppid.Store(1)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("父进程退出后应取消")
	}
	if ctx.Err() == nil {
		t.Fatal("应取消 ctx")
	}
}
