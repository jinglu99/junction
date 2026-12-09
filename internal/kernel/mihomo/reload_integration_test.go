//go:build integration

package mihomo

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

type liveKernel struct {
	t      *testing.T
	bin    string
	dir    string
	api    string
	opt    kernel.RenderOptions
	cmd    *exec.Cmd
	done   chan error
	client *Client
}

// freePort 找一个 TCP 和 UDP 都空闲的本机端口。mixed 端口两者都要监听，只查 TCP 会偶发撞上被别的进程占用的 UDP 端口，
// 那时内核起不了代理端口（日志里是 bind: address already in use）。
func freePort(t *testing.T) int {
	t.Helper()
	for range 100 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		pc, err := net.ListenPacket("udp", fmt.Sprintf("127.0.0.1:%d", port))
		ln.Close()
		if err != nil {
			continue
		}
		pc.Close()
		return port
	}
	t.Fatal("找不到 TCP 和 UDP 都空闲的端口")
	return 0
}

func startKernel(t *testing.T, s model.Snapshot) *liveKernel {
	t.Helper()
	bin := os.Getenv("MIHOMO_BIN")
	if bin == "" {
		t.Fatal("未设置 MIHOMO_BIN")
	}
	port := freePort(t)
	k := &liveKernel{t: t, bin: bin, dir: t.TempDir(),
		api: fmt.Sprintf("http://127.0.0.1:%d", port),
		opt: kernel.RenderOptions{Controller: fmt.Sprintf("127.0.0.1:%d", port), Secret: "itest", ManagerUID: 990}}
	k.client = &Client{BaseURL: k.api, Secret: "itest"}
	path := k.write(s, "config.yaml")
	k.start(path, s.BaseSettings.MixedPort)
	t.Cleanup(k.stop)
	return k
}

func (k *liveKernel) write(s model.Snapshot, name string) string {
	k.t.Helper()
	r, err := Render(s, k.opt)
	if err != nil {
		k.t.Fatal(err)
	}
	path := filepath.Join(k.dir, name)
	if err := os.WriteFile(path, r.Config, 0o600); err != nil {
		k.t.Fatal(err)
	}
	return path
}

func (k *liveKernel) start(path string, mixedPort int) {
	k.t.Helper()
	logPath := filepath.Join(k.dir, "mihomo.log")
	// 日志是追加写的：重启后上一次的日志还在，就绪判断只能看这一次启动之后新写的部分
	var logFrom int64
	if st, err := os.Stat(logPath); err == nil {
		logFrom = st.Size()
	}
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		k.t.Fatal(err)
	}
	k.cmd = exec.Command(k.bin, "-d", k.dir, "-f", path)
	k.cmd.Stdout, k.cmd.Stderr = logf, logf
	if err := k.cmd.Start(); err != nil {
		k.t.Fatal(err)
	}
	k.done = make(chan error, 1)
	go func() { k.done <- k.cmd.Wait(); logf.Close() }()
	// 内核的 API 先于配置应用完成就能应答，这段时间里经代理端口的连接会被直接关闭，只等 API 不够：
	// 还要经代理端口发一次请求，隧道里有应答，或者内核日志里出现了这条连接的匹配记录（兜底规则可能拒绝它）才算就绪。
	target := strings.TrimPrefix(k.api, "http://")
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, apiErr := k.client.Version(context.Background())
		fresh := k.log()[logFrom:]
		if apiErr == nil && (probeForwarding(fmt.Sprintf("127.0.0.1:%d", mixedPort), target) == nil || strings.Contains(fresh, " --> "+target+" ")) {
			return
		}
		if time.Now().After(deadline) {
			k.t.Fatalf("mihomo 未就绪（API：%v），日志：\n%s", apiErr, k.log()[logFrom:])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// probeForwarding 经内核的代理端口 CONNECT 到 target，再在隧道里发一个 HTTP 请求，收到应答说明内核在转发。
// 目标用内核自己的 API 端口：一定在监听，没带 secret 也会回 401，任何 HTTP 应答都能证明转发正常。
func probeForwarding(proxy, target string) error {
	conn, err := net.DialTimeout("tcp", proxy, time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	br := bufio.NewReader(conn)
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return err
	}
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("CONNECT 返回 %d", resp.StatusCode)
	}
	if _, err := fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: "+target+"\r\nConnection: close\r\n\r\n"); err != nil {
		return err
	}
	if _, err := http.ReadResponse(br, nil); err != nil {
		return fmt.Errorf("隧道里没有应答：%w", err)
	}
	return nil
}

