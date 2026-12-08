package export

import (
	"bytes"
	"context"
	"errors"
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
	cases := []struct {
		name    string
		rules   []Rule
		match   string
		viaHome bool
		want    string
	}{
		{"合法", []Rule{ok, {Type: model.RuleRuleSet, Value: "rs-1", Target: "DIRECT"}, {Type: model.RuleIPCIDR, Value: "1.1.1.0/24", Target: "REJECT", NoResolve: true}}, "DIRECT", false, ""},
		{"家里目标", []Rule{{Type: model.RuleDomain, Value: "b.com", Target: HomeTarget}}, HomeTarget, true, ""},
		{"MATCH 不能当额外规则", []Rule{ok, {Type: model.RuleMatch, Target: "DIRECT"}}, "", false, "第 2 条额外规则的类型「MATCH」不支持"},
		{"未知类型", []Rule{{Type: "FOO", Value: "x", Target: "DIRECT"}}, "", false, "第 1 条额外规则的类型「FOO」不支持"},
		{"值为空", []Rule{{Type: model.RuleDomain, Value: " ", Target: "DIRECT"}}, "", false, "第 1 条额外规则的值不能为空"},
		{"值含逗号", []Rule{{Type: model.RuleDomain, Value: "a.com,DIRECT", Target: "DIRECT"}}, "", false, "不能包含逗号"},
		{"规则集不存在", []Rule{{Type: model.RuleRuleSet, Value: "rs-gone", Target: "DIRECT"}}, "", false, "第 1 条额外规则引用的规则集不存在"},
		{"规则集按名称引用不认", []Rule{{Type: model.RuleRuleSet, Value: "google", Target: "DIRECT"}}, "", false, "规则集不存在"},
		{"分组不存在", []Rule{{Type: model.RuleDomain, Value: "a.com", Target: "g-gone"}}, "", false, "第 1 条额外规则的目标分组不存在"},
		{"不经家里不能选家里", []Rule{{Type: model.RuleDomain, Value: "a.com", Target: HomeTarget}}, "", false, "没有选经家里上网"},
		{"兜底分组不存在", nil, "g-gone", false, "兜底的目标分组不存在"},
		{"兜底家里但不经家里", nil, HomeTarget, false, "兜底的目标是“家里”"},
		{"备注太长", []Rule{{Type: model.RuleDomain, Value: "a.com", Target: "DIRECT", Note: long}}, "", false, "备注不超过"},
		{"太多", make([]Rule, maxRules+1), "", false, "最多"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckRules(s, c.rules, c.match, c.viaHome)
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

	// 新建时就校验
	if _, err := m.Create(ctx, Options{Name: "x", Rules: []Rule{{Type: model.RuleDomain, Value: "a.com", Target: HomeTarget}}}); !errors.Is(err, ErrRules) {
		t.Fatalf("不经家里却选家里：err = %v", err)
	}
	rules := []Rule{
		{Type: model.RuleRuleSet, Value: "rs-1", Target: HomeTarget, Note: "谷歌走家里"},
		{Type: model.RuleIPCIDR, Value: "10.0.0.0/8", Target: "DIRECT", NoResolve: true},
	}
	link, err := m.Create(ctx, Options{Name: "iPhone", ViaInbound: "in-1", Rules: rules, MatchTarget: "DIRECT"})
	if err != nil || len(link.Rules) != 2 || link.MatchTarget != "DIRECT" {
		t.Fatalf("Create = %+v (%v)", link, err)
	}
	if got, err := m.Get(ctx, link.ID); err != nil || len(got.Rules) != 2 || got.Rules[0].Note != "谷歌走家里" {
		t.Fatalf("Get = %+v (%v)", got, err)
	}
	body, _, err := m.Preview(ctx, link.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	want := "rules:\n  - RULE-SET,google,家里（回家） # 谷歌走家里\n  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve\n  - MATCH,DIRECT\n"
	if !bytes.Contains(body, []byte(want)) {
		t.Errorf("规则段应为额外规则在前、兜底改为直连：\n%s", body)
	}

	// 改回订阅节点时，用到“家里”的规则不能保存
	empty := ""
	if _, err := m.Update(ctx, link.ID, Patch{ViaInbound: &empty}); !errors.Is(err, ErrRules) {
		t.Errorf("改回订阅节点：err = %v，期望 ErrRules", err)
	}
	// 清空规则、兜底改沿用主规则
	none := []Rule{}
	got, err := m.Update(ctx, link.ID, Patch{Rules: &none, MatchTarget: &empty})
	if err != nil || len(got.Rules) != 0 || got.MatchTarget != "" {
		t.Fatalf("清空 = %+v (%v)", got, err)
	}
	body, _, _ = m.Preview(ctx, link.ID, false)
	if !bytes.Contains(body, []byte("rules:\n  - MATCH,代理\n")) {
		t.Errorf("清空后应只剩主规则：\n%s", body)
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
