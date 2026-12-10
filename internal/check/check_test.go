package check

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/model"
)

func rule(id string, t model.RuleType, value, target string) model.Rule {
	return model.Rule{ID: id, Type: t, Value: value, Target: target, Enabled: true}
}

func snap(rules ...model.Rule) model.Snapshot {
	for i := range rules {
		rules[i].Order = i
	}
	return model.Snapshot{
		Groups:       []model.Group{{ID: "g", Name: "代理", Type: model.GroupSelect, Members: []string{"DIRECT"}}},
		RuleSets:     []model.RuleSet{{ID: "rs", Name: "cn", Behavior: model.BehaviorDomain, Kind: model.KindInline, Entries: []string{"cn"}}},
		Rules:        rules,
		BaseSettings: validBase(),
	}
}

func validBase() model.BaseSettings {
	return model.BaseSettings{
		MixedPort: 7890, LogLevel: "info",
		DNS: model.DNS{Listen: "0.0.0.0:53", Mode: "fake-ip", FakeIPRange: "198.18.0.1/16",
			Nameservers: []string{"https://doh.pub/dns-query"}, BootstrapNameservers: []string{"223.5.5.5"},
			Domestic: model.Domestic{RuleSets: []string{"cn"}}},
		TUN: model.TUN{Stack: "mixed", ExcludeUID: []int{1000}},
	}
}

func ruleErr(id, msg string) model.ValidationError {
	return model.ValidationError{Entity: model.ValidateRule, ID: id, Message: msg}
}

var finalNotMatch = model.ValidationError{Entity: model.ValidateRule, Message: "最后一条启用的规则必须是 MATCH"}