// stop 像 systemd 一样先发 SIGTERM，让内核把选择等状态写进 cache.db；超时再强制结束。
func (k *liveKernel) stop() {
	if k.cmd == nil || k.cmd.Process == nil || k.exited() {
		return
	}
	k.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case err := <-k.done:
		k.done <- err
	case <-time.After(5 * time.Second):
		k.cmd.Process.Kill()
	}
}

func (k *liveKernel) exited() bool {
	select {
	case err := <-k.done:
		k.done <- err
		return true
	default:
		return false
	}
}

func (k *liveKernel) log() string {
	b, _ := os.ReadFile(filepath.Join(k.dir, "mihomo.log"))
	return string(b)
}

func (k *liveKernel) get(path string, v any) {
	k.t.Helper()
	data, err := k.client.do(context.Background(), http.MethodGet, path, nil)
	if err != nil {
		k.t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		k.t.Fatal(err)
	}
}

// dumpState 在断言失败时输出排查偶发问题要用的现场：内核是否还在、它的日志、以及 /connections 里来自这个本地地址的连接。
func dumpState(t *testing.T, k *liveKernel, local string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if v, err := k.client.Version(ctx); err != nil {
		t.Logf("现场：内核 API 不通（%v）", err)
	} else {
		t.Logf("现场：内核 %s 仍在运行", v)
	}
	t.Logf("现场：内核日志：\n%s", k.log())
	data, err := k.client.do(ctx, http.MethodGet, "/connections", nil)
	if err != nil {
		t.Logf("现场：读取 /connections 失败：%v", err)
		return
	}
	var all struct {
		Connections []struct {
			ID       string `json:"id"`
			Metadata struct {
				SourceIP   string `json:"sourceIP"`
				SourcePort any    `json:"sourcePort"`
			} `json:"metadata"`
			Rule     string   `json:"rule"`
			Chains   []string `json:"chains"`
			Start    string   `json:"start"`
			Upload   int64    `json:"upload"`
			Download int64    `json:"download"`
		} `json:"connections"`
	}
	if err := json.Unmarshal(data, &all); err != nil {
		t.Logf("现场：/connections 解析失败：%v", err)
		return
	}
	_, port, _ := net.SplitHostPort(local)
	mine := []string{}
	for _, c := range all.Connections {
		if fmt.Sprint(c.Metadata.SourcePort) == port {
			b, _ := json.Marshal(c)
			mine = append(mine, string(b))
		}
	}
	t.Logf("现场：内核里登记着 %d 条连接，其中来自 %s 的 %d 条：%s", len(all.Connections), local, len(mine), strings.Join(mine, " "))
}

func baseSnapshot(t *testing.T, mixedPort int) model.Snapshot {
	s := model.Snapshot{
		Groups: []model.Group{{ID: "g", Name: "选择", Type: model.GroupSelect, Members: []string{"DIRECT", "REJECT"}}},
		Rules: []model.Rule{
			{ID: "r1", Order: 0, Type: model.RuleDomain, Value: "a.test", Target: "DIRECT", Enabled: true},
			{ID: "m", Order: 1, Type: model.RuleMatch, Target: "g", Enabled: true},
		},
	}
	s.BaseSettings = load(t, "minimal.json").BaseSettings
	s.BaseSettings.MixedPort = mixedPort
	return s
}

