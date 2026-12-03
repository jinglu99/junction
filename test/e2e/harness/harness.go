// Package harness 为端到端测试准备环境：临时数据目录、本地假服务器、真实 mihomo。
// 全部只监听 127.0.0.1 的随机端口，不访问外网。
package harness

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// 只能经 mihomo 的 hosts 解析，用来证明请求确实经过了内核。
const (
	TargetHost  = "target.e2e.test"
	BlockedHost = "blocked.e2e.test"
	ProbeHost   = "ipinfo.e2e.test" // 出口地区探测用例的探测接口主机名（只能经假节点访问）
	TargetBody  = "junction-e2e-target"
)

type Env struct {
	Dir           string
	MihomoDir     string // 内核的 -d 目录，与生产一致放在数据目录下的 mihomo/
	ConfigPath    string
	FakeAddr      string // 假服务器 host:port
	TargetURL     string // 经代理访问的假目标网站
	BlockedURL    string // 命中 REJECT 规则的地址
	MixedAddr     string
	KernelAPI     string
	KernelSecret  string
	KernelLog     string
	DNSAddr       string // DNS 应答器（A 查询回答 127.0.0.1），给设置页的 DNS 查询用例当上游
	ProbeURL      string // 出口地区探测地址：经带“身份”的假节点访问时，不同节点报出不同的国家
	KernelsDir    string // 内核安装目录：<mihomo>/<版本>/mihomo 是真实内核的拷贝，current 链接指向当前版本
	KernelVersion string // 真实内核的版本号，如 v1.19.34
	// PreviousVersion 是假 GitHub 上真实的上一个版本（deploy/kernels.lock 的 MIHOMO_PREVIOUS_VERSION），能正常更新过去
	PreviousVersion string

	assets map[string]fakeAsset // 假 GitHub 上的发布文件，按版本

	dns     *dnsResponder
	fake    *http.Server
	node    *socksNode
	hk      *socksNode // 访问探测接口时回答“香港”
	jp      *socksNode // 访问探测接口时回答“日本”
	mystery *socksNode // 访问探测接口时不应答
	kernel  *exec.Cmd
	frozen  bool // 内核进程被 FreezeKernel 暂停了
	done    chan error
}

// Start 依次启动假服务器和 mihomo，等内核 API 就绪后返回。
func Start(ctx context.Context, mihomoBin string) (*Env, error) {
	if mihomoBin == "" {
		return nil, errors.New("未设置 MIHOMO_BIN，请用 make e2e 运行")
	}
	dir, err := os.MkdirTemp("", "junction-e2e-")
	if err != nil {
		return nil, err
	}
	e := &Env{Dir: dir, MihomoDir: filepath.Join(dir, "mihomo"), KernelLog: filepath.Join(dir, "mihomo.log"),
		KernelsDir: filepath.Join(dir, "kernels")}
	e.ConfigPath = filepath.Join(e.MihomoDir, "config.yaml")
	if err := os.MkdirAll(e.MihomoDir, 0o700); err != nil {
		return nil, err
	}
	if err := e.prepareKernels(mihomoBin); err != nil {
		e.Close()
		return nil, err
	}
	if err := e.startFake(); err != nil {
		e.Close()
		return nil, err
	}
	e.dns, err = startDNS()
	if err != nil {
		e.Close()
		return nil, err
	}
	e.DNSAddr = e.dns.addr()
	if err := e.StartKernel(ctx, e.CurrentMihomo()); err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}

