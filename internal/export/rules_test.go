package export

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

func rulesSnap() model.Snapshot {
	return model.Snapshot{
		Groups:       []model.Group{{ID: "g-1", Name: "代理", Type: model.GroupSelect, Members: []string{"DIRECT"}}},
		RuleSets:     []model.RuleSet{{ID: "rs-1", Name: "google", Behavior: model.BehaviorClassical, Kind: model.KindInline, Entries: []string{"DOMAIN,google.com"}}},
		Rules:        []model.Rule{{ID: "r-1", Order: 1, Type: model.RuleMatch, Target: "g-1", Enabled: true}},
		Inbounds:     []model.Inbound{{ID: "in-1", Name: "回家", Type: model.InboundShadowsocks, Port: 8388, Enabled: true, Cipher: "2022-blake3-aes-128-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZg=="}},
		BaseSettings: model.BaseSettings{MixedPort: 7890, LogLevel: "info", DNS: model.DNS{Listen: "0.0.0.0:53", Mode: "redir-host"}},
	}
}

func TestCheckRules(t *testing.T) {
	s := rulesSnap()
	ok := Rule{Type: model.RuleDomainSuffix, Value: "a.com", Target: "g-1"}
	long := strings.Repeat("字", maxNoteRunes+1)
	subs := ScopeOf("", false, false)
	home := ScopeOf("in-1", false, false)
	both := ScopeOf("in-1", true, false)
	cases := []struct {
		name  string
		rules []Rule
		match string
		sc    Scope
		want  string
	}{
		{"合法", []Rule{ok, {Type: model.RuleRuleSet, Value: "rs-1", Target: "DIRECT"}, {Type: model.RuleIPCIDR, Value: "1.1.1.0/24", Target: "REJECT", NoResolve: true}}, "DIRECT", subs, ""},
		{"沿用主规则可以不设兜底", []Rule{ok}, "", subs, ""},
		{"经家里选家里", []Rule{{Type: model.RuleDomain, Value: "b.com", Target: HomeTarget}}, HomeTarget, home, ""},
		{"经家里 + 订阅节点可选分组", []Rule{ok, {Type: model.RuleDomain, Value: "b.com", Target: HomeTarget}}, "g-1", both, ""},
		{"只经家里不能选分组", []Rule{ok}, HomeTarget, home, "第 1 条分流规则的目标是分组，但只经家里时不导出分组"},
		{"只经家里兜底不能选分组", nil, "g-1", home, "兜底的目标是分组"},
		{"独立规则要兜底", []Rule{{Type: model.RuleDomain, Value: "b.com", Target: "DIRECT"}}, "", home, "独立规则需要选兜底"},
		{"订阅节点独立规则也要兜底", nil, "", ScopeOf("", false, true), "独立规则需要选兜底"},
		{"MATCH 不能当额外规则", []Rule{ok, {Type: model.RuleMatch, Target: "DIRECT"}}, "", subs, "第 2 条额外规则的类型「MATCH」不支持"},
		{"未知类型", []Rule{{Type: "FOO", Value: "x", Target: "DIRECT"}}, "", subs, "第 1 条额外规则的类型「FOO」不支持"},
		{"值为空", []Rule{{Type: model.RuleDomain, Value: " ", Target: "DIRECT"}}, "", subs, "第 1 条额外规则的值不能为空"},
		{"值含逗号", []Rule{{Type: model.RuleDomain, Value: "a.com,DIRECT", Target: "DIRECT"}}, "", subs, "不能包含逗号"},
		{"规则集不存在", []Rule{{Type: model.RuleRuleSet, Value: "rs-gone", Target: "DIRECT"}}, "", subs, "第 1 条额外规则引用的规则集不存在"},
		{"规则集按名称引用不认", []Rule{{Type: model.RuleRuleSet, Value: "google", Target: "DIRECT"}}, "", subs, "规则集不存在"},
		{"分组不存在", []Rule{{Type: model.RuleDomain, Value: "a.com", Target: "g-gone"}}, "", subs, "第 1 条额外规则的目标分组不存在"},
		{"不经家里不能选家里", []Rule{{Type: model.RuleDomain, Value: "a.com", Target: HomeTarget}}, "", subs, "没有选经家里上网"},
		{"兜底分组不存在", nil, "g-gone", subs, "兜底的目标分组不存在"},
		{"兜底家里但不经家里", nil, HomeTarget, subs, "兜底的目标是“家里”"},
		{"备注太长", []Rule{{Type: model.RuleDomain, Value: "a.com", Target: "DIRECT", Note: long}}, "", subs, "备注不超过"},
		{"额外规则太多", make([]Rule, maxRules+1), "", subs, "额外规则最多 200 条"},
		{"独立规则太多", make([]Rule, maxOwnRules+1), "DIRECT", home, "分流规则最多 1000 条"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckRules(s, c.rules, c.match, c.sc)
			if c.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if !errors.Is(err, ErrRules) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v，期望包含 %q", err, c.want)
			}
		})
	}
	// 独立规则 1000 条以内可以保存
	many := make([]Rule, maxOwnRules)
	for i := range many {
		many[i] = Rule{Type: model.RuleDomain, Value: "a.com", Target: "DIRECT"}
	}
	if err := CheckRules(s, many, "DIRECT", home); err != nil {
		t.Errorf("1000 条独立规则：%v", err)
	}
}