func TestHotReloadAppliesRules(t *testing.T) {
	s := baseSnapshot(t, freePort(t))
	k := startKernel(t, s)

	s.Rules = append(s.Rules[:1], model.Rule{ID: "r2", Order: 1, Type: model.RuleDomainSuffix, Value: "b.test", Target: "REJECT", Enabled: true}, s.Rules[1])
	s.Rules[2].Order = 2
	path := k.write(s, "config-2.yaml")
	if err := k.client.Reload(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	var rules struct {
		Rules []struct{ Type, Payload, Proxy string }
	}
	k.get("/rules", &rules)
	var got []string
	for _, r := range rules.Rules {
		got = append(got, r.Type+","+r.Payload+","+r.Proxy)
	}
	want := "Domain,a.test,DIRECT;DomainSuffix,b.test,REJECT;Match,,选择"
	if strings.Join(got, ";") != want {
		t.Errorf("热加载后规则 = %v，期望 %s", got, want)
	}
}

// T1：热加载的耗时，以及经代理建立的长连接在热加载后是否还能用。结果写入日志供记录。
func TestHotReloadKeepsConnections(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go io.Copy(c, c)
		}
	}()

	mixed := freePort(t)
	s := baseSnapshot(t, mixed)
	s.Rules[1].Target = "DIRECT"
	k := startKernel(t, s)

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", mixed))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", echo.Addr(), echo.Addr())
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT 失败：%v %v", resp, err)
	}
	roundTrip := func() error {
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write([]byte("ping\n")); err != nil {
			return err
		}
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if line != "ping\n" {
			return fmt.Errorf("回显 %q", line)
		}
		return nil
	}
	if err := roundTrip(); err != nil {
		dumpState(t, k, conn.LocalAddr().String())
		t.Fatal(err)
	}

	s.Rules[0].Value = "changed.test"
	path := k.write(s, "config-2.yaml")
	start := time.Now()
	if err := k.client.Reload(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	err = roundTrip()
	t.Logf("T1：PUT /configs 耗时 %s；热加载后已有长连接%s", elapsed.Round(time.Millisecond), map[bool]string{true: "仍可用", false: "已断开（" + fmt.Sprint(err) + "）"}[err == nil])
	if err != nil {
		t.Errorf("热加载后已有连接断开：%v", err)
		dumpState(t, k, conn.LocalAddr().String())
	}
}