func (e *Env) startFake() error {
	node, err := startSocks()
	if err != nil {
		return err
	}
	e.node = node
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	e.FakeAddr = ln.Addr().String()

	// 出口地区探测用例的探测接口：主机名只有经假节点才能访问，节点按目标地址认出它并自己作答。
	// 节点在处理连接时才读 answer，所以先把应答都准备好再启动它们。
	_, port, _ := net.SplitHostPort(e.FakeAddr)
	target := net.JoinHostPort(ProbeHost, port)
	e.ProbeURL = "http://" + target + "/json"
	probeAnswer := func(body string) string {
		return "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\nConnection: close\r\n\r\n" + body
	}
	if e.hk, err = startSocksWith(map[string]string{target: probeAnswer(`{"ip": "203.0.113.1", "city": "Hong Kong", "country": "HK"}`)}, false); err != nil {
		return err
	}
	if e.jp, err = startSocksWith(map[string]string{target: probeAnswer(`{"ip": "203.0.113.2", "city": "Tokyo", "country": "JP"}`)}, false); err != nil {
		return err
	}
	if e.mystery, err = startSocksWith(nil, true); err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, TargetBody)
	})
	// 假订阅：正常 / 404 / 返回网页
	mux.HandleFunc("/sub/ok", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=1024; download=2048; total=10737418240; expire=1893456000")
		fmt.Fprint(w, node.subscriptionYAML())
	})
	mux.HandleFunc("/sub/404", http.NotFound)
	// 出口地区探测用例的订阅：香港 01、日本 01 会报出地区，神秘 01 不通
	// 换了机场之后的订阅：没有日本的节点了（出口地区自动探测用例）
	mux.HandleFunc("/sub/regions-moved", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, regionsMovedYAML(e.hk.port(), e.mystery.port()))
	})
	mux.HandleFunc("/sub/regions", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, regionsYAML(e.hk.port(), e.jp.port(), e.mystery.port()))
	})
	// 远程规则集（text 格式，ipcidr）：命中本机，即假目标网站所在地址
	mux.HandleFunc("/rules/local.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "# 本机\n127.0.0.0/8\n")
	})
	mux.HandleFunc("/github/repos/", e.handleGitHub)
	mux.HandleFunc("/MetaCubeX/mihomo/releases/download/", e.handleDownload)
	mux.HandleFunc("/sub/html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!DOCTYPE html><html><body>请登录</body></html>")
	})
	// 测速地址：只要求返回 204
	mux.HandleFunc("/generate_204", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	// 不设 IdleTimeout 时 Go 会用 ReadHeaderTimeout 作空闲超时，5 秒就关掉内核复用的连接，导致内核拉取偶发 EOF
	e.fake = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute}
	go e.fake.Serve(ln)
	e.TargetURL = "http://" + net.JoinHostPort(TargetHost, port) + "/"
	e.BlockedURL = "http://" + net.JoinHostPort(BlockedHost, port) + "/"
	return nil
}