func TestCopyMainRules(t *testing.T) {
	s := model.Snapshot{
		Groups: []model.Group{
			{ID: "g-proxy", Name: "代理", Type: model.GroupSelect, Members: []string{"g-auto", "DIRECT"}},
			{ID: "g-auto", Name: "自动", Type: model.GroupURLTest, Providers: []string{"sub-1"}},
			{ID: "g-cn", Name: "国内", Type: model.GroupSelect, Members: []string{"g-direct", "g-proxy"}},
			{ID: "g-direct", Name: "直连组", Type: model.GroupSelect, Members: []string{"DIRECT"}},
			{ID: "g-block", Name: "广告", Type: model.GroupSelect, Members: []string{"REJECT", "DIRECT"}},
			{ID: "g-loop", Name: "环", Type: model.GroupSelect, Members: []string{"g-loop"}},
		},
		RuleSets: []model.RuleSet{{ID: "rs-1", Name: "google"}},
		Rules: []model.Rule{
			{Type: model.RuleRuleSet, Value: "google", Target: "g-proxy", Enabled: true, Note: "谷歌"},
			{Type: model.RuleRuleSet, Value: "gone", Target: "g-proxy", Enabled: true},
			{Type: model.RuleDomainSuffix, Value: "cn", Target: "g-cn", Enabled: true},
			{Type: model.RuleDomain, Value: "ad.com", Target: "g-block", Enabled: true},
			{Type: model.RuleDomain, Value: "loop.com", Target: "g-loop", Enabled: true},
			{Type: model.RuleIPCIDR, Value: "10.0.0.0/8", Target: "DIRECT", NoResolve: true, Enabled: true},
			{Type: model.RuleDomain, Value: "off.com", Target: "DIRECT", Enabled: false},
			{Type: model.RuleMatch, Target: "g-proxy", Enabled: true},
		},
	}
	// 只经家里：分组按默认出口换算，规则集按名称换成 ID，引用不存在的规则集跳过，停用的不复制
	rules, match := CopyMainRules(s, ScopeOf("in-1", false, true))
	want := []Rule{
		{Type: model.RuleRuleSet, Value: "rs-1", Target: HomeTarget, Note: "谷歌"},
		{Type: model.RuleDomainSuffix, Value: "cn", Target: "DIRECT"},
		{Type: model.RuleDomain, Value: "ad.com", Target: "REJECT"},
		{Type: model.RuleDomain, Value: "loop.com", Target: HomeTarget},
		{Type: model.RuleIPCIDR, Value: "10.0.0.0/8", Target: "DIRECT", NoResolve: true},
	}
	if !reflect.DeepEqual(rules, want) || match != HomeTarget {
		t.Errorf("只经家里 = %+v / %s", rules, match)
	}
	if err := CheckRules(s, rules, match, ScopeOf("in-1", false, true)); err != nil {
		t.Errorf("复制结果应能直接保存：%v", err)
	}
	// 带分组时目标不变
	rules, match = CopyMainRules(s, ScopeOf("in-1", true, true))
	if rules[0].Target != "g-proxy" || rules[1].Target != "g-cn" || match != "g-proxy" {
		t.Errorf("带分组 = %+v / %s", rules, match)
	}
	// 没有 MATCH 时兜底直连
	if _, m := CopyMainRules(model.Snapshot{}, ScopeOf("", false, true)); m != "DIRECT" {
		t.Errorf("没有 MATCH 时兜底 = %s", m)
	}
}

