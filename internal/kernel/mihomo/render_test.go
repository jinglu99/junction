package mihomo

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

var update = flag.Bool("update", false, "更新 golden 文件")

var opts = kernel.RenderOptions{Controller: "127.0.0.1:9090", Secret: "s3cr3t-value", ManagerUID: 990}

func load(t *testing.T, name string) model.Snapshot {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var s model.Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func render(t *testing.T, s model.Snapshot, o kernel.RenderOptions) kernel.RenderResult {
	t.Helper()
	r, err := Render(s, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

var homeNode = map[string]any{"name": "家里（回家）", "type": "ss", "server": "home.example.com", "port": 8388,
	"cipher": "2022-blake3-aes-128-gcm", "password": "MDEyMzQ1Njc4OWFiY2RlZg==", "udp": true}

var clientNodes = map[string][]map[string]any{"sub-a": {
	{"name": "香港 01", "type": "ss", "server": "1.2.3.4", "port": 8388, "cipher": "aes-256-gcm", "password": "node-pass"},
	{"name": "日本 01", "type": "vless", "server": "5.6.7.8", "port": 443, "uuid": "b831381d-6324-4d53-ad4f-8cda48b30811", "tls": true},
}}

// golden 中的未打码文件由集成测试交给真实 mihomo -t 校验。
var goldens = []struct {
	name, input string
	mask        bool
	client      *kernel.ClientProfile
	desktop     bool
}{
	{"full", "full.json", false, nil, false},
	{"full-masked", "full.json", true, nil, false},
	{"minimal", "minimal.json", false, nil, false},
	{"full-client", "full.json", false, &kernel.ClientProfile{IncludeTUN: false, Revision: 3, Nodes: clientNodes}, false},
	{"full-client-tun", "full.json", false, &kernel.ClientProfile{IncludeTUN: true, Revision: 3, Nodes: clientNodes}, false},
	{"full-client-masked", "full.json", true, &kernel.ClientProfile{IncludeTUN: false, Revision: 3, Nodes: clientNodes}, false},
	{"full-desktop", "full.json", false, nil, true},
	{"manual", "manual.json", false, nil, false},
	{"manual-client", "manual.json", false, &kernel.ClientProfile{Revision: 3, Nodes: manualNodes}, false},
	{"full-client-home", "full.json", false, &kernel.ClientProfile{IncludeTUN: false, Revision: 3, Home: homeNode}, false},
	{"full-client-extra-rules", "full.json", false, &kernel.ClientProfile{Revision: 3, Home: homeNode,
		ExtraRules: []kernel.ClientRule{{Type: model.RuleRuleSet, Value: "my", Target: kernel.HomeTarget, Note: "我的规则走家里"},
			{Type: model.RuleDomainSuffix, Value: "corp.example", Target: "g-auto"}},
		MatchTarget: "DIRECT"}, false},
	{"full-client-home-nodes", "full.json", false, &kernel.ClientProfile{Revision: 3, Nodes: clientNodes, Home: homeNode}, false},
	{"full-client-own-rules", "full.json", false, &kernel.ClientProfile{Revision: 3, Nodes: clientNodes, Home: homeNode, OwnRules: true,
		ExtraRules: []kernel.ClientRule{{Type: model.RuleRuleSet, Value: "my", Target: kernel.HomeTarget, Note: "我的规则走家里"},
			{Type: model.RuleDomainSuffix, Value: "corp.example", Target: "g-auto"}},
		MatchTarget: "DIRECT"}, false},
}

var manualNodes = map[string][]map[string]any{"sub-m": {
	{"name": "家里", "type": "socks5", "server": "1.2.3.4", "port": 1080, "username": "user", "password": "pass"},
}}

// 手动订阅渲染为 file provider：配置里只有缓存路径，没有节点内容、地址、更新间隔和拉取分组。
func TestManualProvider(t *testing.T) {
	s := load(t, "manual.json")
	for _, mask := range []bool{false, true} {
		o := opts
		o.Mask = mask
		out := string(render(t, s, o).Config)
		for _, absent := range []string{"user:pass", "1.2.3.4", "\n    url:", "interval: 3600", "proxy: 出国"} {
			if strings.Contains(out, absent) {
				t.Errorf("mask=%v 不应出现 %q：\n%s", mask, absent, out)
			}
		}
		if !strings.Contains(out, "type: file") || !strings.Contains(out, "path: ./providers/proxy/sub-m.yaml") {
			t.Errorf("mask=%v 没有渲染为 file provider：\n%s", mask, out)
		}
	}
}

func TestGolden(t *testing.T) {
	for _, g := range goldens {
		t.Run(g.name, func(t *testing.T) {
			o := opts
			o.Mask = g.mask
			o.Client = g.client
			o.Desktop = g.desktop
			got := render(t, load(t, g.input), o).Config
			path := filepath.Join("testdata", g.name+".golden.yaml")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v（首次运行用 -update 生成）", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("与 %s 不一致，确认无误后用 -update 更新：\n%s", path, got)
			}
		})
	}
}

func TestLineRefs(t *testing.T) {
	s := load(t, "full.json")
	r := render(t, s, opts)
	lines := strings.Split(string(r.Config), "\n")

	want := map[model.ValidationEntity]int{model.ValidateSubscription: 1, model.ValidateGroup: 2, model.ValidateRuleSet: 2, model.ValidateRule: 2, model.ValidateInbound: 2}
	got := map[model.ValidationEntity]int{}
	for _, ref := range r.Lines {
		got[ref.Entity]++
		text := lines[ref.Line-1]
		var expect string
		switch ref.Entity {
		case model.ValidateRule:
			for _, x := range s.Rules {
				if x.ID == ref.ID {
					expect = "- " + model.RuleText(s, x)
				}
			}
		case model.ValidateGroup:
			expect = "- name: " + model.GroupName(s, ref.ID)
		case model.ValidateSubscription:
			expect = s.Subscriptions[0].Name + ":"
		case model.ValidateRuleSet:
			for _, x := range s.RuleSets {
				if x.ID == ref.ID {
					expect = x.Name + ":"
				}
			}
		case model.ValidateInbound:
			for _, x := range s.Inbounds {
				if x.ID == ref.ID {
					expect = "- name: " + x.Name
				}
			}
		}
		if expect == "" || !strings.Contains(text, expect) {
			t.Errorf("%s %s 映射到第 %d 行 %q，期望包含 %q", ref.Entity, ref.ID, ref.Line, text, expect)
		}
	}
	for e, n := range want {
		if got[e] != n {
			t.Errorf("%s 行号映射 %d 条，期望 %d", e, got[e], n)
		}
	}
}

func TestMaskNoLeak(t *testing.T) {
	s := load(t, "full.json")
	o := opts
	o.Mask = true
	out := string(render(t, s, o).Config)
	for _, secret := range []string{"token=secret", s.Subscriptions[0].URL, opts.Secret} {
		if strings.Contains(out, secret) {
			t.Errorf("打码结果中出现了 %q", secret)
		}
	}
	if !strings.Contains(out, "url: https://example.com/****cret") {
		t.Error("订阅地址没有按统一格式打码")
	}
	if strings.Count(out, "secret: '******'") != 1 {
		t.Error("secret 没有打码")
	}
}

func TestDisabledAndMissing(t *testing.T) {
	s := load(t, "full.json")
	s.Subscriptions[0].Enabled = false
	s.Rules[0].Enabled = false
	s.RuleSets[0].Sources.Mihomo = nil // 只有 sing-box 地址的远程规则集
	r := render(t, s, opts)
	out := string(r.Config)
	for _, absent := range []string{"proxy-providers:", "use:", "IP-CIDR,10.0.0.0/8", "rs-cn"} {
		if strings.Contains(out, absent) {
			t.Errorf("不应出现 %q", absent)
		}
	}
	for _, ref := range r.Lines {
		if ref.ID == "sub-a" || ref.ID == "r1" || ref.ID == "rs-cn" {
			t.Errorf("跳过的条目仍有行号映射：%+v", ref)
		}
	}
}

func TestQuotingAndOrder(t *testing.T) {
	s := model.Snapshot{
		Groups: []model.Group{
			{ID: "b", Name: "true", Type: model.GroupSelect, Members: []string{"a"}, Order: 1},
			{ID: "a", Name: "123", Type: model.GroupFallback, Members: []string{"DIRECT"}, Order: 0},
		},
		RuleSets: []model.RuleSet{{ID: "ip", Name: "lan", Behavior: model.BehaviorIPCIDR, Kind: model.KindInline,
			Entries: []string{"10.0.0.1", " # 注释", "", "fd00::1", "192.168.0.0/16"}}},
		Rules: []model.Rule{{ID: "m", Type: model.RuleMatch, Target: "b", Enabled: true}},
	}
	out := render(t, s, opts).Config
	var parsed struct {
		Groups []struct {
			Name     string   `yaml:"name"`
			Proxies  []string `yaml:"proxies"`
			Interval int      `yaml:"interval"`
		} `yaml:"proxy-groups"`
		RuleProviders map[string]struct {
			Payload []string `yaml:"payload"`
		} `yaml:"rule-providers"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Groups) != 2 || parsed.Groups[0].Name != "123" || parsed.Groups[1].Name != "true" || parsed.Groups[1].Proxies[0] != "123" {
		t.Errorf("分组名称或顺序错误：%+v", parsed.Groups)
	}
	if parsed.Groups[0].Interval != 300 {
		t.Errorf("fallback 默认测速间隔 = %d，期望 300", parsed.Groups[0].Interval)
	}
	if got := strings.Join(parsed.RuleProviders["lan"].Payload, " "); got != "10.0.0.1/32 fd00::1/128 192.168.0.0/16" {
		t.Errorf("payload = %q", got)
	}
	if len(parsed.Rules) != 1 || parsed.Rules[0] != "MATCH,true" {
		t.Errorf("rules = %v", parsed.Rules)
	}
}

func TestRawOverrideMerge(t *testing.T) {
	s := load(t, "full.json")
	s.RawOverrides.Mihomo = `tcp-concurrent: true
log-level: debug
dns:
  ipv6-timeout: 100
tun:
  stack: gvisor
sniffer:
  sniff:
    HTTP:
      ports: [8080]
`
	r := render(t, s, kernel.RenderOptions{Controller: "127.0.0.1:9090", Secret: "s"})
	var got struct {
		TCPConcurrent bool   `yaml:"tcp-concurrent"`
		LogLevel      string `yaml:"log-level"`
		DNS           struct {
			IPv6Timeout  int    `yaml:"ipv6-timeout"`
			EnhancedMode string `yaml:"enhanced-mode"`
		}
		TUN struct {
			Stack  string
			Enable bool
		}
		Sniffer struct {
			Sniff map[string]struct{ Ports []any }
		}
	}
	if err := yaml.Unmarshal(r.Config, &got); err != nil {
		t.Fatal(err)
	}
	if !got.TCPConcurrent || got.LogLevel != "debug" || got.DNS.IPv6Timeout != 100 || got.DNS.EnhancedMode == "" ||
		got.TUN.Stack != "gvisor" || len(got.Sniffer.Sniff["HTTP"].Ports) != 1 || len(got.Sniffer.Sniff["TLS"].Ports) != 2 {
		t.Errorf("合并结果 = %+v", got)
	}
	// 覆盖之后行号映射仍指向正确的条目
	lines := strings.Split(string(r.Config), "\n")
	for _, ref := range r.Lines {
		if ref.Line < 1 || ref.Line > len(lines) {
			t.Fatalf("行号越界：%+v", ref)
		}
	}
	// 写了由管理服务生成的部分：渲染时忽略，不能替换生成的规则（曾导致行号映射越界崩溃）
	s.RawOverrides.Mihomo = "rules:\n  - MATCH,DIRECT\nproxy-groups: []\ntcp-concurrent: false\n"
	r2 := render(t, s, kernel.RenderOptions{Controller: "127.0.0.1:9090", Secret: "s"})
	if strings.Contains(string(r2.Config), "- MATCH,DIRECT\n") || !strings.Contains(string(r2.Config), "tcp-concurrent: false") || len(r2.Lines) != len(r.Lines) {
		t.Errorf("越界的覆盖不应生效：\n%s", r2.Config)
	}
	s.RawOverrides.Mihomo = "a: ["
	if _, err := Render(s, kernel.RenderOptions{}); err == nil || !strings.Contains(err.Error(), "mihomo 原始覆盖不是合法的 YAML") {
		t.Errorf("坏覆盖：%v", err)
	}
}

func TestClientRender(t *testing.T) {
	s := load(t, "full.json")
	s.RawOverrides.Mihomo = `tcp-concurrent: true
external-controller: 0.0.0.0:9090
external-ui: ./ui
secret: override-secret
bind-address: 0.0.0.0
allow-lan: true
dns:
  listen: 0.0.0.0:53
  ipv6-timeout: 120
tun:
  stack: gvisor
  exclude-uid: [999]
  exclude-user: [junction]
  auto-redirect: true
`
	// 1. 不含 TUN 的客户端模式：控制字段、旁路由字段与 tun 段全部剥离，DNS 固定 127.0.0.1:1053
	noTUN := render(t, s, kernel.RenderOptions{
		Controller: "127.0.0.1:9090", Secret: "server-secret", ManagerUID: 990,
		Client: &kernel.ClientProfile{IncludeTUN: false, Revision: 7, Nodes: clientNodes},
	})
	text := string(noTUN.Config)
	if !strings.Contains(text, "# Junction 导出的客户端配置（来自版本 #7）") {
		t.Errorf("缺少客户端注释头：\n%s", text)
	}
	for _, absent := range []string{
		"external-controller", "external-ui", "secret:", "server-secret", "override-secret",
		"bind-address", "exclude-uid", "exclude-user", "auto-redirect", "\ntun:\n",
	} {
		if strings.Contains(text, absent) {
			t.Errorf("客户端配置（不含 TUN）不应出现 %q：\n%s", absent, text)
		}
	}
	var parsed struct {
		AllowLAN      bool `yaml:"allow-lan"`
		TCPConcurrent bool `yaml:"tcp-concurrent"`
		DNS           struct {
			Listen      string `yaml:"listen"`
			IPv6Timeout int    `yaml:"ipv6-timeout"`
		} `yaml:"dns"`
		TUN *map[string]any `yaml:"tun"`
	}
	if err := yaml.Unmarshal(noTUN.Config, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.AllowLAN || !parsed.TCPConcurrent || parsed.DNS.Listen != "127.0.0.1:1053" || parsed.DNS.IPv6Timeout != 120 || parsed.TUN != nil {
		t.Errorf("解析结果不符合预期：%+v", parsed)
	}
	// 订阅以服务端节点 inline 写入：不带原始订阅地址和拉取分组，保留 filter
	if strings.Contains(text, "example.com/sub") || strings.Contains(text, "token=secret") {
		t.Errorf("客户端配置不应包含原始订阅地址：\n%s", text)
	}
	var subs struct {
		Providers map[string]map[string]any `yaml:"proxy-providers"`
	}
	if err := yaml.Unmarshal(noTUN.Config, &subs); err != nil {
		t.Fatal(err)
	}
	p := subs.Providers["机场 A"]
	payload, _ := p["payload"].([]any)
	if p["type"] != "inline" || len(payload) != 2 || p["filter"] != "香港|日本" || p["proxy"] != nil || p["url"] != nil || p["path"] != nil {
		t.Errorf("inline provider 不符合预期：%+v", p)
	}
	if first, _ := payload[0].(map[string]any); first["password"] != "node-pass" || first["server"] != "1.2.3.4" {
		t.Errorf("未打码导出应包含完整节点：%+v", payload[0])
	}

	// 2. 含 TUN 的客户端模式：保留非旁路由的 tun 覆盖，剥离 exclude-uid / exclude-user / auto-redirect
	withTUN := render(t, s, kernel.RenderOptions{
		Controller: "127.0.0.1:9090", Secret: "server-secret", ManagerUID: 990,
		Client: &kernel.ClientProfile{IncludeTUN: true, Revision: 7},
	})
	tunText := string(withTUN.Config)
	for _, absent := range []string{"exclude-uid", "exclude-user", "auto-redirect", "external-controller", "secret:"} {
		if strings.Contains(tunText, absent) {
			t.Errorf("客户端配置（含 TUN）不应出现 %q：\n%s", absent, tunText)
		}
	}
	if err := yaml.Unmarshal(withTUN.Config, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.TUN == nil || (*parsed.TUN)["enable"] != true || (*parsed.TUN)["stack"] != "gvisor" {
		t.Errorf("TUN 段不符合预期：%+v", parsed.TUN)
	}

	// 3. 预览打码模式：节点只留名称和类型
	masked := render(t, s, kernel.RenderOptions{
		Mask: true, Secret: "server-secret",
		Client: &kernel.ClientProfile{IncludeTUN: false, Revision: 7, Nodes: clientNodes},
	})
	mt := string(masked.Config)
	for _, absent := range []string{"node-pass", "1.2.3.4", "b831381d", "token=secret"} {
		if strings.Contains(mt, absent) {
			t.Errorf("客户端预览不应出现 %q：\n%s", absent, mt)
		}
	}
	if !strings.Contains(mt, "name: 香港 01") || !strings.Contains(mt, "password: '******'") {
		t.Errorf("客户端预览应保留节点名称并隐藏其余字段：\n%s", mt)
	}

	// 4. 订阅没有节点时写空 payload
	empty := render(t, s, kernel.RenderOptions{Client: &kernel.ClientProfile{Revision: 7}})
	if !strings.Contains(string(empty.Config), "payload: []") {
		t.Errorf("没有节点时应写空 payload：\n%s", empty.Config)
	}
}

func TestClientRenderHome(t *testing.T) {
	s := load(t, "full.json")
	s.Groups = append(s.Groups,
		model.Group{ID: "g-cn", Name: "国内", Type: model.GroupSelect, Members: []string{"DIRECT", "g-proxy"}},
		model.Group{ID: "g-chain", Name: "只套自动", Type: model.GroupSelect, Members: []string{"g-auto"}})
	s.Rules = append([]model.Rule{{ID: "r-chain", Type: model.RuleDomain, Value: "chain.example", Target: "g-chain", Enabled: true}}, s.Rules...)
	home := render(t, s, kernel.RenderOptions{Client: &kernel.ClientProfile{Revision: 7, Home: homeNode}})
	var got struct {
		Providers map[string]any   `yaml:"proxy-providers"`
		Proxies   []map[string]any `yaml:"proxies"`
		Groups    []struct {
			Name    string   `yaml:"name"`
			Type    string   `yaml:"type"`
			Proxies []string `yaml:"proxies"`
			Use     []string `yaml:"use"`
			Filter  string   `yaml:"filter"`
		} `yaml:"proxy-groups"`
		RuleProviders map[string]any `yaml:"rule-providers"`
		Rules         []string       `yaml:"rules"`
		Listeners     []any          `yaml:"listeners"`
	}
	if err := yaml.Unmarshal(home.Config, &got); err != nil {
		t.Fatal(err)
	}
	text := string(home.Config)
	// 订阅节点和订阅地址都不导出，只有家里一个节点
	if got.Providers != nil || strings.Contains(text, "1.2.3.4") || strings.Contains(text, "香港 01") || strings.Contains(text, "token=secret") {
		t.Errorf("经家里上网时不应导出订阅：\n%s", text)
	}
	if len(got.Proxies) != 1 || got.Proxies[0]["name"] != "家里（回家）" || got.Proxies[0]["server"] != "home.example.com" || got.Proxies[0]["password"] != "MDEyMzQ1Njc4OWFiY2RlZg==" {
		t.Errorf("家里节点不符合预期：%+v", got.Proxies)
	}
	// 只经家里时不导出分组，对分组的引用（规则、规则集下载）都换成家里（D61）
	if got.Groups != nil || strings.Contains(text, "proxy-groups") || len(got.RuleProviders) != 2 || len(got.Rules) != len(s.Rules) || got.Listeners != nil {
		t.Errorf("规则、规则集应照旧导出，分组和入站不导出：%+v\n%s", got, text)
	}
	if got.Rules[0] != "DOMAIN,chain.example,家里（回家）" || got.Rules[len(got.Rules)-1] != "MATCH,家里（回家）" || !strings.Contains(text, "proxy: 家里（回家）") {
		t.Errorf("引用分组的规则和规则集下载应指向家里：%v\n%s", got.Rules, text)
	}

	// 独立规则：不带主规则，只带规则和国内 DNS 用到的规则集（cn 被国内 DNS 引用），兜底改写
	own := render(t, s, kernel.RenderOptions{Client: &kernel.ClientProfile{Revision: 7, Home: homeNode, OwnRules: true, MatchTarget: "DIRECT",
		ExtraRules: []kernel.ClientRule{{Type: model.RuleRuleSet, Value: "my", Target: "DIRECT"}, {Type: model.RuleDomain, Value: "a.com", Target: kernel.HomeTarget, Note: "走家里"}}}})
	var o struct {
		RuleProviders map[string]any `yaml:"rule-providers"`
		Rules         []string       `yaml:"rules"`
	}
	if err := yaml.Unmarshal(own.Config, &o); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.Rules, []string{"RULE-SET,my,DIRECT", "DOMAIN,a.com,家里（回家）", "MATCH,DIRECT"}) || len(o.RuleProviders) != 2 {
		t.Errorf("独立规则：rules = %v，rule-providers = %v", o.Rules, o.RuleProviders)
	}
	if !strings.Contains(string(own.Config), "DOMAIN,a.com,家里（回家） # 走家里") {
		t.Errorf("独立规则应带备注：\n%s", own.Config)
	}
	s.BaseSettings.DNS.Domestic.RuleSets = nil
	none := render(t, s, kernel.RenderOptions{Client: &kernel.ClientProfile{Revision: 7, Home: homeNode, OwnRules: true, MatchTarget: kernel.HomeTarget}})
	if strings.Contains(string(none.Config), "rule-providers") || !strings.Contains(string(none.Config), "rules:\n  - MATCH,家里（回家）\n") {
		t.Errorf("没有规则集引用时不导出规则集：\n%s", none.Config)
	}

	// 家里和订阅节点都带：手动选择的分组家里排最前，自动类分组只放订阅节点，没有分组被去掉
	both := render(t, s, kernel.RenderOptions{Client: &kernel.ClientProfile{Revision: 7, Nodes: clientNodes, Home: homeNode}})
	var b2 struct {
		Providers map[string]any `yaml:"proxy-providers"`
		Groups    []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
			Use     []string `yaml:"use"`
			Filter  string   `yaml:"filter"`
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(both.Config, &b2); err != nil {
		t.Fatal(err)
	}
	wantBoth := map[string][]string{"代理": {"家里（回家）", "自动", "DIRECT"}, "自动": nil, "国内": {"DIRECT", "代理"}, "只套自动": {"自动"}}
	if len(b2.Providers) != 1 || len(b2.Groups) != 4 {
		t.Fatalf("两者都带时应有订阅和全部分组：\n%s", both.Config)
	}
	for _, g := range b2.Groups {
		if !slices.Equal(g.Proxies, wantBoth[g.Name]) {
			t.Errorf("两者都带：分组「%s」proxies = %v，期望 %v", g.Name, g.Proxies, wantBoth[g.Name])
		}
	}
	for _, g := range b2.Groups {
		if g.Name == "自动" && (g.Filter != "香港" || len(g.Use) != 1) {
			t.Errorf("自动类分组应保留订阅和 filter：%+v", g)
		}
	}

	masked := string(render(t, s, kernel.RenderOptions{Mask: true, Client: &kernel.ClientProfile{Revision: 7, Home: homeNode}}).Config)
	if strings.Contains(masked, "MDEyMzQ1Njc4OWFiY2RlZg==") || strings.Contains(masked, "home.example.com") || !strings.Contains(masked, "name: 家里（回家）") {
		t.Errorf("预览应隐藏家里节点的地址和密钥：\n%s", masked)
	}
}
