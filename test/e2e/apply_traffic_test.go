//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/test/e2e/harness"
)

type applyEnv struct {
	env *harness.Env
	st  *store.Store
	a   *apply.Applier
}

func newApplyEnv(t *testing.T) applyEnv {
	t.Helper()
	env := startEnv(t)
	st, err := store.Open(context.Background(), filepath.Join(env.Dir, "junction.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	u, _ := url.Parse(env.KernelAPI)
	_, port, _ := net.SplitHostPort(env.MixedAddr)
	mixed, _ := strconv.Atoi(port)
	s := model.Snapshot{
		Rules: []model.Rule{
			{ID: "r-var", Order: 0, Type: model.RuleIPCIDR, Value: "10.255.0.0/24", Target: model.Reject, NoResolve: true, Enabled: true},
			{ID: "r-match", Order: 1, Type: model.RuleMatch, Target: model.Direct, Enabled: true},
		},
		BaseSettings: model.BaseSettings{MixedPort: mixed, LogLevel: "info",
			DNS: model.DNS{Listen: net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t))), Mode: "redir-host",
				Nameservers: []string{"127.0.0.1"}, BootstrapNameservers: []string{"127.0.0.1"}},
			TUN: model.TUN{Stack: "system"}},
	}
	if _, err := st.SaveWorking(context.Background(), s, 0); err != nil {
		t.Fatal(err)
	}
	a := &apply.Applier{
		Store: st,
		Kernel: &mihomo.Adapter{
			Validator: mihomo.Validator{Bin: os.Getenv("MIHOMO_BIN"), DataDir: env.Dir},
			Client:    &mihomo.Client{BaseURL: env.KernelAPI, Secret: env.KernelSecret},
		},
		ConfigPath: filepath.Join(env.Dir, "config.yaml"),
		Render:     kernel.RenderOptions{Controller: u.Host, Secret: env.KernelSecret},
	}
	return applyEnv{env: env, st: st, a: a}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func (e applyEnv) setRule(t *testing.T, value string, target string) {
	t.Helper()
	w, err := e.st.Working(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w.Snapshot.Rules[0].Value = value
	w.Snapshot.Rules[0].Target = target
	if _, err := e.st.SaveWorking(context.Background(), w.Snapshot, w.Version); err != nil {
		t.Fatal(err)
	}
}

func get(c *http.Client, u string) error {
	resp, err := c.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != harness.TargetBody {
		return fmt.Errorf("status=%d body=%q", resp.StatusCode, body)
	}
	return nil
}

// timedKernel 记录每次热加载（PUT /configs）的耗时，即内核暂停接受新连接的时长。
type timedKernel struct {
	*mihomo.Adapter
	mu    sync.Mutex
	spent []time.Duration
}

func (k *timedKernel) Apply(ctx context.Context, path string) error {
	start := time.Now()
	err := k.Adapter.Apply(ctx, path)
	k.mu.Lock()
	k.spent = append(k.spent, time.Since(start))
	k.mu.Unlock()
	return err
}

// tunnel 经 CONNECT 建一条长连接，之后在这条连接上反复发 HTTP 请求。
type tunnel struct {
	conn net.Conn
	r    *bufio.Reader
	host string
}

func dialTunnel(t *testing.T, mixed, target string) *tunnel {
	t.Helper()
	c, err := net.DialTimeout("tcp", mixed, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT 失败：%v %v", resp, err)
	}
	return &tunnel{conn: c, r: r, host: target}
}

func (tn *tunnel) get() error {
	tn.conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(tn.conn, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", tn.host); err != nil {
		return err
	}
	resp, err := http.ReadResponse(tn.r, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != harness.TargetBody {
		return fmt.Errorf("status=%d body=%q", resp.StatusCode, body)
	}
	return nil
}

// 连续应用 20 次规则修改，期间每 10 ms 在已建立的长连接上请求一次，一次都不能失败（设计文档第 19 节“改规则不中断”）。
// 热加载期间 mihomo 会关闭新建的连接（见设计文档第 17 节），新连接的失败次数只记录不断言。
func TestApplyKeepsTraffic(t *testing.T) {
	e := newApplyEnv(t)
	tk := &timedKernel{Adapter: e.a.Kernel.(*mihomo.Adapter)}
	e.a.Kernel = tk
	if _, err := e.a.Apply(context.Background(), "初始", nil); err != nil {
		t.Fatal(err)
	}
	target := "http://" + e.env.FakeAddr + "/"
	pu, _ := url.Parse("http://" + e.env.MixedAddr)
	fresh := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}}
	tn := dialTunnel(t, e.env.MixedAddr, e.env.FakeAddr)

	var total, failed, freshTotal, freshFailed atomic.Int64
	var firstErr atomic.Value
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
			total.Add(1)
			if err := tn.get(); err != nil {
				failed.Add(1)
				firstErr.CompareAndSwap(nil, err.Error())
			}
			freshTotal.Add(1)
			if get(fresh, target) != nil {
				freshFailed.Add(1)
			}
		}
	}()

	for i := 1; i <= 20; i++ {
		e.setRule(t, fmt.Sprintf("10.255.%d.0/24", i), model.Reject)
		res, err := e.a.Apply(context.Background(), fmt.Sprintf("第 %d 次", i), nil)
		if err != nil || res.Revision == nil {
			t.Fatalf("第 %d 次应用：%v", i, err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	close(stop)
	<-done

	var maxSpent time.Duration
	for _, d := range tk.spent {
		maxSpent = max(maxSpent, d)
	}
	t.Logf("长连接请求 %d 次，失败 %d 次；新连接请求 %d 次，失败 %d 次；热加载 %d 次，最长 %s",
		total.Load(), failed.Load(), freshTotal.Load(), freshFailed.Load(), len(tk.spent), maxSpent)
	if failed.Load() > 0 || total.Load() < 20 {
		t.Fatalf("长连接请求 %d 次，失败 %d 次，首个错误：%v", total.Load(), failed.Load(), firstErr.Load())
	}
	if err := get(fresh, target); err != nil {
		t.Fatalf("应用结束后新连接应可用：%v", err)
	}
	st, _ := e.st.State(context.Background())
	if st.AppliedRevisionID != 21 {
		t.Errorf("已应用版本 = %d，期望 21", st.AppliedRevisionID)
	}
}

// 应用后流量按新规则走；坏规则定位到条目，运行中的配置不受影响。
func TestApplyRuleTakesEffectAndBadRuleIsLocated(t *testing.T) {
	e := newApplyEnv(t)
	target := "http://" + e.env.FakeAddr + "/"
	client := proxyClient(t, e.env)
	if _, err := e.a.Apply(context.Background(), "初始", nil); err != nil {
		t.Fatal(err)
	}
	if err := get(client, target); err != nil {
		t.Fatalf("初始应可访问：%v", err)
	}

	e.setRule(t, "127.0.0.1/32", model.Reject)
	if _, err := e.a.Apply(context.Background(), "拦截本机", nil); err != nil {
		t.Fatal(err)
	}
	if err := get(client, target); err == nil {
		t.Fatal("命中 REJECT 后仍可访问")
	}

	e.setRule(t, "not-a-cidr", model.Direct)
	_, err := e.a.Apply(context.Background(), "坏规则", nil)
	var inv *apply.InvalidError
	if !errors.As(err, &inv) || len(inv.Errors) == 0 || inv.Errors[0].ID != "r-var" {
		t.Fatalf("坏规则应定位到 r-var：%v", err)
	}
	if err := get(client, target); err == nil {
		t.Fatal("校验失败后运行中的配置应保持（仍拦截）")
	}

	e.setRule(t, "10.0.0.0/8", model.Reject)
	if _, err := e.a.Apply(context.Background(), "修正", nil); err != nil {
		t.Fatal(err)
	}
	if err := get(client, target); err != nil {
		t.Fatalf("修正后应可访问：%v", err)
	}
}
