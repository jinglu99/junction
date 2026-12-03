package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/dialer"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// fakeMatcher 在真实的 mihomo 适配器上换掉 RuleMatch（对应哪条规则的判断用真的实现），记下传给它的地址和端口。
type fakeMatcher struct {
	mihomo.Adapter
	result kernel.RuleMatch
	err    error
	target string
	port   int
}

func (f *fakeMatcher) RuleMatch(_ context.Context, target string, port int, _ kernel.Dial) (kernel.RuleMatch, error) {
	f.target, f.port = target, port
	return f.result, f.err
}

func ruleTestSnap() model.Snapshot {
	return model.Snapshot{
		Groups: []model.Group{{ID: "g1", Name: "代理", Type: model.GroupSelect, Members: []string{"DIRECT"}}},
		Rules: []model.Rule{
			{ID: "r1", Order: 1, Type: model.RuleDomain, Value: "a.com", Target: "g1", Enabled: true},
			{ID: "r2", Order: 2, Type: model.RuleDomainSuffix, Value: "b.com", Target: "DIRECT", Enabled: false},
			{ID: "r3", Order: 3, Type: model.RuleDstPort, Value: "853", Target: model.Reject, Enabled: true},
			{ID: "r4", Order: 4, Type: model.RuleMatch, Target: "DIRECT", Enabled: true},
		},
		BaseSettings: model.BaseSettings{MixedPort: 7890, LogLevel: "info",
			DNS: model.DNS{Listen: "0.0.0.0:53", Mode: "redir-host", Nameservers: []string{"223.5.5.5"}}, TUN: model.TUN{Stack: "system"}},
	}
}

// ruleEnv 是装好假内核的管理服务：ruleTestSnap 已应用为版本 #1，已登录。
type ruleEnv struct {
	*env
	applier *apply.Applier
	port    int // 内核实际监听的代理端口
	perr    error
}

func newRuleEnv(t *testing.T) *ruleEnv {
	t.Helper()
	return newEnvFor(t, &fakeMatcher{}, ruleTestSnap(), nil)
}

// newEnvFor 搭一个管理服务：工作副本是 snap 并已应用为版本 #1，内核是 k，tune 可以再改服务参数。
func newEnvFor(t *testing.T, k kernel.Adapter, snap model.Snapshot, tune func(*Server)) *ruleEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "junction.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.SaveWorking(context.Background(), snap, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordApplied(context.Background(), store.Revision{CreatedAt: 1, Message: "初始配置", Snapshot: snap, Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword(context.Background(), st, "secret-pw"); err != nil {
		t.Fatal(err)
	}
	r := &ruleEnv{port: 7890}
	r.applier = &apply.Applier{Store: st, Kernel: k, ConfigPath: filepath.Join(dir, "config.yaml")}
	s := &Server{Store: st, Dialer: dialer.Direct(), Applier: r.applier,
		MixedPort: func(context.Context) (int, error) { return r.port, r.perr }}
	if tune != nil {
		tune(s)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	r.env = &env{t: t, srv: srv, st: st, c: &http.Client{Jar: jar}}
	return r
}

func (r *ruleEnv) setKernel(k kernel.Adapter) { r.applier.Kernel = k }

// test 发一次命中测试请求，返回状态码、解析出的结果和原始响应。
func (r *ruleEnv) test(body map[string]any) (int, ruleTestResp, []byte) {
	r.t.Helper()
	code, b := r.do("POST", "/api/rules/test", body)
	var out ruleTestResp
	json.Unmarshal(b, &out)
	return code, out, b
}