func TestCheck(t *testing.T) {
	tests := []struct {
		name string
		s    model.Snapshot
		want []model.ValidationError
	}{
		{"合法", snap(
			rule("r1", model.RuleDomainSuffix, "a.com", "g"),
			rule("r2", model.RuleRuleSet, "cn", "DIRECT"),
			rule("r3", model.RuleMatch, "", "REJECT"),
		), nil},
		{"没有规则", snap(), nil},
		{"不支持的类型", snap(
			rule("r1", "AND", "x", "g"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则的类型「AND」不支持")}},
		{"目标分组不存在", snap(
			rule("r1", model.RuleDomain, "a.com", "g-gone"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则的目标分组不存在")}},
		{"值为空或只有空白", snap(
			rule("r1", model.RuleDomain, "  ", "g"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则的值不能为空")}},
		{"规则集不存在", snap(
			rule("r1", model.RuleRuleSet, "gfw", "g"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则引用的规则集「gfw」不存在")}},
		{"MATCH 不在最后", snap(
			rule("r1", model.RuleMatch, "", "g"),
			rule("r2", model.RuleDomain, "a.com", "g"),
			rule("r3", model.RuleDomain, "b.com", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则：MATCH 必须是最后一条启用的规则"), finalNotMatch}},
		{"最后不是 MATCH", snap(
			rule("r1", model.RuleDomain, "a.com", "g"),
		), []model.ValidationError{finalNotMatch}},
		{"停用的规则不检查，序号仍按页面位置", func() model.Snapshot {
			s := snap(
				rule("r1", model.RuleDomain, "", "g-gone"),
				rule("r2", model.RuleDomain, "", "g"),
				rule("r3", model.RuleMatch, "", "g"),
				rule("r4", model.RuleDomain, "a.com", "g"),
			)
			s.Rules[0].Enabled = false
			s.Rules[3].Enabled = false
			return s
		}(), []model.ValidationError{ruleErr("r2", "第 2 条规则的值不能为空")}},
		{"按 order 而不是数组顺序", func() model.Snapshot {
			s := snap(
				rule("r1", model.RuleMatch, "", "g"),
				rule("r2", model.RuleDomain, "a.com", "g"),
			)
			s.Rules[0].Order, s.Rules[1].Order = 9, 1
			return s
		}(), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Check(tt.s); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Check() =\n%+v\n期望\n%+v", got, tt.want)
			}
		})
	}
}

func TestIntroduced(t *testing.T) {
	// 已有一个错误：r1 的目标分组不存在
	before := snap(
		rule("r1", model.RuleDomain, "a.com", "g-gone"),
		rule("r2", model.RuleMatch, "", "g"),
	)
	tests := []struct {
		name   string
		mutate func(s *model.Snapshot)
		want   []model.ValidationError
	}{
		{"不相关的修改不受已有错误影响", func(s *model.Snapshot) {
			s.Rules = append([]model.Rule{rule("r0", model.RuleDomain, "b.com", "g")}, s.Rules...)
			for i := range s.Rules {
				s.Rules[i].Order = i
			}
		}, nil},
		{"修改出错条目的其他字段也放行", func(s *model.Snapshot) { s.Rules[0].Value = "c.com" }, nil},
		{"修好已有错误", func(s *model.Snapshot) { s.Rules[0].Target = "g" }, nil},
		{"目标换成另一个不存在的分组算新错误", func(s *model.Snapshot) { s.Rules[0].Target = "g-other" },
			[]model.ValidationError{ruleErr("r1", "第 1 条规则的目标分组不存在")}},
		{"新增空值规则", func(s *model.Snapshot) {
			s.Rules = append([]model.Rule{rule("r0", model.RuleDomain, "", "g")}, s.Rules...)
			for i := range s.Rules {
				s.Rules[i].Order = i
			}
		}, []model.ValidationError{ruleErr("r0", "第 1 条规则的值不能为空")}},
		{"在 MATCH 后面追加规则", func(s *model.Snapshot) {
			s.Rules = append(s.Rules, model.Rule{ID: "r3", Order: 2, Type: model.RuleDomain, Value: "x.com", Target: "g", Enabled: true})
		}, []model.ValidationError{ruleErr("r2", "第 2 条规则：MATCH 必须是最后一条启用的规则"), finalNotMatch}},
		{"删除规则集导致引用失效", func(s *model.Snapshot) {
			s.Rules[0] = model.Rule{ID: "r1", Order: 0, Type: model.RuleRuleSet, Value: "cn", Target: "g-gone", Enabled: true}
			s.RuleSets = nil
		}, []model.ValidationError{ruleErr("r1", "第 1 条规则引用的规则集「cn」不存在"),
			{Entity: model.ValidateBase, Message: "国内域名判定引用的规则集「cn」不存在"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := snap(before.Rules...)
			after.Rules = append([]model.Rule(nil), before.Rules...)
			tt.mutate(&after)
			if got := Introduced(before, after); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Introduced() =\n%+v\n期望\n%+v", got, tt.want)
			}
		})
	}
}

func baseErr(msg string) model.ValidationError {
	return model.ValidationError{Entity: model.ValidateBase, Message: msg}
}

func TestBaseSettings(t *testing.T) {
	ok := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	if errs := Check(ok); errs != nil {
		t.Fatalf("合法设置报错：%v", errs)
	}
	tests := []struct {
		name   string
		mutate func(b *model.BaseSettings)
		want   string
	}{
		{"代理端口", func(b *model.BaseSettings) { b.MixedPort = 70000 }, "代理端口 70000 不合法，应在 1–65535 之间"},
		{"日志级别", func(b *model.BaseSettings) { b.LogLevel = "verbose" }, "日志级别「verbose」不支持"},
		{"DNS 模式", func(b *model.BaseSettings) { b.DNS.Mode = "normal" }, "DNS 模式「normal」不支持，只能是 fake-ip 或 redir-host"},
		{"DNS 监听不是 IP", func(b *model.BaseSettings) { b.DNS.Listen = "localhost:53" }, "DNS 监听地址「localhost:53」应为 IP:端口，例如 0.0.0.0:53"},
		{"DNS 监听端口", func(b *model.BaseSettings) { b.DNS.Listen = "0.0.0.0:0" }, "DNS 监听地址「0.0.0.0:0」的端口不合法"},
		{"fake-ip 网段", func(b *model.BaseSettings) { b.DNS.FakeIPRange = "198.18.0.1" }, "fake-ip 网段「198.18.0.1」不是合法的 CIDR"},
		{"没有上游", func(b *model.BaseSettings) { b.DNS.Nameservers = nil }, "至少需要一个 DNS 上游"},
		{"引导 DNS 不是 IP", func(b *model.BaseSettings) { b.DNS.BootstrapNameservers = []string{"dns.alidns.com"} }, "引导 DNS「dns.alidns.com」必须是 IP 地址或 system（用来解析 DoH 服务器和代理节点的域名）"},
		{"国内判定引用不存在的规则集", func(b *model.BaseSettings) { b.DNS.Domestic.RuleSets = []string{"gone"} }, "国内域名判定引用的规则集「gone」不存在"},
		{"TUN 协议栈", func(b *model.BaseSettings) { b.TUN.Stack = "lwip" }, "TUN 协议栈「lwip」不支持，只能是 system、gvisor 或 mixed"},
		{"排除 uid", func(b *model.BaseSettings) { b.TUN.ExcludeUID = []int{-1} }, "排除的 uid -1 不合法"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := snap(rule("m", model.RuleMatch, "", "DIRECT"))
			tt.mutate(&s.BaseSettings)
			if got := Introduced(ok, s); !reflect.DeepEqual(got, []model.ValidationError{baseErr(tt.want)}) {
				t.Errorf("Introduced() = %+v", got)
			}
		})
	}
	// system：跟随系统 DNS（例如在公司网络里解析内网域名）
	s0 := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	s0.BaseSettings.DNS.BootstrapNameservers = []string{"system", "223.5.5.5"}
	s0.BaseSettings.DNS.Nameservers = []string{"system"}
	if errs := Check(s0); errs != nil {
		t.Errorf("system：%v", errs)
	}
	// redir-host 不检查 fake-ip 网段
	s := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	s.BaseSettings.DNS.Mode, s.BaseSettings.DNS.FakeIPRange = "redir-host", ""
	if errs := Check(s); errs != nil {
		t.Errorf("redir-host：%v", errs)
	}
}

func groupErr(id, msg string) model.ValidationError {
	return model.ValidationError{Entity: model.ValidateGroup, ID: id, Message: msg}
}

func TestGroups(t *testing.T) {
	base := snap(rule("m", model.RuleMatch, "", "g"))
	base.Subscriptions = []model.Subscription{{ID: "s1", Name: "机场", URL: "https://sub.example.com/s"}}
	base.Groups = append(base.Groups, model.Group{ID: "g2", Name: "香港", Type: model.GroupURLTest, Providers: []string{"s1"},
		Filter: "(?i)港|HK`香港", TestURL: "https://www.gstatic.com/generate_204", TestInterval: 300})
	if errs := Check(base); errs != nil {
		t.Fatalf("合法分组报错：%v", errs)
	}
	tests := []struct {
		name   string
		mutate func(g *model.Group)
		want   string
	}{
		{"名称为空", func(g *model.Group) { g.Name = " " }, "分组「 」：名称不能为空"},
		{"与内置出站重名", func(g *model.Group) { g.Name = "direct" }, "分组「direct」：名称与内核内置的出站重名"},
		{"名称重复", func(g *model.Group) { g.Name = "代理" }, "分组「代理」：名称重复"},
		{"类型不支持", func(g *model.Group) { g.Type = "relay" }, "分组「香港」：类型「relay」不支持"},
		{"自己做成员", func(g *model.Group) { g.Members = []string{"g2"} }, "分组「香港」：不能把自己作为成员"},
		{"成员已删除", func(g *model.Group) { g.Members = []string{"gone"} }, "分组「香港」：成员中有已删除的分组"},
		{"订阅不存在", func(g *model.Group) { g.Providers = []string{"s-gone"} }, "分组「香港」：引用的订阅不存在"},
		{"空分组", func(g *model.Group) { g.Providers = nil }, "分组「香港」：没有成员也没有订阅，至少选一个"},
		{"测速地址", func(g *model.Group) { g.TestURL = "ftp://x" }, "分组「香港」：测速地址必须是 http(s) 地址"},
		{"负数参数", func(g *model.Group) { g.Tolerance = -1 }, "分组「香港」：测速间隔和容差不能是负数"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := base
			after.Groups = append([]model.Group(nil), base.Groups...)
			tt.mutate(&after.Groups[1])
			got := Introduced(base, after)
			want := []model.ValidationError{groupErr("g2", tt.want)}
			if tt.name == "名称重复" {
				want = []model.ValidationError{groupErr("g", tt.want), groupErr("g2", tt.want)}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Introduced() = %+v，期望 %+v", got, want)
			}
		})
	}
	for _, f := range []struct{ field, value, want string }{
		{"filter", "(?<=港", "分组「香港」：节点筛选不是合法的正则"},
		{"exclude", "a`[b", "分组「香港」：排除筛选不是合法的正则"},
	} {
		after := base
		after.Groups = append([]model.Group(nil), base.Groups...)
		if f.field == "filter" {
			after.Groups[1].Filter = f.value
		} else {
			after.Groups[1].ExcludeFilter = f.value
		}
		got := Introduced(base, after)
		if len(got) != 1 || !strings.HasPrefix(got[0].Message, f.want) {
			t.Errorf("%s：%+v", f.field, got)
		}
	}
}

func TestSubscriptions(t *testing.T) {
	base := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	base.Subscriptions = []model.Subscription{
		{ID: "s1", Name: "机场", URL: "https://sub.example.com/s?t=1", Interval: 3600, Filter: "(?i)hk", ViaGroup: "g"},
		{ID: "s2", Name: "备用", URL: "http://b.example.com/x"},
	}
	if errs := Check(base); errs != nil {
		t.Fatalf("合法订阅报错：%v", errs)
	}
	tests := []struct {
		name   string
		mutate func(x *model.Subscription)
		want   string
	}{
		{"名称为空", func(x *model.Subscription) { x.Name = "" }, "订阅「」：名称不能为空"},
		{"名称重复", func(x *model.Subscription) { x.Name = "备用" }, "订阅「备用」：名称重复"},
		{"地址", func(x *model.Subscription) { x.URL = "ftp://x" }, "订阅「机场」：地址必须是 http(s) 地址"},
		{"间隔", func(x *model.Subscription) { x.Interval = -1 }, "订阅「机场」：更新间隔不能是负数"},
		{"拉取分组不存在", func(x *model.Subscription) { x.ViaGroup = "gone" }, "订阅「机场」：拉取分组不存在"},
		{"前置分组不存在", func(x *model.Subscription) { x.DialerGroup = "gone" }, "订阅「机场」：前置分组已被删除，请重新选择或清空前置代理"},
		{"前置分组直接含本订阅", func(x *model.Subscription) { x.DialerGroup = "hk" }, "订阅「机场」：前置分组「香港」包含本订阅的节点，会形成循环"},
		{"前置分组经子分组含本订阅", func(x *model.Subscription) { x.DialerGroup = "auto" }, "订阅「机场」：前置分组「自动」包含本订阅的节点，会形成循环"},
	}
	base.Groups = append(base.Groups,
		model.Group{ID: "hk", Name: "香港", Type: model.GroupSelect, Providers: []string{"s1"}},
		model.Group{ID: "auto", Name: "自动", Type: model.GroupSelect, Members: []string{"hk", "auto2"}},
		model.Group{ID: "auto2", Name: "自动2", Type: model.GroupSelect, Members: []string{"auto"}})
	ok := base
	ok.Subscriptions = append([]model.Subscription(nil), base.Subscriptions...)
	ok.Subscriptions[1].DialerGroup = "hk"
	if errs := Check(ok); errs != nil {
		t.Fatalf("前置分组只含其他订阅不应报错：%v", errs)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := base
			after.Subscriptions = append([]model.Subscription(nil), base.Subscriptions...)
			tt.mutate(&after.Subscriptions[0])
			got := Introduced(base, after)
			if len(got) == 0 || got[0].Entity != model.ValidateSubscription || got[0].Message != tt.want {
				t.Errorf("Introduced() = %+v", got)
			}
		})
	}
	after := base
	after.Subscriptions = append([]model.Subscription(nil), base.Subscriptions...)
	after.Subscriptions[0].Filter = "[x"
	if got := Introduced(base, after); len(got) != 1 || !strings.HasPrefix(got[0].Message, "订阅「机场」：节点筛选不是合法的正则") {
		t.Errorf("filter：%+v", got)
	}
}

func TestManualSubscriptions(t *testing.T) {
	base := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	base.Subscriptions = []model.Subscription{{ID: "s1", Name: "自建", Kind: model.SubManual, Enabled: true,
		Content: "socks5://u:p@1.2.3.4:1080#家里\nhttp://5.6.7.8:8080#公司\n"}}
	if errs := Check(base); errs != nil {
		t.Fatalf("合法手动订阅报错：%v", errs)
	}
	tests := []struct {
		name   string
		mutate func(x *model.Subscription)
		want   string
	}{
		{"内容为空", func(x *model.Subscription) { x.Content = "  " }, "订阅「自建」：节点内容不能为空"},
		{"无法解析", func(x *model.Subscription) { x.Content = "hello" }, "订阅「自建」：无法解析：既不是 Clash 配置（缺少 proxies），也不是 base64 或分享链接"},
		{"filter 后为空", func(x *model.Subscription) { x.Filter = "香港" }, "订阅「自建」：有 2 个节点，但应用 filter 后剩 0 个"},
		{"未知类型", func(x *model.Subscription) { x.Kind = "ftp" }, "订阅「自建」：未知的订阅来源 ftp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := base
			after.Subscriptions = append([]model.Subscription(nil), base.Subscriptions...)
			tt.mutate(&after.Subscriptions[0])
			got := Introduced(base, after)
			if len(got) == 0 || got[0].Entity != model.ValidateSubscription || got[0].Message != tt.want {
				t.Errorf("Introduced() = %+v", got)
			}
		})
	}
}

func TestRuleSets(t *testing.T) {
	base := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	remote := model.RuleSet{ID: "r2", Name: "geosite-cn", Behavior: model.BehaviorDomain, Kind: model.KindRemote, Interval: 86400, ViaGroup: "g",
		Sources: model.RuleSetSources{Mihomo: &model.RuleSetSource{URL: "https://x.example/cn.mrs", Format: "mrs"}}}
	base.RuleSets = append(base.RuleSets, remote)
	if errs := Check(base); errs != nil {
		t.Fatalf("合法规则集报错：%v", errs)
	}
	tests := []struct {
		name   string
		mutate func(r *model.RuleSet)
		want   string
		line   int
	}{
		{"名称为空", func(r *model.RuleSet) { r.Name = "" }, "规则集「」：名称不能为空", 0},
		{"名称含逗号", func(r *model.RuleSet) { r.Name = "a,b" }, "规则集「a,b」：名称不能包含逗号（规则里按名称引用）", 0},
		{"名称重复", func(r *model.RuleSet) { r.Name = "cn" }, "规则集「cn」：名称重复", 0},
		{"类型", func(r *model.RuleSet) { r.Behavior = "x" }, "规则集「geosite-cn」：类型「x」不支持", 0},
		{"来源", func(r *model.RuleSet) { r.Kind = "x" }, "规则集「geosite-cn」：来源「x」不支持", 0},
		{"没有 mihomo 地址", func(r *model.RuleSet) { r.Sources.Mihomo = nil }, "规则集「geosite-cn」：没有填写 mihomo 的规则集地址", 0},
		{"地址", func(r *model.RuleSet) { r.Sources.Mihomo = &model.RuleSetSource{URL: "x", Format: "mrs"} }, "规则集「geosite-cn」：mihomo 规则集地址必须是 http(s) 地址", 0},
		{"格式", func(r *model.RuleSet) { r.Sources.Mihomo = &model.RuleSetSource{URL: "https://a/b", Format: "srs"} }, "规则集「geosite-cn」：格式「srs」不支持，只能是 mrs、yaml 或 text", 0},
		{"mrs 用于 classical", func(r *model.RuleSet) { r.Behavior = model.BehaviorClassical }, "规则集「geosite-cn」：mrs 格式只支持 domain 和 ipcidr 类型，classical 请用 yaml 或 text", 0},
		{"间隔", func(r *model.RuleSet) { r.Interval = -1 }, "规则集「geosite-cn」：更新间隔不能是负数", 0},
		{"拉取分组不存在", func(r *model.RuleSet) { r.ViaGroup = "gone" }, "规则集「geosite-cn」：拉取分组不存在", 0},
		{"手动条目非法，定位到行", func(r *model.RuleSet) {
			r.Kind, r.Entries = model.KindInline, []string{"ok.com", "bad domain"}
		}, "规则集「geosite-cn」：第 2 行：「bad domain」不是合法的域名，写法为 example.com 或 +.example.com", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := base
			after.RuleSets = append([]model.RuleSet(nil), base.RuleSets...)
			tt.mutate(&after.RuleSets[1])
			got := Introduced(base, after)
			if len(got) == 0 || got[0].Entity != model.ValidateRuleSet || got[0].Message != tt.want || got[0].Line != tt.line {
				t.Errorf("Introduced() = %+v", got)
			}
		})
	}
	// 已有的坏条目：在它前面插入行（行号变了）不算新错误
	before := base
	before.RuleSets = append([]model.RuleSet(nil), base.RuleSets...)
	before.RuleSets[0].Entries = []string{"bad domain"}
	after := before
	after.RuleSets = append([]model.RuleSet(nil), before.RuleSets...)
	after.RuleSets[0].Entries = []string{"new.com", "bad domain"}
	if got := Introduced(before, after); got != nil {
		t.Errorf("插入行后已有错误被当成新错误：%+v", got)
	}
}

func TestRawOverrides(t *testing.T) {
	base := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	base.RawOverrides = model.RawOverrides{Mihomo: "tcp-concurrent: true\nprofile:\n  store-fake-ip: true\n", Singbox: `{"log":{"level":"warn"}}`}
	if errs := Check(base); errs != nil {
		t.Fatalf("合法覆盖报错：%v", errs)
	}
	tests := []struct {
		mihomo, singbox string
		want            string
		line            int
	}{
		{"a: [", "", "mihomo 原始覆盖：不是合法的 YAML", 0},
		{"- a\n- b\n", "", "mihomo 原始覆盖：顶层必须是键值对（映射）", 0},
		{"mode: rule\nrules:\n  - MATCH,DIRECT\n", "", "mihomo 原始覆盖：不能写「rules」，它由管理服务根据订阅 / 分组 / 规则页面生成", 2},
		{"", "[1]", "sing-box 原始覆盖：不是合法的 JSON 对象", 0},
		{"", `{"outbounds":[]}`, "sing-box 原始覆盖：不能写「outbounds」", 0},
		{"", `{"route":{"final":"x"}}`, "sing-box 原始覆盖：不能写「route.final」", 0},
	}
	for _, tt := range tests {
		after := base
		after.RawOverrides = model.RawOverrides{Mihomo: tt.mihomo, Singbox: tt.singbox}
		got := Introduced(base, after)
		if len(got) != 1 || !strings.HasPrefix(got[0].Message, tt.want) || got[0].Line != tt.line {
			t.Errorf("%q / %q：%+v", tt.mihomo, tt.singbox, got)
		}
	}
	empty := base
	empty.RawOverrides = model.RawOverrides{Mihomo: "  \n# 只有注释\n"}
	if errs := Check(empty); errs != nil {
		t.Errorf("空覆盖：%v", errs)
	}
	ip := base
	ip.RuleSets = append(ip.RuleSets, model.RuleSet{ID: "ip", Name: "cn-ip", Behavior: model.BehaviorIPCIDR, Kind: model.KindInline, Entries: []string{"1.0.0.0/8"}})
	ip.BaseSettings.DNS.Domestic.RuleSets = []string{"cn-ip"}
	if got := Introduced(base, ip); len(got) != 1 || !strings.Contains(got[0].Message, "只能引用域名类规则集") {
		t.Errorf("国内判定引用 ipcidr：%+v", got)
	}
}

func TestInbounds(t *testing.T) {
	base := snap(rule("m", model.RuleMatch, "", "DIRECT"))
	base.Inbounds = []model.Inbound{
		{ID: "i1", Name: "回家", Type: model.InboundShadowsocks, Port: 8388, Enabled: true, Exit: "g",
			Cipher: "2022-blake3-aes-128-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZg=="},
		{ID: "i2", Name: "直连", Type: model.InboundShadowsocks, Port: 8389, Enabled: true, Exit: "DIRECT",
			Cipher: "2022-blake3-aes-256-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="},
		{ID: "i3", Name: "停用", Type: model.InboundShadowsocks, Port: 7890, Exit: "",
			Cipher: "2022-blake3-chacha20-poly1305", Password: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="},
	}
	if errs := Check(base); errs != nil {
		t.Fatalf("合法入站报错（停用的入站不检查端口占用）：%v", errs)
	}
	tests := []struct {
		name   string
		mutate func(x *model.Inbound)
		want   string
	}{
		{"名称为空", func(x *model.Inbound) { x.Name = " " }, "入站「 」：名称不能为空"},
		{"名称重复", func(x *model.Inbound) { x.Name = "直连" }, "入站「直连」：名称重复"},
		{"协议", func(x *model.Inbound) { x.Type = "vmess" }, "入站「回家」：协议「vmess」不支持"},
		{"端口越界", func(x *model.Inbound) { x.Port = 70000 }, "入站「回家」：端口 70000 不合法，应在 1–65535 之间"},
		{"占用代理端口", func(x *model.Inbound) { x.Port = 7890 }, "入站「回家」：端口 7890 已被代理端口占用"},
		{"占用 DNS 端口", func(x *model.Inbound) { x.Port = 53 }, "入站「回家」：端口 53 已被 DNS 监听端口占用"},
		{"出口 REJECT", func(x *model.Inbound) { x.Exit = "REJECT" }, "入站「回家」：出口不能是 REJECT"},
		{"出口分组不存在", func(x *model.Inbound) { x.Exit = "gone" }, "入站「回家」：出口分组不存在"},
		{"加密方式", func(x *model.Inbound) { x.Cipher = "aes-128-gcm" }, "入站「回家」：加密方式「aes-128-gcm」不支持"},
		{"密钥长度", func(x *model.Inbound) { x.Password = "c2hvcnQ=" }, "入站「回家」：密钥应为 16 字节的 base64，请重新生成"},
		{"密钥不是 base64", func(x *model.Inbound) { x.Password = "!!" }, "入站「回家」：密钥应为 16 字节的 base64，请重新生成"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := base
			after.Inbounds = append([]model.Inbound(nil), base.Inbounds...)
			tt.mutate(&after.Inbounds[0])
			got := Introduced(base, after)
			if len(got) == 0 || got[0].Entity != model.ValidateInbound || got[0].ID != "i1" || got[0].Message != tt.want {
				t.Errorf("Introduced() = %+v", got)
			}
		})
	}
	after := base
	after.Inbounds = append([]model.Inbound(nil), base.Inbounds...)
	after.Inbounds[1].Port = 8388
	if got := Introduced(base, after); len(got) != 1 || got[0].ID != "i2" || got[0].Message != "入站「直连」：端口 8388 已被入站「回家」占用" {
		t.Errorf("两个入站同一端口：%+v", got)
	}
	after.Inbounds[1].Port = 8389
	after.RawOverrides.Mihomo = "listeners:\n  - name: x\n"
	if got := Introduced(base, after); len(got) != 1 || got[0].Message != "mihomo 原始覆盖：不能写「listeners」，它由管理服务根据入站页面生成" {
		t.Errorf("原始覆盖写 listeners：%+v", got)
	}
}
