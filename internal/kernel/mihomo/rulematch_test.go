package mihomo

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

func TestParseMatchLog(t *testing.T) {
	const src = "127.0.0.1:5000"
	cases := []struct {
		line string
		want kernel.RuleMatch
	}{
		{"[TCP] 127.0.0.1:5000 --> a.com:443 match DomainSuffix(a.com) using 代理[香港 01]",
			kernel.RuleMatch{State: "connected", Rule: "DomainSuffix", Payload: "a.com", Chains: []string{"香港 01", "代理"}}},
		{"[TCP] 127.0.0.1:5000 --> 10.0.0.1:443 match IPCIDR using DIRECT",
			kernel.RuleMatch{State: "connected", Rule: "IPCIDR", Payload: "", Chains: []string{"DIRECT"}}},
		{"[TCP] 127.0.0.1:5000 --> a.com:443 match Match using 选择[DIRECT]",
			kernel.RuleMatch{State: "connected", Rule: "Match", Payload: "", Chains: []string{"DIRECT", "选择"}}},
		{"[TCP] 127.0.0.1:5000 --> a.com:443 using GLOBAL",
			kernel.RuleMatch{State: "connected", Rule: "", Payload: "", Chains: []string{"GLOBAL"}}},
		{"[TCP] 127.0.0.1:5000(junction, uid=990) --> 1.2.3.4:443 match GeoIP(CN) using 代理[自动[香港 01]]",
			kernel.RuleMatch{State: "connected", Rule: "GeoIP", Payload: "CN", Chains: []string{"自动[香港 01]", "代理"}}},
		{"[TCP] dial REJECT (match DstPort/853) 127.0.0.1:5000 --> a.com:853 error: reject",
			kernel.RuleMatch{State: "rejected", Rule: "DstPort", Payload: "853", Chains: []string{}, Error: "reject"}},
		{"[TCP] dial 香港 01 (match GeoSite/cn) 127.0.0.1:5000 --> a.com:443 error: dial tcp 1.2.3.4:443: i/o timeout",
			kernel.RuleMatch{State: "failed", Rule: "GeoSite", Payload: "cn", Chains: []string{}, Error: "dial tcp 1.2.3.4:443: i/o timeout"}},
		{"[TCP] dial DIRECT 127.0.0.1:5000 --> a.com:443 error: dns resolve failed",
			kernel.RuleMatch{State: "failed", Rule: "", Payload: "", Chains: []string{}, Error: "dns resolve failed"}},
	}
	for _, c := range cases {
		got, ok := parseMatchLog(c.line, src)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s\n得到 %+v（ok=%v）\n应为 %+v", c.line, got, ok, c.want)
		}
	}
	// 别的连接、别的协议、不认识的行都不算
	for _, line := range []string{
		"[TCP] 127.0.0.1:5001 --> a.com:443 match Match using DIRECT",
		"[TCP] 127.0.0.1:50000 --> a.com:443 match Match using DIRECT",
		"[UDP] 127.0.0.1:5000 --> a.com:53 match Match using DIRECT",
		"[DNS] resolve a.com --> 1.2.3.4",
		"Start initial configuration complete",
	} {
		if got, ok := parseMatchLog(line, src); ok {
			t.Errorf("%q 不应被认成这条连接的记录，得到 %+v", line, got)
		}
	}
}

func TestParseChain(t *testing.T) {
	for in, want := range map[string][]string{
		"DIRECT":        {"DIRECT"},
		"代理[香港 01]":     {"香港 01", "代理"},
		"代理[自动[香港 01]]": {"自动[香港 01]", "代理"},
		"":              {""},
	} {
		if got := parseChain(in); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("parseChain(%q) = %v，应为 %v", in, got, want)
		}
	}
}

func TestMatchesRule(t *testing.T) {
	a := &Adapter{}
	yes := func(m kernel.RuleMatch, r model.Rule) {
		t.Helper()
		if !a.MatchesRule(m, r) {
			t.Errorf("%s(%s) 应对应 %s %s", m.Rule, m.Payload, r.Type, r.Value)
		}
	}
	no := func(m kernel.RuleMatch, r model.Rule) {
		t.Helper()
		if a.MatchesRule(m, r) {
			t.Errorf("%s(%s) 不应对应 %s %s", m.Rule, m.Payload, r.Type, r.Value)
		}
	}
	r := func(typ model.RuleType, value string) model.Rule {
		return model.Rule{Type: typ, Value: value, Enabled: true}
	}
	yes(kernel.RuleMatch{Rule: "DomainSuffix", Payload: "a.com"}, r(model.RuleDomainSuffix, "a.com"))
	yes(kernel.RuleMatch{Rule: "Match"}, r(model.RuleMatch, ""))
	yes(kernel.RuleMatch{Rule: "IPCIDR", Payload: "10.0.0.0/8"}, r(model.RuleIPCIDR, "10.0.0.0/8"))
	yes(kernel.RuleMatch{Rule: "IPCIDR", Payload: "2001:db8::/32"}, r(model.RuleIPCIDR6, "2001:db8::/32"))
	yes(kernel.RuleMatch{Rule: "GeoSite", Payload: "cn"}, r(model.RuleGeosite, "cn"))
	yes(kernel.RuleMatch{Rule: "ProcessName", Payload: "curl"}, r(model.RuleProcessName, "curl"))
	no(kernel.RuleMatch{Rule: "DomainSuffix", Payload: "b.com"}, r(model.RuleDomainSuffix, "a.com"))
	no(kernel.RuleMatch{Rule: "Domain", Payload: "a.com"}, r(model.RuleDomainSuffix, "a.com"))
	no(kernel.RuleMatch{Rule: "", Payload: ""}, r(model.RuleMatch, ""))
}