func TestExportRules(t *testing.T) {
	ctx := context.Background()
	m, st, _ := openTestManager(t)
	snap := rulesSnap()
	if _, err := st.SaveWorking(ctx, snap, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordApplied(ctx, store.Revision{CreatedAt: 1000, Snapshot: snap, Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "inbound_host", "home.example.com"); err != nil {
		t.Fatal(err)
	}

	// 订阅节点 + 沿用主规则：额外规则排在主规则前面，兜底改写
	extra, err := m.Create(ctx, Options{Name: "平板", Rules: []Rule{{Type: model.RuleDomain, Value: "a.com", Target: "g-1"}}, MatchTarget: "DIRECT"})
	if err != nil || extra.OwnRules {
		t.Fatalf("Create = %+v (%v)", extra, err)
	}
	body, _, err := m.Preview(ctx, extra.ID, false)
	if err != nil || !bytes.Contains(body, []byte("rules:\n  - DOMAIN,a.com,代理\n  - MATCH,DIRECT\n")) {
		t.Errorf("沿用主规则：%v\n%s", err, body)
	}

	// 经家里：只能独立规则，新建时就校验
	if _, err := m.Create(ctx, Options{Name: "x", ViaInbound: "in-1", Rules: []Rule{{Type: model.RuleDomain, Value: "a.com", Target: "g-1"}}, MatchTarget: "DIRECT"}); !errors.Is(err, ErrRules) {
		t.Fatalf("只经家里却选分组：err = %v", err)
	}
	rules := []Rule{
		{Type: model.RuleRuleSet, Value: "rs-1", Target: HomeTarget, Note: "谷歌走家里"},
		{Type: model.RuleIPCIDR, Value: "10.0.0.0/8", Target: "DIRECT", NoResolve: true},
	}
	link, err := m.Create(ctx, Options{Name: "iPhone", ViaInbound: "in-1", Rules: rules, MatchTarget: "DIRECT"})
	if err != nil || len(link.Rules) != 2 || link.MatchTarget != "DIRECT" || !link.OwnRules {
		t.Fatalf("Create = %+v (%v)", link, err)
	}
	if got, err := m.Get(ctx, link.ID); err != nil || len(got.Rules) != 2 || got.Rules[0].Note != "谷歌走家里" || !got.OwnRules {
		t.Fatalf("Get = %+v (%v)", got, err)
	}
	body, _, err = m.Preview(ctx, link.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	want := "rules:\n  - RULE-SET,google,家里（回家） # 谷歌走家里\n  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve\n  - MATCH,DIRECT\n"
	if !bytes.HasSuffix(body, []byte(want)) || bytes.Contains(body, []byte("proxy-groups")) {
		t.Errorf("独立规则只有自己的规则和兜底、不导出分组：\n%s", body)
	}

	// 改回订阅节点：仍是独立规则，用到“家里”的规则不能保存
	empty := ""
	if _, err := m.Update(ctx, link.ID, Patch{ViaInbound: &empty}); !errors.Is(err, ErrRules) || !strings.Contains(err.Error(), "第 1 条分流规则") {
		t.Errorf("改回订阅节点：err = %v，期望 ErrRules", err)
	}
	// 订阅节点下切回沿用主规则
	none := []Rule{}
	no := false
	got, err := m.Update(ctx, link.ID, Patch{ViaInbound: &empty, Rules: &none, MatchTarget: &empty, OwnRules: &no})
	if err != nil || len(got.Rules) != 0 || got.MatchTarget != "" || got.OwnRules {
		t.Fatalf("切回沿用主规则 = %+v (%v)", got, err)
	}
	body, _, _ = m.Preview(ctx, link.ID, false)
	if !bytes.Contains(body, []byte("rules:\n  - MATCH,代理\n")) {
		t.Errorf("沿用主规则后应只剩主规则：\n%s", body)
	}

	// 已应用版本里删掉规则集后，导出报错并定位到第几条；改名等其他修改不受影响
	one := []Rule{{Type: model.RuleRuleSet, Value: "rs-1", Target: "g-1"}}
	if _, err := m.Update(ctx, link.ID, Patch{Rules: &one}); err != nil {
		t.Fatal(err)
	}
	gone := rulesSnap()
	gone.RuleSets = nil
	if _, err := st.RecordApplied(ctx, store.Revision{CreatedAt: 2000, Snapshot: gone, Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Preview(ctx, link.ID, false); !errors.Is(err, ErrRules) || !strings.Contains(err.Error(), "第 1 条额外规则") {
		t.Errorf("规则集被删后 Preview err = %v", err)
	}
	if _, ok, err := m.Fetch(ctx, link.Token, "192.168.1.2", "lan", false); ok || !errors.Is(err, ErrRules) {
		t.Errorf("规则集被删后 Fetch ok=%v err=%v", ok, err)
	}
	name := "新名字"
	if _, err := m.Update(ctx, link.ID, Patch{Name: &name}); err != nil {
		t.Errorf("规则失效时改名应放行：%v", err)
	}
}

func TestConvertLegacy(t *testing.T) {
	ctx := context.Background()
	m, st, _ := openTestManager(t)
	snap := rulesSnap()
	snap.Rules = []model.Rule{
		{ID: "r-0", Order: 0, Type: model.RuleRuleSet, Value: "google", Target: "g-1", Enabled: true},
		{ID: "r-1", Order: 1, Type: model.RuleMatch, Target: "g-1", Enabled: true},
	}
	// D61 之前的旧链接：经家里但沿用主规则（直接写库）
	legacy := func(id, hash, match string, rules string) {
		if err := st.CreateExportLink(ctx, store.ExportLinkRow{ID: id, Name: id, TokenHash: hash, TokenEnc: []byte{1}, ViaInbound: "in-1", Rules: rules, MatchTarget: match}); err != nil {
			t.Fatal(err)
		}
	}
	legacy("old-a", "h1", "", `[{"type":"IP-CIDR","value":"192.168.0.0/24","target":"HOME","noResolve":true,"note":"h1"},{"type":"DOMAIN","value":"x.com","target":"g-1"}]`)
	legacy("old-b", "h2", "DIRECT", "[]")
	if err := st.CreateExportLink(ctx, store.ExportLinkRow{ID: "subs", Name: "subs", TokenHash: "h3", TokenEnc: []byte{1}}); err != nil {
		t.Fatal(err)
	}

	// 还没有已应用版本：只保留额外规则（目标不换算），兜底家里或原来的直连
	if _, err := st.SaveWorking(ctx, snap, 0); err != nil {
		t.Fatal(err)
	}
	n, err := m.ConvertLegacy(ctx)
	if err != nil || n != 2 {
		t.Fatalf("ConvertLegacy = %d (%v)", n, err)
	}
	get := func(id string) Link {
		row, err := st.ExportLink(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		l := rowToLink(row, "")
		if l.Rules, err = decodeRules(row.Rules); err != nil {
			t.Fatal(err)
		}
		return l
	}
	a, b, s := get("old-a"), get("old-b"), get("subs")
	if !a.OwnRules || a.MatchTarget != HomeTarget || len(a.Rules) != 2 || !b.OwnRules || b.MatchTarget != "DIRECT" || s.OwnRules {
		t.Errorf("没有已应用版本时：a=%+v b=%+v subs=%+v", a, b, s)
	}
	if n, err := m.ConvertLegacy(ctx); err != nil || n != 0 {
		t.Errorf("再次转换 = %d (%v)，期望 0", n, err)
	}

	// 有已应用版本：额外规则在前、后接复制的主规则，分组目标换成默认出口
	legacy("old-c", "h4", "", `[{"type":"IP-CIDR","value":"192.168.0.0/24","target":"HOME","noResolve":true,"note":"h1"}]`)
	if _, err := st.RecordApplied(ctx, store.Revision{CreatedAt: 1000, Snapshot: snap, Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}
	if n, err := m.ConvertLegacy(ctx); err != nil || n != 1 {
		t.Fatalf("ConvertLegacy = %d (%v)", n, err)
	}
	c := get("old-c")
	want := []Rule{
		{Type: model.RuleIPCIDR, Value: "192.168.0.0/24", Target: HomeTarget, NoResolve: true, Note: "h1"},
		{Type: model.RuleRuleSet, Value: "rs-1", Target: "DIRECT"},
	}
	if !c.OwnRules || !reflect.DeepEqual(c.Rules, want) || c.MatchTarget != "DIRECT" {
		t.Errorf("转换后 = %+v", c)
	}
	if err := st.SetSetting(ctx, "inbound_host", "home.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Preview(ctx, "old-c", false); err != nil {
		t.Errorf("转换后的链接应能导出：%v", err)
	}
}
