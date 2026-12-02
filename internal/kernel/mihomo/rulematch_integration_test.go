//go:build integration

package mihomo

import (
	"context"
	"io"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

// 真实 mihomo v1.19.34：命中测试的四种结果都读得出来——连接建立、被域名规则拒绝、被端口规则拒绝、出口拨号失败，
// 并能对应回页面上的规则。
func TestRuleMatchLive(t *testing.T) {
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
	s.Rules = []model.Rule{
		{ID: "r1", Order: 1, Type: model.RuleDomainSuffix, Value: "blocked.test", Target: model.Reject, Enabled: true},
		{ID: "r2", Order: 2, Type: model.RuleDstPort, Value: "853", Target: model.Reject, Enabled: true},
		{ID: "r3", Order: 3, Type: model.RuleIPCIDR, Value: "127.0.0.0/8", Target: model.Direct, NoResolve: true, Enabled: true},
		{ID: "m", Order: 4, Type: model.RuleMatch, Target: "g", Enabled: true},
	}
	// 域名一律解析不了：出口拨号失败的用例不依赖外网
	s.BaseSettings.DNS.Nameservers = []string{"127.0.0.1:1"}
	s.BaseSettings.DNS.BootstrapNameservers = []string{"127.0.0.1"}
	k := startKernel(t, s)
	a := &Adapter{Client: k.client}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	for _, c := range []struct {
		target string
		want   kernel.RuleMatch
		ruleID string
	}{
		{echo.Addr().String(), kernel.RuleMatch{State: kernel.MatchConnected, Rule: "IPCIDR", Payload: "127.0.0.0/8", Chains: []string{"DIRECT"}}, "r3"},
		{"127.0.0.1:853", kernel.RuleMatch{State: kernel.MatchRejected, Rule: "DstPort", Payload: "853", Chains: []string{"REJECT"}}, "r2"},
		{"a.blocked.test:443", kernel.RuleMatch{State: kernel.MatchRejected, Rule: "DomainSuffix", Payload: "blocked.test", Chains: []string{"REJECT"}}, "r1"},
		{"unresolvable.test:443", kernel.RuleMatch{State: kernel.MatchFailed, Rule: "Match", Payload: "", Chains: []string{}}, "m"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		got, err := a.RuleMatch(ctx, c.target, mixed, dial)
		cancel()
		if err != nil {
			t.Errorf("%s：%v", c.target, err)
			continue
		}
		if got.State != c.want.State || got.Rule != c.want.Rule || got.Payload != c.want.Payload || !reflect.DeepEqual(got.Chains, c.want.Chains) {
			t.Errorf("%s\n得到 %+v\n应为 %+v（Error 可以不同）", c.target, got, c.want)
			continue
		}
		if c.want.State == kernel.MatchFailed && got.Error == "" {
			t.Errorf("%s：失败或被拒绝时应带原因，得到 %+v", c.target, got)
		}
		var matched string
		for _, r := range s.Rules {
			if a.MatchesRule(got, r) {
				matched = r.ID
				break
			}
		}
		if matched != c.ruleID {
			t.Errorf("%s：对应到规则 %q，应为 %q", c.target, matched, c.ruleID)
		}
	}
}
