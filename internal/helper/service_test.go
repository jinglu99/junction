package helper

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type svcEnv struct {
	svc    *Service
	ns     *fakeNetworksetup
	l      *fakeLauncher
	client *Client
	peer   atomic.Int32
}

func newSvcEnv(t *testing.T) *svcEnv {
	t.Helper()
	root := t.TempDir()
	user := filepath.Join(root, "user")
	writeFile(t, filepath.Join(user, "config.yaml"), "mixed-port: 7890\n")
	bin := filepath.Join(root, "mihomo")
	writeFile(t, bin, "kernel-binary")
	e := &svcEnv{ns: newFakeNS("Wi-Fi"), l: &fakeLauncher{}}
	e.peer.Store(int32(os.Getuid()))
	e.svc = &Service{
		UserDir: user, RunDir: filepath.Join(root, "run"), StateFile: filepath.Join(root, "state.json"),
		Installed: map[string]string{"mihomo": bin}, UID: os.Getuid(), Version: "v-test",
		Kernel:  &Supervisor{Launch: e.l.launch},
		Proxy:   SysProxy{Run: e.ns.run},
		PeerUID: func(*net.UnixConn) (int, error) { return int(e.peer.Load()), nil },
	}
	// macOS 上 unix socket 路径最长 104 字节，t.TempDir 太长
	dir, err := os.MkdirTemp("/tmp", "jh")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "h.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.svc.Serve(ctx, ln); close(done) }()
	t.Cleanup(func() { cancel(); <-done; e.svc.Kernel.Stop(); os.RemoveAll(dir) })
	e.client = &Client{Socket: sock, Timeout: 5 * time.Second}
	return e
}

func (e *svcEnv) call(t *testing.T, req Request) (Response, error) {
	t.Helper()
	return e.client.Call(context.Background(), req)
}

func TestServiceKernelLifecycle(t *testing.T) {
	e := newSvcEnv(t)
	resp, err := e.call(t, Request{Op: OpStart})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Config != filepath.Join(e.svc.RunDir, "config.yaml") || resp.Version != "v-test" {
		t.Fatalf("start 应答 %+v", resp)
	}
	if b, _ := os.ReadFile(resp.Config); string(b) != "mixed-port: 7890\n" {
		t.Fatal("start 前应同步配置")
	}
	resp, _ = e.call(t, Request{Op: OpStatus})
	if resp.Kernel == nil || resp.Kernel.ActiveState != "active" {
		t.Fatalf("status %+v", resp.Kernel)
	}
	var st State
	data, _ := os.ReadFile(e.svc.StateFile)
	json.Unmarshal(data, &st)
	if !st.Kernel {
		t.Fatal("启动后应记下内核开着")
	}
	writeFile(t, filepath.Join(e.svc.UserDir, "config.yaml"), "mixed-port: 7891\n")
	if _, err := e.call(t, Request{Op: OpSync}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.svc.RunDir, "config.yaml")); string(b) != "mixed-port: 7891\n" {
		t.Fatal("sync 应复制新配置")
	}
	if e.l.count() != 1 {
		t.Fatal("sync 不应重启内核")
	}
	if _, err := e.call(t, Request{Op: OpRestart}); err != nil || e.l.count() != 2 {
		t.Fatalf("restart：%v，启动次数 %d", err, e.l.count())
	}
	if _, err := e.call(t, Request{Op: OpStop}); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(e.svc.StateFile)
	json.Unmarshal(data, &st)
	if st.Kernel {
		t.Fatal("停止后应记下内核关着")
	}
}