// prepareKernel 选好端口、写好内核配置；进程由 StartKernel 启动，可以停掉再启动。
func (e *Env) prepareKernel() error {
	mixed, err := freePort()
	if err != nil {
		return err
	}
	api, err := freePort()
	if err != nil {
		return err
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	e.MixedAddr = net.JoinHostPort("127.0.0.1", strconv.Itoa(mixed))
	e.KernelAPI = "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(api))
	e.KernelSecret = hex.EncodeToString(secret)

	cfg := fmt.Sprintf(`mixed-port: %d
bind-address: 127.0.0.1
allow-lan: false
external-controller: 127.0.0.1:%d
secret: %s
mode: rule
log-level: info
ipv6: false
hosts:
  %s: 127.0.0.1
  %s: 127.0.0.1
rules:
  - DOMAIN,%s,REJECT
  - MATCH,DIRECT
`, mixed, api, e.KernelSecret, TargetHost, BlockedHost, BlockedHost)
	return os.WriteFile(e.ConfigPath, []byte(cfg), 0o600)
}

// StartKernel 启动内核进程并等它就绪。StopKernel 之后可以用同一个二进制再启动，端口、secret 和配置都不变。
func (e *Env) StartKernel(ctx context.Context, bin string) error {
	if fileMissing(e.ConfigPath) {
		if err := e.prepareKernel(); err != nil {
			return err
		}
	}
	logf, err := os.OpenFile(e.KernelLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	e.kernel = exec.Command(bin, "-d", e.MihomoDir, "-f", e.ConfigPath)
	e.kernel.Stdout, e.kernel.Stderr = logf, logf
	if err := e.kernel.Start(); err != nil {
		logf.Close()
		return fmt.Errorf("启动 mihomo 失败：%w", err)
	}
	e.done = make(chan error, 1)
	go func() { e.done <- e.kernel.Wait(); logf.Close() }()
	return e.waitKernel(ctx)
}

// StopKernel 结束内核进程（模拟内核崩溃或被停掉）：之后内核 API 和代理端口都不通，直到再次 StartKernel。
func (e *Env) StopKernel() {
	if !e.KernelRunning() {
		return
	}
	e.kernel.Process.Kill()
	<-e.done
	e.kernel, e.frozen = nil, false
}

// FreezeKernel 暂停内核进程（SIGSTOP）：进程还在，但 API 和代理端口都不再应答，模拟“进程在运行但不响应”。
func (e *Env) FreezeKernel() error {
	if !e.KernelRunning() {
		return errors.New("内核没有在运行")
	}
	if err := e.kernel.Process.Signal(syscall.SIGSTOP); err != nil {
		return err
	}
	e.frozen = true
	return nil
}

func (e *Env) KernelFrozen() bool { return e.frozen }

func (e *Env) KernelRunning() bool { return e.kernel != nil }

func fileMissing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

// API 就绪时转发可能还没开始（启动初期请求会被直接断开），所以还要经 mixed 端口探测一次假服务器。
func (e *Env) waitKernel(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{Timeout: time.Second}
	proxyURL := &url.URL{Scheme: "http", Host: e.MixedAddr}
	proxied := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	for {
		if e.ok(ctx, client, e.KernelAPI+"/version") && e.ok(ctx, proxied, "http://"+e.FakeAddr+"/") {
			return nil
		}
		select {
		case err := <-e.done:
			e.done <- err
			return fmt.Errorf("mihomo 提前退出：%v，日志见 %s", err, e.KernelLog)
		case <-ctx.Done():
			return fmt.Errorf("等待 mihomo 就绪超时，日志见 %s", e.KernelLog)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (e *Env) ok(ctx context.Context, c *http.Client, u string) bool {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Authorization", "Bearer "+e.KernelSecret)
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// SubURL 是假订阅的地址，path 取 ok / 404 / html。
func (e *Env) SubURL(path string) string { return "http://" + e.FakeAddr + "/sub/" + path }

// TestURL 是测速用的地址（返回 204）；用例把它填成分组的测速地址，环境不访问外网。
func (e *Env) TestURL() string { return "http://" + e.FakeAddr + "/generate_204" }

// SubRegionsURL 是出口地区探测用例的订阅地址（香港 01、日本 01、神秘 01 三个节点）。
func (e *Env) SubRegionsURL() string { return "http://" + e.FakeAddr + "/sub/regions" }

// SubRegionsMovedURL 是“换了机场”之后的订阅地址：只有香港 01、神秘 01。
func (e *Env) SubRegionsMovedURL() string { return "http://" + e.FakeAddr + "/sub/regions-moved" }

// RuleSetURL 是假远程规则集（ipcidr，text 格式，包含 127.0.0.0/8）的地址。
func (e *Env) RuleSetURL() string { return "http://" + e.FakeAddr + "/rules/local.txt" }

// NodeHits 是经过订阅节点的连接数。
func (e *Env) NodeHits() int64 { return e.node.hits.Load() }

// Close 停止全部进程并删除临时目录；需要保留日志时先读取 KernelLog。
func (e *Env) Close() {
	if e.dns != nil {
		e.dns.pc.Close()
	}
	if e.kernel != nil && e.kernel.Process != nil {
		e.kernel.Process.Kill()
		<-e.done
	}
	for _, n := range []*socksNode{e.node, e.hk, e.jp, e.mystery} {
		if n != nil {
			n.ln.Close()
		}
	}
	if e.fake != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		e.fake.Shutdown(ctx)
		cancel()
	}
	os.RemoveAll(e.Dir)
}

// freePort 找一个 TCP 和 UDP 都空闲的本机端口：mixed 端口和 DNS 监听两者都要绑，只查 TCP 会偶发撞上被占用的 UDP 端口。
func freePort() (int, error) {
	for range 100 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := ln.Addr().(*net.TCPAddr).Port
		pc, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		ln.Close()
		if err != nil {
			continue
		}
		pc.Close()
		return port, nil
	}
	return 0, errors.New("找不到 TCP 和 UDP 都空闲的端口")
}
