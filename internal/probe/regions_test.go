package probe

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dlclark/regexp2"

	"github.com/jinglu99/junction/internal/model"
)

var probedAt = time.Unix(1700000000, 0)

// counter 依次生成 g1、g2……
func counter() func() string {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("g%d", n)
	}
}

func base() *model.Snapshot {
	return &model.Snapshot{
		Subscriptions: []model.Subscription{{ID: "s1", Name: "机场", URL: "https://a.test/sub", Interval: 3600, Enabled: true}},
		Groups:        []model.Group{{ID: "manual", Name: "常用", Type: model.GroupSelect, Members: []string{"DIRECT"}, Order: 1}},
	}
}

type brief struct{ id, name, typ, filter, exclude, auto string }

// briefGroups 按页面上的显示顺序（order）列出分组。
func briefGroups(s *model.Snapshot) []brief {
	ordered := make([]model.Group, len(s.Groups))
	copy(ordered, s.Groups)
	slices.SortStableFunc(ordered, func(a, b model.Group) int { return a.Order - b.Order })
	out := make([]brief, 0, len(ordered))
	for _, g := range ordered {
		out = append(out, brief{g.ID, g.Name, string(g.Type), g.Filter, g.ExcludeFilter, g.Auto})
	}
	return out
}

func hk(name string) NodeResult { return NodeResult{Name: name, Country: "HK"} }
func us(name string) NodeResult { return NodeResult{Name: name, Country: "US"} }
func jp(name string) NodeResult { return NodeResult{Name: name, Country: "JP"} }
func bad(name string) NodeResult {
	return NodeResult{Name: name, Error: "节点不通或太慢，超时了"}
}