// T4：手动选择的节点在热加载和重启后是否保留（profile.store-selected）。
func TestStoreSelected(t *testing.T) {
	s := baseSnapshot(t, freePort(t))
	k := startKernel(t, s)
	selected := func() string {
		var g struct{ Now string }
		k.get("/proxies/"+url.PathEscape("选择"), &g)
		return g.Now
	}
	if _, err := k.client.do(context.Background(), http.MethodPut, "/proxies/"+url.PathEscape("选择"), map[string]string{"name": "REJECT"}); err != nil {
		t.Fatal(err)
	}
	if got := selected(); got != "REJECT" {
		t.Fatalf("切换后 = %q", got)
	}

	s.Rules[0].Value = "changed.test"
	path := k.write(s, "config-2.yaml")
	if err := k.client.Reload(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	afterReload := selected()

	k.stop()
	k.start(path, s.BaseSettings.MixedPort)
	afterRestart := selected()
	t.Logf("T4：热加载后选择 = %s，重启后选择 = %s", afterReload, afterRestart)
	if afterReload != "REJECT" || afterRestart != "REJECT" {
		t.Errorf("选择未保留：热加载后 %s，重启后 %s", afterReload, afterRestart)
	}
}

// T6（部分）：改 mixed-port 经热加载是否生效。
func TestHotReloadMixedPort(t *testing.T) {
	oldPort, newPort := freePort(t), freePort(t)
	s := baseSnapshot(t, oldPort)
	k := startKernel(t, s)
	s.BaseSettings.MixedPort = newPort
	if err := k.client.Reload(context.Background(), k.write(s, "config-2.yaml")); err != nil {
		t.Fatal(err)
	}
	listening := func(p int) bool {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", p), time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	time.Sleep(200 * time.Millisecond)
	t.Logf("T6：热加载改 mixed-port 后，新端口监听=%v，旧端口监听=%v", listening(newPort), listening(oldPort))
	if !listening(newPort) || listening(oldPort) {
		t.Error("mixed-port 未经热加载生效")
	}
}

// 分组 filter 写了非法正则时 -t 会 panic；确认热加载同样的配置是否会让运行中的内核崩溃。
func TestHotReloadBadGroupFilter(t *testing.T) {
	target := httptestServer(t)
	mixed := freePort(t)
	s := baseSnapshot(t, mixed)
	s.Rules[1].Target = "DIRECT"
	k := startKernel(t, s)
	proxied := func() error {
		pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixed))
		c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
		resp, err := c.Get(target)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil
	}
	if err := proxied(); err != nil {
		t.Fatalf("热加载前代理不通：%v", err)
	}
	s.Groups[0].Filter = "(abc"
	err := k.client.Reload(context.Background(), k.write(s, "config-bad.yaml"))
	time.Sleep(500 * time.Millisecond)
	crashed := k.exited()
	t.Logf("分组非法正则热加载：PUT 返回 %v；内核%s", err, map[bool]string{true: "已崩溃退出", false: "仍在运行"}[crashed])
	if crashed {
		t.Fatalf("内核崩溃，日志末尾：\n%s", tail(k.log(), 5))
	}
	// 内核没崩时，确认它仍按旧配置工作，没有只应用一半。
	var rules struct{ Rules []struct{ Payload string } }
	k.get("/rules", &rules)
	var g struct{ All []string }
	k.get("/proxies/"+url.PathEscape("选择"), &g)
	perr := proxied()
	t.Logf("失败后规则 %v，分组成员 %v，经代理请求：%v", rules.Rules, g.All, map[bool]any{true: "正常", false: perr}[perr == nil])
	if perr != nil {
		t.Errorf("失败的热加载后转发不通：%v", perr)
	}
	if len(rules.Rules) != 2 || rules.Rules[0].Payload != "a.test" || len(g.All) != 2 {
		t.Errorf("失败的热加载改动了运行中的配置")
	}
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func httptestServer(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return "http://" + ln.Addr().String() + "/"
}

// T1（订阅缓存场景）：新增订阅时，缓存文件已写好与没有缓存两种情况下热加载的耗时。
// 没有缓存时内核要在热加载过程中联网拉取订阅（此时隧道暂停、拒绝新连接），订阅服务器慢就会拖长整个热加载。
func TestHotReloadProviderCache(t *testing.T) {
	const delay = 2 * time.Second
	slowSub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		w.Write([]byte("proxies:\n  - {name: n1, type: socks5, server: 127.0.0.1, port: 1}\n"))
	}))
	defer slowSub.Close()
	cases := []struct {
		name      string
		withCache bool
	}{{"已写缓存", true}, {"没有缓存", false}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := baseSnapshot(t, freePort(t))
			k := startKernel(t, s)
			s.Subscriptions = []model.Subscription{{ID: "s1", Name: "慢订阅", URL: slowSub.URL + "/sub", Interval: 3600, Enabled: true}}
			s.Groups[0].Providers = []string{"s1"}
			if c.withCache {
				dir := filepath.Join(k.dir, "providers", "proxy")
				os.MkdirAll(dir, 0o700)
				os.WriteFile(filepath.Join(dir, "s1.yaml"), []byte("proxies:\n  - {name: n1, type: socks5, server: 127.0.0.1, port: 1}\n"), 0o600)
			}
			path := k.write(s, "config-2.yaml")
			start := time.Now()
			if err := k.client.Reload(context.Background(), path); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			t.Logf("T1：%s，热加载耗时 %s", c.name, elapsed.Round(time.Millisecond))
			if c.withCache && elapsed >= delay {
				t.Errorf("已写缓存时热加载不应等待订阅服务器：%s", elapsed)
			}
			if !c.withCache && elapsed < delay {
				t.Errorf("没有缓存时热加载没有等待订阅服务器（%s）：内核行为与 docs/design/measurements.md 里 T1 的结论不同，需复核", elapsed)
			}
		})
	}
}
