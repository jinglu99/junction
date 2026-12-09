package model

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func loadSample(t *testing.T) Snapshot {
	t.Helper()
	b, err := os.ReadFile("testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s Snapshot
	if err := dec.Decode(&s); err != nil {
		t.Fatalf("样例与 Snapshot 字段不一致：%v", err)
	}
	return s
}

// 样例按前端 types.ts 的字段名书写；来回转换不丢字段，说明 JSON 标签与前端一致。
func TestJSONMatchesFrontend(t *testing.T) {
	s := loadSample(t)
	raw, _ := os.ReadFile("testdata/snapshot.json")
	var want, got any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("往返后不一致\n原始：%v\n输出：%s", want, out)
	}
}

func TestNormalizeDoesNotMutate(t *testing.T) {
	s := loadSample(t)
	s.Rules[0].Order, s.Rules[1].Order = 10, 5
	before, _ := json.Marshal(s)
	Normalize(s)
	after, _ := json.Marshal(s)
	if !bytes.Equal(before, after) {
		t.Error("Normalize 修改了入参")
	}
}

func TestNormalizeOrder(t *testing.T) {
	s := loadSample(t)
	s.Rules[0].Order, s.Rules[1].Order = 20, 10
	s.Groups[0].Order, s.Groups[1].Order = 7, 7 // 相同 order 按 ID 排
	n := Normalize(s)
	if n.Rules[0].ID != "r2" || n.Rules[0].Order != 0 || n.Rules[1].Order != 1 {
		t.Errorf("规则排序错误：%+v", n.Rules)
	}
	if n.Groups[0].ID != "g-auto" || n.Groups[1].ID != "g-proxy" || n.Groups[1].Order != 1 {
		t.Errorf("分组排序错误：%+v", n.Groups)
	}
}

func TestNormalizeNilSlices(t *testing.T) {
	n := Normalize(Snapshot{Groups: []Group{{ID: "g"}}})
	b, _ := json.Marshal(n)
	if bytes.Contains(b, []byte("null")) {
		t.Errorf("规范化后仍有 null：%s", b)
	}
}

func TestHashEquivalent(t *testing.T) {
	base := loadSample(t)
	h := Hash(base)
	if len(h) != 64 {
		t.Fatalf("哈希长度 %d，期望 64", len(h))
	}
	tests := []struct {
		name   string
		mutate func(s *Snapshot)
	}{
		{"规则 order 数值不同但顺序相同", func(s *Snapshot) { s.Rules[0].Order, s.Rules[1].Order = 100, 200 }},
		{"分组 order 数值不同但顺序相同", func(s *Snapshot) { s.Groups[0].Order, s.Groups[1].Order = -5, 3 }},
		{"规则数组顺序不同", func(s *Snapshot) { s.Rules[0], s.Rules[1] = s.Rules[1], s.Rules[0] }},
		{"规则集数组顺序不同", func(s *Snapshot) { s.RuleSets[0], s.RuleSets[1] = s.RuleSets[1], s.RuleSets[0] }},
		{"nil 与空列表", func(s *Snapshot) { s.Groups[1].Members = nil }},
		{"探测时间变化", func(s *Snapshot) { s.NodeRegions[0].ProbedAt = 1 }},
		{"手动规则集空条目", func(s *Snapshot) { s.RuleSets[0].Entries = []string{} }},
		{"改了又改回", func(s *Snapshot) {
			s.Rules[0].Value = "192.168.0.0/16"
			s.Rules[0].Value = "10.0.0.0/8"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := loadSample(t)
			tt.mutate(&s)
			if got := Hash(s); got != h {
				t.Errorf("哈希变了：%s != %s", got, h)
			}
		})
	}
}

func TestHashChanges(t *testing.T) {
	h := Hash(loadSample(t))
	tests := []struct {
		name   string
		mutate func(s *Snapshot)
	}{
		{"规则顺序", func(s *Snapshot) { s.Rules[0].Order = 5 }},
		{"规则值", func(s *Snapshot) { s.Rules[0].Value = "172.16.0.0/12" }},
		{"订阅地址", func(s *Snapshot) { s.Subscriptions[0].URL = "https://example.com/other" }},
		{"分组成员顺序", func(s *Snapshot) { m := s.Groups[0].Members; m[0], m[1] = m[1], m[0] }},
		{"通用设置", func(s *Snapshot) { s.BaseSettings.MixedPort = 7891 }},
		{"原始覆盖", func(s *Snapshot) { s.RawOverrides.Singbox = `{"a":1}` }},
		{"出口地区", func(s *Snapshot) { s.NodeRegions[0].Country = "JP" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := loadSample(t)
			tt.mutate(&s)
			if Hash(s) == h {
				t.Error("修改后哈希未变")
			}
		})
	}
}

