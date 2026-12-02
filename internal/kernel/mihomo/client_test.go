package mihomo

import (
	"context"
	"encoding/json"
	"github.com/jinglu99/junction/internal/model"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientReload(t *testing.T) {
	var gotPath, gotAuth, gotQuery, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotQuery, gotAuth = r.Method, r.URL.RawQuery, r.Header.Get("Authorization")
		var body struct{ Path string }
		json.NewDecoder(r.Body).Decode(&body)
		gotPath = body.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL + "/", Secret: "s3"}
	if err := c.Reload(context.Background(), "/data/mihomo/config.yaml"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut || gotQuery != "force=true" || gotAuth != "Bearer s3" || gotPath != "/data/mihomo/config.yaml" {
		t.Errorf("请求 = %s ?%s auth=%q path=%q", gotMethod, gotQuery, gotAuth, gotPath)
	}
}

func TestClientVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/version" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"meta":true,"version":"v1.19.34"}`))
	}))
	defer srv.Close()
	v, err := (&Client{BaseURL: srv.URL}).Version(context.Background())
	if err != nil || v != "v1.19.34" {
		t.Errorf("Version = %q, %v", v, err)
	}
}

func TestClientErrors(t *testing.T) {
	// 处理函数不读请求体时，服务端察觉不到客户端断开；关闭服务前显式放行。
	release := make(chan struct{})
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"secret 不对", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
			"secret 与内核配置不一致"},
		{"内核报错（JSON）", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"message":"Body invalid"}`))
		}, "内核返回错误（HTTP 400）：Body invalid"},
		{"内核报错（文本）", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("oops\n"))
		}, "内核返回错误（HTTP 500）：oops"},
		{"超时", func(w http.ResponseWriter, r *http.Request) { <-release }, "无法连接内核 API"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := (&Client{BaseURL: srv.URL}).Reload(ctx, "/x")
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "热加载失败") {
				t.Errorf("err = %v，期望包含 %q", err, tt.want)
			}
			if tt.name == "超时" {
				close(release)
			}
		})
	}

	if _, err := (&Client{BaseURL: "http://127.0.0.1:1"}).Version(context.Background()); err == nil || !strings.Contains(err.Error(), "请确认内核正在运行") {
		t.Errorf("连接失败 err = %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not json")) }))
	defer srv.Close()
	if _, err := (&Client{BaseURL: srv.URL}).Version(context.Background()); err == nil || !strings.Contains(err.Error(), "解析内核版本") {
		t.Errorf("坏响应 err = %v", err)
	}
	if err := (&Client{BaseURL: "://bad"}).Reload(context.Background(), "/x"); err == nil {
		t.Error("非法地址应报错")
	}
}

func TestClientProviders(t *testing.T) {
	var refreshed string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			refreshed = r.URL.EscapedPath()
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/providers/proxies":
			w.Write([]byte(`{"providers":{
				"机场 A":{"name":"机场 A","vehicleType":"HTTP","updatedAt":"2026-12-02T10:00:00Z","proxies":[{},{},{}],
					"subscriptionInfo":{"Upload":1,"Download":2,"Total":30,"Expire":1800000000}},
				"新订阅":{"name":"新订阅","vehicleType":"HTTP","updatedAt":"0001-01-01T00:00:00Z","proxies":[]},
				"default":{"name":"default","vehicleType":"Compatible","proxies":[{}]}}}`))
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	a := &Adapter{Client: c, Validator: Validator{DataDir: "/data/mihomo"}}
	if err := a.RefreshSubscription(context.Background(), "机场 A"); err != nil || refreshed != "/providers/proxies/%E6%9C%BA%E5%9C%BA%20A" {
		t.Errorf("刷新：%v %q", err, refreshed)
	}
	m, err := a.Subscriptions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m["机场 A"].Nodes != 3 || m["机场 A"].Total != 30 || m["机场 A"].Expire != 1800000000 || m["机场 A"].UpdatedAt == 0 || m["新订阅"].UpdatedAt != 0 {
		t.Errorf("订阅状态 = %+v", m)
	}
	if p := a.SubscriptionCache("s1"); p != "/data/mihomo/providers/proxy/s1.yaml" {
		t.Errorf("缓存路径 = %q", p)
	}
	remote := model.RuleSet{ID: "r1", Kind: model.KindRemote, Sources: model.RuleSetSources{Mihomo: &model.RuleSetSource{URL: "https://x/r1.txt", Format: "text"}}}
	if p, u := a.RuleSetCache(remote); p != "/data/mihomo/providers/rule/r1.txt" || u != "https://x/r1.txt" {
		t.Errorf("规则集缓存路径 = %q %q", p, u)
	}
	if p, _ := a.RuleSetCache(model.RuleSet{ID: "r2", Kind: model.KindInline}); p != "" {
		t.Errorf("手动规则集没有缓存：%q", p)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"message":"fetch failed"}`))
			return
		}
		w.Write([]byte("not json"))
	}))
	defer bad.Close()
	a = &Adapter{Client: &Client{BaseURL: bad.URL}}
	if err := a.RefreshSubscription(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "内核拉取订阅「x」失败") {
		t.Errorf("刷新失败：%v", err)
	}
	if _, err := a.Subscriptions(context.Background()); err == nil {
		t.Error("坏 JSON 应报错")
	}
	a = &Adapter{Client: &Client{BaseURL: "http://127.0.0.1:1"}}
	if _, err := a.Subscriptions(context.Background()); err == nil {
		t.Error("连不上应报错")
	}
}

func TestClientRuleProviders(t *testing.T) {
	var refreshed string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			refreshed = r.URL.EscapedPath()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write([]byte(`{"providers":{"cn":{"name":"cn","ruleCount":1234,"updatedAt":"2026-12-02T10:00:00Z"},"手动":{"ruleCount":3,"updatedAt":"0001-01-01T00:00:00Z"}}}`))
	}))
	defer srv.Close()
	a := &Adapter{Client: &Client{BaseURL: srv.URL}}
	if err := a.RefreshRuleSet(context.Background(), "cn"); err != nil || refreshed != "/providers/rules/cn" {
		t.Errorf("刷新：%v %q", err, refreshed)
	}
	m, err := a.RuleSets(context.Background())
	if err != nil || m["cn"].Rules != 1234 || m["cn"].UpdatedAt == 0 || m["手动"].UpdatedAt != 0 {
		t.Errorf("状态 = %+v %v", m, err)
	}
	a = &Adapter{Client: &Client{BaseURL: "http://127.0.0.1:1"}}
	if err := a.RefreshRuleSet(context.Background(), "cn"); err == nil || !strings.Contains(err.Error(), "内核拉取规则集「cn」失败") {
		t.Errorf("刷新失败：%v", err)
	}
	if _, err := a.RuleSets(context.Background()); err == nil {
		t.Error("连不上应报错")
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")) }))
	defer bad.Close()
	if _, err := (&Client{BaseURL: bad.URL}).RuleProviders(context.Background()); err == nil {
		t.Error("坏 JSON 应报错")
	}
}
