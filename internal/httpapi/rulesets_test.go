package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/model"
)

func TestRuleSetsAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	inline := model.RuleSet{Name: "公司内网", Behavior: model.BehaviorDomain, Kind: model.KindInline, Entries: []string{"corp.example", "bad domain"}}
	code, b := e.do("POST", "/api/rulesets", inline, "If-Match", "1")
	if ae := errCode(t, b); code != 422 || len(ae.Errors) != 1 || ae.Errors[0].Line != 2 || ae.Errors[0].Entity != model.ValidateRuleSet {
		t.Fatalf("坏条目应定位到第 2 行：%d %s", code, b)
	}
	inline.Entries = []string{"corp.example", "+.corp.example"}
	code, b = e.do("POST", "/api/rulesets", inline, "If-Match", "1")
	var created struct {
		Version int64
		ID      string
	}
	json.Unmarshal(b, &created)
	if code != 200 || !strings.HasPrefix(created.ID, "r_") {
		t.Fatalf("新建：%d %s", code, b)
	}

	// 规则和 DNS 国内判定按名称引用它
	w, _ := e.st.Working(context.Background())
	s := w.Snapshot
	s.Rules = append([]model.Rule{{ID: "rr", Order: 0, Type: model.RuleRuleSet, Value: "公司内网", Target: "DIRECT", Enabled: true}}, s.Rules...)
	s.BaseSettings.DNS.Domestic.RuleSets = []string{"公司内网"}
	e.st.SaveWorking(context.Background(), s, w.Version)

	inline.Name = "内网"
	if code, b := e.do("PUT", "/api/rulesets/"+created.ID, inline, "If-Match", "3"); code != 200 {
		t.Fatalf("改名：%d %s", code, b)
	}
	w, _ = e.st.Working(context.Background())
	if w.Snapshot.Rules[0].Value != "内网" || w.Snapshot.BaseSettings.DNS.Domestic.RuleSets[0] != "内网" {
		t.Errorf("改名没有同步引用：%+v %v", w.Snapshot.Rules[0], w.Snapshot.BaseSettings.DNS.Domestic.RuleSets)
	}
	if code, _ := e.do("PUT", "/api/rulesets/nope", inline, "If-Match", "4"); code != 404 {
		t.Error("修改不存在的规则集应 404")
	}

	if code, b := e.do("DELETE", "/api/rulesets/"+created.ID, nil, "If-Match", "4"); code != 422 || !strings.Contains(string(b), "仍被 1 条规则引用") {
		t.Errorf("被规则引用：%d %s", code, b)
	}
	w, _ = e.st.Working(context.Background())
	s = w.Snapshot
	s.Rules = s.Rules[1:]
	e.st.SaveWorking(context.Background(), s, w.Version)
	if code, b := e.do("DELETE", "/api/rulesets/"+created.ID, nil, "If-Match", "5"); code != 422 || !strings.Contains(string(b), "国内域名判定") {
		t.Errorf("被 DNS 引用：%d %s", code, b)
	}
	w, _ = e.st.Working(context.Background())
	s = w.Snapshot
	s.BaseSettings.DNS.Domestic.RuleSets = nil
	e.st.SaveWorking(context.Background(), s, w.Version)
	if code, b := e.do("DELETE", "/api/rulesets/"+created.ID, nil, "If-Match", "6"); code != 200 {
		t.Errorf("删除：%d %s", code, b)
	}
	if code, _ := e.do("DELETE", "/api/rulesets/"+created.ID, nil, "If-Match", "7"); code != 404 {
		t.Error("重复删除应 404")
	}
	for _, c := range []struct{ m, p string }{{"POST", "/api/rulesets"}, {"PUT", "/api/rulesets/x"}} {
		if code, _ := e.do(c.m, c.p, "x", "If-Match", "7"); code != 400 {
			t.Errorf("%s %s 坏请求：%d", c.m, c.p, code)
		}
	}
}

func TestRuleSetStatusAndRefresh(t *testing.T) {
	e := newEnv(t)
	e.login()
	remote := model.RuleSet{Name: "cn", Behavior: model.BehaviorDomain, Kind: model.KindRemote, Interval: 86400,
		Sources: model.RuleSetSources{Mihomo: &model.RuleSetSource{URL: "https://x.example/cn.mrs", Format: "mrs"}}}
	_, b := e.do("POST", "/api/rulesets", remote, "If-Match", "1")
	var created struct{ ID string }
	json.Unmarshal(b, &created)
	if code, _ := e.do("POST", "/api/rulesets/"+created.ID+"/refresh", nil); code != 422 {
		t.Error("未应用时不能立即更新")
	}
	if _, b := e.do("GET", "/api/rulesets/status", nil); !strings.Contains(string(b), `"ruleSets":{}`) {
		t.Errorf("未应用时状态 = %s", b)
	}
	e.applySSE("")
	if _, b := e.do("GET", "/api/rulesets/status", nil); !strings.Contains(string(b), `"`+created.ID+`":{"rules":42`) || !strings.Contains(string(b), `"applied":["`+created.ID+`"]`) {
		t.Errorf("状态 = %s", b)
	}
	if code, b := e.do("POST", "/api/rulesets/"+created.ID+"/refresh", nil); code != 200 || !strings.Contains(string(b), "已更新，42 条") {
		t.Errorf("立即更新：%d %s", code, b)
	}
}