func TestRuleTarget(t *testing.T) {
	cases := []struct {
		host   string
		port   int
		h      string
		p      int
		errMsg string
	}{
		{host: "api.anthropic.com", h: "api.anthropic.com", p: 443},
		{host: " api.anthropic.com ", port: 8443, h: "api.anthropic.com", p: 8443},
		{host: "1.2.3.4", h: "1.2.3.4", p: 443},
		{host: "::1", port: 53, h: "::1", p: 53},
		{host: "[2001:db8::1]", h: "2001:db8::1", p: 443},
		{host: "example.com.", h: "example.com.", p: 443},
		{host: "xn--fsq.com", h: "xn--fsq.com", p: 443},
		{errMsg: "请输入要测试的域名或 IP"},
		{host: "   ", errMsg: "请输入要测试的域名或 IP"},
		{host: "https://a.com", errMsg: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"},
		{host: "a.com/path", errMsg: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"},
		{host: "a.com:443", errMsg: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"},
		{host: "a b.com", errMsg: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"},
		{host: "-a.com", errMsg: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"},
		{host: "a..com", errMsg: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"},
		{host: "[::1", errMsg: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"},
		{host: "a.com", port: 70000, errMsg: "端口应在 1–65535 之间"},
		{host: "a.com", port: -1, errMsg: "端口应在 1–65535 之间"},
	}
	for _, c := range cases {
		h, p, e := ruleTarget(c.host, c.port)
		if c.errMsg != "" {
			if e == nil || e.Message != c.errMsg || e.Code != "invalid" {
				t.Errorf("ruleTarget(%q, %d) 应报 %q，得到 %v", c.host, c.port, c.errMsg, e)
			}
			continue
		}
		if e != nil || h != c.h || p != c.p {
			t.Errorf("ruleTarget(%q, %d) = %q, %d, %v，应为 %q, %d", c.host, c.port, h, p, e, c.h, c.p)
		}
	}
}

func TestTestRule(t *testing.T) {
	t.Run("命中的规则对应到已应用配置里的规则：跳过停用的，序号与页面一致", func(t *testing.T) {
		cases := []struct {
			m       kernel.RuleMatch
			matched *matchedRule
		}{
			{kernel.RuleMatch{State: kernel.MatchRejected, Rule: "DstPort", Payload: "853", Chains: []string{}},
				&matchedRule{ID: "r3", Order: 3, Type: "DST-PORT", Value: "853", Target: "REJECT"}},
			{kernel.RuleMatch{State: kernel.MatchConnected, Rule: "Match", Chains: []string{"DIRECT"}},
				&matchedRule{ID: "r4", Order: 4, Type: "MATCH", Value: "", Target: "DIRECT"}},
			{kernel.RuleMatch{State: kernel.MatchConnected, Rule: "Domain", Payload: "a.com", Chains: []string{"DIRECT", "代理"}},
				&matchedRule{ID: "r1", Order: 1, Type: "DOMAIN", Value: "a.com", Target: "代理"}},
			// 停用的规则不渲染，内核里没有它
			{kernel.RuleMatch{State: kernel.MatchConnected, Rule: "DomainSuffix", Payload: "b.com", Chains: []string{}}, nil},
			// 全局模式没有经过规则
			{kernel.RuleMatch{State: kernel.MatchConnected, Chains: []string{"GLOBAL"}}, nil},
		}
		r := newRuleEnv(t)
		m := &fakeMatcher{}
		r.setKernel(m)
		r.login()
		for _, c := range cases {
			m.result = c.m
			code, got, b := r.test(map[string]any{"host": "a.com"})
			if code != 200 {
				t.Fatalf("HTTP %d %s", code, b)
			}
			if !reflect.DeepEqual(got.Matched, c.matched) || !reflect.DeepEqual(got.RuleMatch, c.m) {
				t.Errorf("%+v\n得到 %+v\n应为 %v", c.m, got, c.matched)
			}
		}
	})

	t.Run("端口不填按 443，IPv6 加方括号，连的是内核实际监听的代理端口", func(t *testing.T) {
		r := newRuleEnv(t)
		m := &fakeMatcher{result: kernel.RuleMatch{State: kernel.MatchConnected, Chains: []string{}}}
		r.setKernel(m)
		r.port = 17890
		r.login()
		if code, _, b := r.test(map[string]any{"host": "a.com"}); code != 200 {
			t.Fatalf("HTTP %d %s", code, b)
		}
		if m.target != "a.com:443" {
			t.Errorf("端口不填时应按 443，内核收到 %q", m.target)
		}
		r.test(map[string]any{"host": "2001:db8::1", "port": 8443})
		if m.target != "[2001:db8::1]:8443" || m.port != 17890 {
			t.Errorf("内核收到 %q 端口 %d，应为 [2001:db8::1]:8443 端口 17890", m.target, m.port)
		}
	})

	t.Run("地址不合法、没有代理端口：422；读不到端口、内核不接受连接：502", func(t *testing.T) {
		r := newRuleEnv(t)
		m := &fakeMatcher{}
		r.setKernel(m)
		r.login()
		for _, body := range []map[string]any{{"host": ""}, {"host": "https://a.com"}, {"host": "a.com", "port": 70000}} {
			if code, _, b := r.test(body); code != 422 || !strings.Contains(string(b), "invalid") {
				t.Errorf("%v：应为 422 invalid，得到 %d %s", body, code, b)
			}
		}
		r.port = 0
		if code, _, b := r.test(map[string]any{"host": "a.com"}); code != 422 || !strings.Contains(string(b), "没有开启代理端口") {
			t.Errorf("没有代理端口时应 422，得到 %d %s", code, b)
		}
		r.port, r.perr = 7890, errors.New("内核没在运行")
		if code, _, b := r.test(map[string]any{"host": "a.com"}); code != 502 || !strings.Contains(string(b), "读不到内核的代理端口") {
			t.Errorf("读不到端口时应 502，得到 %d %s", code, b)
		}
		r.perr = nil
		m.err = errors.New("内核的代理端口没有接受这次连接（HTTP 407）")
		if code, _, b := r.test(map[string]any{"host": "a.com"}); code != 502 || !strings.Contains(string(b), "HTTP 407") {
			t.Errorf("内核不接受连接时应 502 并带原因，得到 %d %s", code, b)
		}
	})

	t.Run("内核不支持命中测试：422", func(t *testing.T) {
		r := newRuleEnv(t)
		r.setKernel(&fakeKernel{cacheDir: t.TempDir()})
		r.login()
		if code, _, b := r.test(map[string]any{"host": "a.com"}); code != 422 || !strings.Contains(string(b), "不支持规则命中测试") {
			t.Errorf("应 422，得到 %d %s", code, b)
		}
	})

	t.Run("需要登录", func(t *testing.T) {
		r := newRuleEnv(t)
		if code, _, _ := r.test(map[string]any{"host": "a.com"}); code != 401 {
			t.Errorf("未登录时应 401，得到 %d", code)
		}
	})
}