func TestApplyRegions(t *testing.T) {
	t.Run("第一次探测：每个地区一个分组，外加兜底分组；没探测到的不记录", func(t *testing.T) {
		s := base()
		rep := ApplyRegions(s, "s1", []NodeResult{hk("b"), hk("a"), jp("c"), bad("d")}, probedAt, counter())
		want := []brief{
			{"manual", "常用", "select", "", "", ""},
			{"g1", "机场-香港", "url-test", "^(a|b)$", "", "region"},
			{"g2", "机场-日本", "url-test", "^(c)$", "", "region"},
			{"g3", "机场-未分类", "select", "", "^(a|b|c)$", "fallback"},
		}
		if got := briefGroups(s); !reflect.DeepEqual(got, want) {
			t.Errorf("分组不对：\n得到 %v\n应为 %v", got, want)
		}
		if !reflect.DeepEqual(rep, Report{Groups: []string{"机场-香港", "机场-日本", "机场-未分类"}, Unknown: []string{"d"}}) {
			t.Errorf("报告不对：%+v", rep)
		}
		regions := []model.NodeRegion{
			{SubscriptionID: "s1", NodeName: "b", Country: "HK", ProbedAt: probedAt.UnixMilli()},
			{SubscriptionID: "s1", NodeName: "a", Country: "HK", ProbedAt: probedAt.UnixMilli()},
			{SubscriptionID: "s1", NodeName: "c", Country: "JP", ProbedAt: probedAt.UnixMilli()},
		}
		if !reflect.DeepEqual(s.NodeRegions, regions) {
			t.Errorf("探测记录不对：%+v", s.NodeRegions)
		}
		g := s.Groups[1]
		if g.Providers[0] != "s1" || g.TestURL != defaultTestURL || g.TestInterval != defaultTestInterval || g.Tolerance != defaultTolerance || g.Order != 2 {
			t.Errorf("地区分组的字段不对：%+v", g)
		}
	})

	t.Run("重新探测：原地更新，没节点的地区分组删掉，探测记录整体替换", func(t *testing.T) {
		s := base()
		next := counter()
		ApplyRegions(s, "s1", []NodeResult{hk("b"), hk("a"), jp("c"), bad("d")}, probedAt, next)
		rep := ApplyRegions(s, "s1", []NodeResult{hk("a"), us("c"), bad("d")}, probedAt.Add(time.Hour), next)
		want := []brief{
			{"manual", "常用", "select", "", "", ""},
			{"g1", "机场-香港", "url-test", "^(a)$", "", "region"},
			{"g4", "机场-美国", "url-test", "^(c)$", "", "region"},
			{"g3", "机场-未分类", "select", "", "^(a|c)$", "fallback"},
		}
		if got := briefGroups(s); !reflect.DeepEqual(got, want) {
			t.Errorf("分组不对：\n得到 %v\n应为 %v", got, want)
		}
		if !reflect.DeepEqual(rep, Report{Groups: []string{"机场-香港", "机场-美国", "机场-未分类"}, Unknown: []string{"d"}}) {
			t.Errorf("报告不对：%+v", rep)
		}
		if last := briefGroups(s)[len(briefGroups(s))-1]; last.name != "机场-未分类" {
			t.Errorf("显示时兜底分组应排在最后：%v", briefGroups(s))
		}
		if len(s.NodeRegions) != 2 || s.NodeRegions[0].NodeName != "a" || s.NodeRegions[1].Country != "US" || s.NodeRegions[1].ProbedAt != probedAt.Add(time.Hour).UnixMilli() {
			t.Errorf("探测记录应整体替换：%+v", s.NodeRegions)
		}
	})

	t.Run("没节点了的地区分组如果还被引用（规则目标、别的分组的成员）就留着", func(t *testing.T) {
		s := base()
		next := counter()
		ApplyRegions(s, "s1", []NodeResult{hk("a"), jp("c")}, probedAt, next)
		s.Rules = []model.Rule{{ID: "r1", Order: 1, Type: model.RuleMatch, Target: "g2", Enabled: true}}
		s.Groups[0].Members = append(s.Groups[0].Members, "g1")
		rep := ApplyRegions(s, "s1", []NodeResult{hk("a")}, probedAt, next)
		want := []brief{
			{"manual", "常用", "select", "", "", ""},
			{"g1", "机场-香港", "url-test", "^(a)$", "", "region"},
			{"g2", "机场-日本", "url-test", "^(c)$", "", "region"},
			{"g3", "机场-未分类", "select", "", "^(a)$", "fallback"},
		}
		if got := briefGroups(s); !reflect.DeepEqual(got, want) {
			t.Errorf("分组不对：\n得到 %v\n应为 %v", got, want)
		}
		if !reflect.DeepEqual(rep.Groups, []string{"机场-香港", "机场-未分类"}) {
			t.Errorf("报告里只应有本次更新的分组：%v", rep.Groups)
		}
	})

	t.Run("名字被不是自动生成的分组占用：不动它，其余照常，在报告里说明", func(t *testing.T) {
		s := base()
		s.Groups = append(s.Groups,
			model.Group{ID: "mine", Name: "机场-香港", Type: model.GroupSelect, Members: []string{"DIRECT"}, Order: 2},
			model.Group{ID: "mine2", Name: "机场-未分类", Type: model.GroupSelect, Members: []string{"REJECT"}, Order: 3})
		rep := ApplyRegions(s, "s1", []NodeResult{hk("a"), jp("c")}, probedAt, counter())
		want := []brief{
			{"manual", "常用", "select", "", "", ""},
			{"mine", "机场-香港", "select", "", "", ""},
			{"mine2", "机场-未分类", "select", "", "", ""},
			{"g1", "机场-日本", "url-test", "^(c)$", "", "region"},
		}
		if got := briefGroups(s); !reflect.DeepEqual(got, want) {
			t.Errorf("分组不对：\n得到 %v\n应为 %v", got, want)
		}
		wantIssues := []string{"分组「机场-香港」已经存在且不是自动生成的，没有改动它", "分组「机场-未分类」已经存在且不是自动生成的，没有改动它"}
		if !reflect.DeepEqual(rep, Report{Groups: []string{"机场-日本"}, Issues: wantIssues}) {
			t.Errorf("报告不对：%+v", rep)
		}
	})

	t.Run("全部没探测到：只有兜底分组，不排除任何节点", func(t *testing.T) {
		s := base()
		rep := ApplyRegions(s, "s1", []NodeResult{bad("a"), bad("b")}, probedAt, counter())
		want := []brief{{"manual", "常用", "select", "", "", ""}, {"g1", "机场-未分类", "select", "", "", "fallback"}}
		if got := briefGroups(s); !reflect.DeepEqual(got, want) || len(s.NodeRegions) != 0 {
			t.Errorf("分组不对：得到 %v", got)
		}
		if !reflect.DeepEqual(rep, Report{Groups: []string{"机场-未分类"}, Unknown: []string{"a", "b"}}) {
			t.Errorf("报告不对：%+v", rep)
		}
	})

	t.Run("订阅不存在；别的订阅的自动分组不受影响", func(t *testing.T) {
		s := base()
		s.Subscriptions = append(s.Subscriptions, model.Subscription{ID: "s2", Name: "机场B", URL: "https://b.test/sub", Interval: 3600, Enabled: true})
		s.Groups = append(s.Groups, model.Group{ID: "gb", Name: "机场B-香港", Type: model.GroupURLTest, Providers: []string{"s2"}, Filter: "^(x)$", Auto: "region", Order: 2})
		if rep := ApplyRegions(s, "nope", nil, probedAt, counter()); len(rep.Issues) != 1 || len(rep.Groups) != 0 {
			t.Errorf("订阅不存在时应只报告问题：%+v", rep)
		}
		next := counter()
		ApplyRegions(s, "s1", []NodeResult{hk("a")}, probedAt, next)
		if i := 1; s.Groups[i].Name != "机场B-香港" || s.Groups[i].Filter != "^(x)$" {
			t.Errorf("别的订阅的自动分组被改动了：%+v", s.Groups[i])
		}
	})
}

func TestNameList(t *testing.T) {
	if nameList(nil) != "" {
		t.Error("空列表应返回空串")
	}
	// 生成的正则要能被内核同款的 regexp2 编译，并且只精确匹配这些节点
	for _, names := range [][]string{{"香港 01"}, {"HK (01)", "a|b", "c.*d", "^e$"}, {"东京"}} {
		re, err := regexp2.Compile(nameList(names), regexp2.None)
		if err != nil {
			t.Fatalf("%v 生成的正则 %q 编译失败：%v", names, nameList(names), err)
		}
		for _, n := range names {
			if ok, _ := re.MatchString(n); !ok {
				t.Errorf("%q 应匹配 %q", nameList(names), n)
			}
			if ok, _ := re.MatchString("x" + n); ok {
				t.Errorf("%q 不应匹配前缀多一个字符的名字 %q", nameList(names), "x"+n)
			}
		}
	}
}

// 被订阅当作前置代理的地区分组不能被自动清理（D63）。
func TestReferencedByDialerGroup(t *testing.T) {
	s := model.Snapshot{Subscriptions: []model.Subscription{{ID: "s", DialerGroup: "hk"}}}
	if !referenced(s, "hk") || referenced(s, "jp") {
		t.Error("前置代理引用判断不对")
	}
}
