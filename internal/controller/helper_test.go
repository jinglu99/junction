package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/helper"
)

// fakeHelper 在 unix socket 上按操作名返回预设应答，并记下收到的请求。
type fakeHelper struct {
	mu    sync.Mutex
	reqs  []helper.Request
	resps map[string]helper.Response
}

func (f *fakeHelper) seen() []helper.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]helper.Request(nil), f.reqs...)
}

func startFakeHelper(t *testing.T, resps map[string]helper.Response) (*Helper, *fakeHelper) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "jc")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeHelper{resps: resps}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			var req helper.Request
			json.NewDecoder(c).Decode(&req)
			f.mu.Lock()
			f.reqs = append(f.reqs, req)
			f.mu.Unlock()
			resp, ok := f.resps[req.Op]
			if !ok {
				resp = helper.Response{OK: "ok"}
			}
			json.NewEncoder(c).Encode(resp)
			c.Close()
		}
	}()
	t.Cleanup(func() { ln.Close(); os.RemoveAll(dir) })
	return &Helper{Client: &helper.Client{Socket: sock, Timeout: 2 * time.Second}}, f
}

func TestHelperStatus(t *testing.T) {
	for _, tc := range []struct {
		state, sub string
	}{{"active", "running"}, {"activating", "auto-restart"}, {"failed", "failed"}, {"inactive", "dead"}} {
		h, _ := startFakeHelper(t, map[string]helper.Response{
			helper.OpStatus: {OK: "ok", Kernel: &helper.KernelStatus{ActiveState: tc.state, PID: 42, Restarts: 3}},
		})
		st, err := h.Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if st.ActiveState != tc.state || st.SubState != tc.sub || st.MainPID != 42 || st.Restarts != 3 {
			t.Fatalf("%s：%+v", tc.state, st)
		}
	}
	h, _ := startFakeHelper(t, map[string]helper.Response{helper.OpStatus: {OK: "ok"}})
	if _, err := h.Status(context.Background()); err == nil {
		t.Fatal("没有内核状态应报错")
	}
}

func TestHelperKernelOps(t *testing.T) {
	h, f := startFakeHelper(t, map[string]helper.Response{
		helper.OpSync:  {OK: "ok", Config: "/run/config.yaml"},
		helper.OpStart: {OK: "ok", Config: "/run/config.yaml"},
	})
	ctx := context.Background()
	if p, err := h.Sync(ctx); err != nil || p != "/run/config.yaml" {
		t.Fatalf("sync %q %v", p, err)
	}
	if p, err := h.Start(ctx); err != nil || p != "/run/config.yaml" {
		t.Fatalf("start %q %v", p, err)
	}
	for _, fn := range []func(context.Context) error{h.Restart, h.Reload, h.Stop} {
		if err := fn(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var ops []string
	for _, r := range f.seen() {
		ops = append(ops, r.Op)
	}
	want := []string{helper.OpSync, helper.OpStart, helper.OpRestart, helper.OpRestart, helper.OpStop}
	if len(ops) != len(want) {
		t.Fatalf("操作 %v", ops)
	}
	for i := range want {
		if ops[i] != want[i] {
			t.Fatalf("操作 %v，期望 %v", ops, want)
		}
	}
	if err := h.Update(ctx, "mihomo-v1"); !errors.Is(err, ErrDesktopUpdate) {
		t.Fatalf("桌面版不支持在线更新：%v", err)
	}
}

func TestHelperSyncErrors(t *testing.T) {
	h, _ := startFakeHelper(t, map[string]helper.Response{
		helper.OpSync:  {Error: "拒绝复制"},
		helper.OpStart: {OK: "ok"},
	})
	if _, err := h.Sync(context.Background()); err == nil || err.Error() != "拒绝复制" {
		t.Fatalf("应透传 helper 的错误：%v", err)
	}
	if _, err := h.Start(context.Background()); err == nil {
		t.Fatal("没有配置路径应报错")
	}
	down := &Helper{Client: &helper.Client{Socket: "/tmp/nonexistent.sock"}}
	if _, err := down.Status(context.Background()); !errors.Is(err, helper.ErrUnavailable) {
		t.Fatalf("helper 不在时应返回 ErrUnavailable：%v", err)
	}
}

func TestHelperSystemProxy(t *testing.T) {
	port := 7890
	h, f := startFakeHelper(t, map[string]helper.Response{helper.OpProxyState: {OK: "ok", Proxy: &port}})
	ctx := context.Background()
	if p, err := h.SystemProxy(ctx); err != nil || p != 7890 {
		t.Fatalf("proxy-state %d %v", p, err)
	}
	if err := h.SetSystemProxy(ctx, 7891); err != nil {
		t.Fatal(err)
	}
	if err := h.SetSystemProxy(ctx, 0); err != nil {
		t.Fatal(err)
	}
	reqs := f.seen()
	if reqs[1] != (helper.Request{Op: helper.OpProxyOn, Port: 7891}) || reqs[2].Op != helper.OpProxyOff {
		t.Fatalf("请求 %+v", reqs)
	}
	h2, _ := startFakeHelper(t, map[string]helper.Response{helper.OpProxyState: {OK: "ok"}})
	if _, err := h2.SystemProxy(ctx); err == nil {
		t.Fatal("没有状态应报错")
	}
}