func TestDiff(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(s *Snapshot)
		want   []DiffItem
	}{
		{"无修改", func(s *Snapshot) {}, nil},
		{"只改 order 数值", func(s *Snapshot) { s.Rules[0].Order, s.Rules[1].Order = 10, 20 }, nil},
		{"新增订阅", func(s *Snapshot) {
			s.Subscriptions = append(s.Subscriptions, Subscription{ID: "sub-b", Name: "机场 B"})
		}, []DiffItem{{Kind: DiffAdded, Entity: EntitySubscription, Label: "订阅「机场 B」"}}},
		{"修改订阅地址和间隔", func(s *Snapshot) {
			s.Subscriptions[0].URL = "https://example.com/new?token=other"
			s.Subscriptions[0].Interval = 3600
		}, []DiffItem{{Kind: DiffModified, Entity: EntitySubscription, Label: "订阅「机场 A」", Detail: "修改了 地址、更新间隔"}}},
		{"改成手动订阅", func(s *Snapshot) {
			s.Subscriptions[0].Kind = SubManual
			s.Subscriptions[0].URL = ""
			s.Subscriptions[0].Content = "socks5://1.2.3.4:1080#a"
		}, []DiffItem{{Kind: DiffModified, Entity: EntitySubscription, Label: "订阅「机场 A」", Detail: "修改了 地址、来源、内容"}}},
		{"删除订阅", func(s *Snapshot) { s.Subscriptions = nil },
			[]DiffItem{{Kind: DiffRemoved, Entity: EntitySubscription, Label: "订阅「机场 A」"}}},
		{"修改分组成员和测速", func(s *Snapshot) {
			s.Groups[1].Members = []string{"DIRECT"}
			s.Groups[1].Tolerance = 100
		}, []DiffItem{{Kind: DiffModified, Entity: EntityGroup, Label: "分组「自动」", Detail: "修改了 成员、容差"}}},
		{"分组顺序", func(s *Snapshot) { s.Groups[0].Order = 9 },
			[]DiffItem{{Kind: DiffMoved, Entity: EntityGroup, Label: "分组顺序", Detail: "调整了分组顺序"}}},
		{"末尾新增分组不算调整顺序", func(s *Snapshot) {
			s.Groups = append(s.Groups, Group{ID: "g-z", Name: "末尾", Order: 2})
		}, []DiffItem{{Kind: DiffAdded, Entity: EntityGroup, Label: "分组「末尾」"}}},
		{"修改手动规则集内容", func(s *Snapshot) { s.RuleSets[1].Entries = []string{"DOMAIN,a.com", "DOMAIN,b.com"} },
			[]DiffItem{{Kind: DiffModified, Entity: EntityRuleSet, Label: "规则集「my」（手动，2 条）", Detail: "修改了 内容"}}},
		{"修改远程规则集地址", func(s *Snapshot) {
			s.RuleSets[0].Sources.Mihomo = &RuleSetSource{URL: "https://x/cn.yaml", Format: "yaml"}
		},
			[]DiffItem{{Kind: DiffModified, Entity: EntityRuleSet, Label: "规则集「cn」", Detail: "修改了 地址"}}},
		{"新增规则", func(s *Snapshot) {
			s.Rules = append(s.Rules, Rule{ID: "r3", Order: 2, Type: RuleDomainSuffix, Value: "a.com", Target: "g-proxy", Enabled: true})
		}, []DiffItem{{Kind: DiffAdded, Entity: EntityRule, Label: "规则 DOMAIN-SUFFIX,a.com,代理"}}},
		{"修改规则", func(s *Snapshot) {
			s.Rules[0].Target = "REJECT"
			s.Rules[0].Enabled = false
		}, []DiffItem{{Kind: DiffModified, Entity: EntityRule, Label: "规则 IP-CIDR,10.0.0.0/8,REJECT,no-resolve", Detail: "修改了 目标、启用状态"}}},
		{"删除规则", func(s *Snapshot) { s.Rules = s.Rules[1:] },
			[]DiffItem{{Kind: DiffRemoved, Entity: EntityRule, Label: "规则 IP-CIDR,10.0.0.0/8,DIRECT,no-resolve"}}},
		{"删除规则引用的分组时标记缺失", func(s *Snapshot) {
			s.Groups = s.Groups[1:]
			s.Rules[1].Note = "x"
		}, []DiffItem{
			{Kind: DiffRemoved, Entity: EntityGroup, Label: "分组「代理」"},
			{Kind: DiffModified, Entity: EntityRule, Label: "规则 MATCH,<缺失:g-proxy>", Detail: "修改了 备注"},
		}},
		{"调整规则顺序", func(s *Snapshot) { s.Rules[0].Order, s.Rules[1].Order = 1, 0 },
			[]DiffItem{{Kind: DiffMoved, Entity: EntityRule, Label: "规则顺序", Detail: "调整了规则顺序"}}},
		{"通用设置与原始覆盖", func(s *Snapshot) {
			s.BaseSettings.DNS.Nameservers = append(s.BaseSettings.DNS.Nameservers, "https://8.8.8.8/dns-query")
			s.RawOverrides.Mihomo = ""
			s.RawOverrides.Singbox = `{"log":{}}`
		}, []DiffItem{
			{Kind: DiffModified, Entity: EntityBase, Label: "通用设置", Detail: "修改了端口 / DNS / TUN 等设置"},
			{Kind: DiffModified, Entity: EntityBase, Label: "mihomo 原始覆盖", Detail: "修改了原始覆盖"},
			{Kind: DiffModified, Entity: EntityBase, Label: "sing-box 原始覆盖", Detail: "修改了原始覆盖"},
		}},
		{"新增入站", func(s *Snapshot) {
			s.Inbounds = append(s.Inbounds, Inbound{ID: "in-b", Name: "手机", Type: InboundShadowsocks, Port: 8389})
		}, []DiffItem{{Kind: DiffAdded, Entity: EntityInbound, Label: "入站「手机」"}}},
		{"修改入站端口和密钥", func(s *Snapshot) {
			s.Inbounds[0].Port = 9000
			s.Inbounds[0].Password = "bmV3LXNlY3JldC1rZXktMTY="
		}, []DiffItem{{Kind: DiffModified, Entity: EntityInbound, Label: "入站「回家」", Detail: "修改了 端口、密钥"}}},
		{"删除入站", func(s *Snapshot) { s.Inbounds = nil },
			[]DiffItem{{Kind: DiffRemoved, Entity: EntityInbound, Label: "入站「回家」"}}},
		{"出口地区：只有探测时间变化不算", func(s *Snapshot) { s.NodeRegions[0].ProbedAt++ }, nil},
		{"出口地区变化", func(s *Snapshot) { s.NodeRegions[0].Country = "JP" },
			[]DiffItem{{Kind: DiffModified, Entity: EntityRegion, Label: "节点出口地区映射", Detail: "出口地区探测结果变化"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to := loadSample(t), loadSample(t)
			tt.mutate(&to)
			got := Diff(from, to)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Diff() =\n%+v\n期望\n%+v", got, tt.want)
			}
		})
	}
}