// matchEnv 是规则命中测试的假内核：一个 HTTP 服务同时提供 /connections 和日志 WebSocket，另有一个假的代理端口。
type matchEnv struct {
	mu    sync.Mutex
	conns []Connection
	logs  chan string
	auth  string
}

func (e *matchEnv) push(c Connection) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.conns = append(e.conns, c)
}

// start 起假内核；handle 负责处理经代理端口进来的 CONNECT（src 是管理服务这条连接在内核眼里的来源地址），返回适配器和代理端口。
func (e *matchEnv) start(t *testing.T, handle func(c net.Conn, src string)) (*Adapter, int) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/connections", func(w http.ResponseWriter, _ *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"connections": e.conns})
	})
	mux.HandleFunc("/logs", func(w http.ResponseWriter, r *http.Request) {
		e.auth = r.Header.Get("Authorization")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for line := range e.logs {
			data, _ := json.Marshal(map[string]string{"type": "info", "payload": line})
			if c.Write(r.Context(), websocket.MessageText, data) != nil {
				return
			}
		}
	})
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)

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
			go func() {
				defer c.Close()
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err == nil && req.Method == http.MethodConnect {
					handle(c, c.RemoteAddr().String())
				}
			}()
		}
	}()
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(p)
	return &Adapter{Client: &Client{BaseURL: api.URL, Secret: "itest"}}, port
}

var direct kernel.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

func portOf(addr string) string {
	_, p, _ := net.SplitHostPort(addr)
	return p
}

// holdOpen 一直读到对端关闭，用来模拟隧道一直开着。
func holdOpen(c net.Conn) { io.Copy(io.Discard, c) }

func tracked(src, host, port string) Connection {
	var c Connection
	c.Metadata.Network = "tcp"
	c.Metadata.SourceIP = "127.0.0.1"
	c.Metadata.SourcePort = portOf(src)
	c.Metadata.Host = host
	c.Metadata.DestinationPort = port
	return c
}