func TestServiceProxy(t *testing.T) {
	e := newSvcEnv(t)
	*e.ns.state["Wi-Fi"] = ServiceProxy{Web: ProxySetting{Enabled: true, Server: "10.1.1.1", Port: 8080}}
	if _, err := e.call(t, Request{Op: OpProxyOn, Port: 7890}); err != nil {
		t.Fatal(err)
	}
	resp, _ := e.call(t, Request{Op: OpProxyState})
	if resp.Proxy == nil || *resp.Proxy != 7890 {
		t.Fatalf("proxy-state %+v", resp.Proxy)
	}
	// helper 重启后仍能恢复原设置
	data, _ := os.ReadFile(e.svc.StateFile)
	var st State
	json.Unmarshal(data, &st)
	if st.ProxyPort != 7890 || st.Saved["Wi-Fi"].Web.Server != "10.1.1.1" {
		t.Fatalf("状态文件 %+v", st)
	}
	e.svc.state = State{}
	if err := e.svc.Restore(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.call(t, Request{Op: OpProxyOff}); err != nil {
		t.Fatal(err)
	}
	if w := e.ns.state["Wi-Fi"].Web; w.Server != "10.1.1.1" || !w.Enabled {
		t.Fatalf("没有恢复原设置：%+v", w)
	}
	for _, port := range []int{0, 70000} {
		if _, err := e.call(t, Request{Op: OpProxyOn, Port: port}); err == nil {
			t.Fatalf("端口 %d 应拒绝", port)
		}
	}
}

func TestServiceRejectsOtherUsers(t *testing.T) {
	e := newSvcEnv(t)
	e.peer.Store(502)
	if _, err := e.call(t, Request{Op: OpStatus}); err == nil || !strings.Contains(err.Error(), "无权") {
		t.Fatalf("其他用户应被拒绝：%v", err)
	}
	e.peer.Store(0)
	if _, err := e.call(t, Request{Op: OpStatus}); err != nil {
		t.Fatalf("root 应允许：%v", err)
	}
}

func TestServiceRejectsSlowOtherUser(t *testing.T) {
	e := newSvcEnv(t)
	e.peer.Store(502)
	conn, err := net.Dial("unix", e.client.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	time.Sleep(100 * time.Millisecond)
	if err := json.NewEncoder(conn).Encode(Request{Op: OpStatus}); err != nil {
		t.Fatalf("helper 应读完请求再拒绝：%v", err)
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil || !strings.Contains(resp.Error, "无权") {
		t.Fatalf("应答 %+v，%v", resp, err)
	}
}

func TestServiceRejectsUnknownAndMalformed(t *testing.T) {
	e := newSvcEnv(t)
	if _, err := e.call(t, Request{Op: "exec"}); err == nil {
		t.Fatal("未知操作应拒绝")
	}
	conn, err := net.Dial("unix", e.client.Socket)
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte("not json\n"))
	var resp Response
	json.NewDecoder(conn).Decode(&resp)
	conn.Close()
	if resp.Error == "" {
		t.Fatal("格式错误的请求应拒绝")
	}
}

func TestServiceHashes(t *testing.T) {
	e := newSvcEnv(t)
	resp, err := e.call(t, Request{Op: OpHashes})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := FileSHA256(e.svc.Installed["mihomo"])
	if resp.Hashes["mihomo"] != want || len(want) != 64 {
		t.Fatalf("hashes %+v", resp.Hashes)
	}
	e.svc.Installed["missing"] = "/nonexistent"
	if _, err := e.call(t, Request{Op: OpHashes}); err == nil {
		t.Fatal("文件缺失应报错")
	}
}

func TestServiceRestoreStartsKernel(t *testing.T) {
	e := newSvcEnv(t)
	writeFile(t, e.svc.StateFile, `{"kernel":true}`)
	if err := e.svc.Restore(); err != nil {
		t.Fatal(err)
	}
	if e.svc.Kernel.Status().ActiveState != "active" {
		t.Fatal("上次开着的内核应恢复")
	}
	writeFile(t, e.svc.StateFile, `{bad`)
	if err := e.svc.Restore(); err == nil {
		t.Fatal("状态文件损坏应报错")
	}
}

func TestServiceGiveUpClearsProxy(t *testing.T) {
	e := newSvcEnv(t)
	if _, err := e.call(t, Request{Op: OpProxyOn, Port: 7890}); err != nil {
		t.Fatal(err)
	}
	e.svc.GiveUp("bad config")
	if e.ns.state["Wi-Fi"].Web.Enabled {
		t.Fatal("内核放弃后应关闭系统代理")
	}
	e.svc.GiveUp("again") // 已经关了不再操作
}

func TestServiceStartSyncFails(t *testing.T) {
	e := newSvcEnv(t)
	os.Remove(filepath.Join(e.svc.UserDir, "config.yaml"))
	if _, err := e.call(t, Request{Op: OpStart}); err == nil || e.l.count() != 0 {
		t.Fatal("同步失败时不应启动内核")
	}
}