func TestDiffNeverLeaksURL(t *testing.T) {
	from, to := loadSample(t), loadSample(t)
	to.Subscriptions[0].URL = "https://example.com/sub?token=newsecret"
	to.RuleSets[0].Sources.Mihomo.URL = "https://example.com/rs?token=rssecret"
	to.Inbounds[0].Password = "aW5ib3VuZC1rZXktMTZieXQ="
	b, _ := json.Marshal(Diff(from, to))
	for _, s := range []string{"secret", "example.com", "c2VjcmV0", "aW5ib3Vu"} {
		if strings.Contains(string(b), s) {
			t.Errorf("差异中出现了地址内容 %q：%s", s, b)
		}
	}
}

func TestRuleText(t *testing.T) {
	s := loadSample(t)
	tests := []struct {
		rule Rule
		want string
	}{
		{Rule{Type: RuleMatch, Target: "DIRECT"}, "MATCH,DIRECT"},
		{Rule{Type: RuleDomain, Value: "a.com", Target: "g-auto", NoResolve: true}, "DOMAIN,a.com,自动"},
		{Rule{Type: RuleGeoIP, Value: "CN", Target: "DIRECT", NoResolve: true}, "GEOIP,CN,DIRECT,no-resolve"},
		{Rule{Type: RuleRuleSet, Value: "cn", Target: "nope"}, "RULE-SET,cn,<缺失:nope>"},
	}
	for _, tt := range tests {
		if got := RuleText(s, tt.rule); got != tt.want {
			t.Errorf("RuleText(%+v) = %q，期望 %q", tt.rule, got, tt.want)
		}
	}
}

func TestInlineCount(t *testing.T) {
	if got := InlineCount([]string{"# c", "", "  ", "a.com", " b.com ", "#x"}); got != 2 {
		t.Errorf("InlineCount = %d，期望 2", got)
	}
}

func TestClone(t *testing.T) {
	s := loadSample(t)
	c := Clone(s)
	c.Groups[0].Name = "改过"
	c.Rules[0].Value = "改过"
	if s.Groups[0].Name == "改过" || s.Rules[0].Value == "改过" {
		t.Error("修改副本影响了原快照")
	}
}