func TestRuleMatch(t *testing.T) {
	oldSettle, oldGrace := logSettle, closedGrace
	logSettle, closedGrace = 100*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { logSettle, closedGrace = oldSettle, oldGrace })
	ctx := context.Background()

	t.Run("连接建立：从连接表拿到规则和完整链路，测完断开", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		gone := make(chan struct{})
		a, port := e.start(t, func(c net.Conn, src string) {
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			e.logs <- "[TCP] " + src + " --> a.com:443 match DomainSuffix(a.com) using 代理[香港 01]"
			conn := tracked(src, "a.com", "443")
			conn.Rule, conn.RulePayload, conn.Chains = "DomainSuffix", "a.com", []string{"香港 01", "自动", "代理"}
			e.push(conn)
			holdOpen(c)
			close(gone)
		})
		got, err := a.RuleMatch(ctx, "a.com:443", port, direct)
		if err != nil {
			t.Fatal(err)
		}
		want := kernel.RuleMatch{State: kernel.MatchConnected, Rule: "DomainSuffix", Payload: "a.com", Chains: []string{"香港 01", "自动", "代理"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("得到 %+v，应为 %+v", got, want)
		}
		if e.auth != "Bearer itest" {
			t.Errorf("订阅日志没带 secret：%q", e.auth)
		}
		select {
		case <-gone:
		case <-time.After(3 * time.Second):
			t.Error("测完没有断开这条连接")
		}
	})

	t.Run("被规则拒绝：连接不进连接表，从日志里拿命中的规则", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, src string) {
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			e.logs <- "[TCP] dial REJECT (match DstPort/853) " + src + " --> a.com:853 error: reject"
			c.Close()
		})
		got, err := a.RuleMatch(ctx, "a.com:853", port, direct)
		if err != nil {
			t.Fatal(err)
		}
		want := kernel.RuleMatch{State: kernel.MatchRejected, Rule: "DstPort", Payload: "853", Chains: []string{}, Error: "reject"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("得到 %+v，应为 %+v", got, want)
		}
	})

	t.Run("被规则拒绝（内核把它登记成一条出口是 REJECT 的连接）：归为被拒绝", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, src string) {
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			e.logs <- "[TCP] " + src + " --> a.com:443 match DomainSuffix(a.com) using REJECT"
			conn := tracked(src, "a.com", "443")
			conn.Rule, conn.RulePayload, conn.Chains = "DomainSuffix", "a.com", []string{"REJECT"}
			e.push(conn)
			c.Close()
		})
		got, err := a.RuleMatch(ctx, "a.com:443", port, direct)
		if err != nil {
			t.Fatal(err)
		}
		want := kernel.RuleMatch{State: kernel.MatchRejected, Rule: "DomainSuffix", Payload: "a.com", Chains: []string{"REJECT"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("得到 %+v，应为 %+v", got, want)
		}
	})

	t.Run("出口拨号失败：日志里的 warning，状态是连接失败", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, src string) {
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			e.logs <- "[TCP] dial 香港 01 (match GeoSite/cn) " + src + " --> a.com:443 error: connect timeout"
			c.Close()
		})
		got, err := a.RuleMatch(ctx, "a.com:443", port, direct)
		if err != nil {
			t.Fatal(err)
		}
		want := kernel.RuleMatch{State: kernel.MatchFailed, Rule: "GeoSite", Payload: "cn", Chains: []string{}, Error: "connect timeout"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("得到 %+v，应为 %+v", got, want)
		}
	})

	t.Run("日志里有、连接表里一直没有：用日志里的结果", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, src string) {
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			e.logs <- "[TCP] " + src + " --> 1.2.3.4:443 match GeoIP(CN) using DIRECT"
			holdOpen(c)
		})
		got, err := a.RuleMatch(ctx, "1.2.3.4:443", port, direct)
		if err != nil {
			t.Fatal(err)
		}
		want := kernel.RuleMatch{State: kernel.MatchConnected, Rule: "GeoIP", Payload: "CN", Chains: []string{"DIRECT"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("得到 %+v，应为 %+v", got, want)
		}
	})

	t.Run("连接被关闭而日志里没有记录：说明原因，不报错", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, _ string) {
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			c.Close()
		})
		got, err := a.RuleMatch(ctx, "a.com:443", port, direct)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != kernel.MatchFailed || got.Rule != "" || !strings.Contains(got.Error, "日志级别") || got.Chains == nil {
			t.Errorf("得到 %+v", got)
		}
	})

	t.Run("代理端口拒绝请求、连不上、日志订阅不上：都返回错误", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, _ string) {
			fmt.Fprint(c, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
		})
		if _, err := a.RuleMatch(ctx, "a.com:443", port, direct); err == nil || !strings.Contains(err.Error(), "HTTP 407") {
			t.Errorf("代理端口返回 407 时应报错，得到 %v", err)
		}
		refused := func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("refused") }
		if _, err := a.RuleMatch(ctx, "a.com:443", port, refused); err == nil || !strings.Contains(err.Error(), "连接内核的代理端口失败") {
			t.Errorf("连不上代理端口时应报错，得到 %v", err)
		}
		bad := &Adapter{Client: &Client{BaseURL: "http://127.0.0.1:1"}}
		if _, err := bad.RuleMatch(ctx, "a.com:443", port, direct); err == nil || !strings.Contains(err.Error(), "订阅内核日志失败") {
			t.Errorf("订阅不上日志时应报错，得到 %v", err)
		}
	})

	t.Run("调用方取消时及时返回", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, _ string) {
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			holdOpen(c)
		})
		ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := a.RuleMatch(ctx, "a.com:443", port, direct)
		if err == nil || !strings.Contains(err.Error(), "测试超时") || time.Since(start) > 3*time.Second {
			t.Errorf("应在超时后立即返回超时错误，得到 %v（%s）", err, time.Since(start))
		}
	})

	t.Run("没有等到内核回应就超时：报错而不是当成被拒绝", func(t *testing.T) {
		e := &matchEnv{logs: make(chan string, 8)}
		a, port := e.start(t, func(c net.Conn, _ string) { holdOpen(c) })
		oldTimeout := matchTimeout
		matchTimeout = 400 * time.Millisecond
		t.Cleanup(func() { matchTimeout = oldTimeout })
		_, err := a.RuleMatch(ctx, "a.com:443", port, direct)
		if err == nil || !strings.Contains(err.Error(), "没有完成这次连接") {
			t.Errorf("应报超时错误，得到 %v", err)
		}
	})
}
