package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/mask"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

const subYAML = `proxies:
  - {name: 香港 01, type: ss, server: 1.1.1.1, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: 香港 02, type: ss, server: 1.1.1.2, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: 日本 01, type: ss, server: 1.1.1.3, port: 8388, cipher: aes-128-gcm, password: pw}
`

func subServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/404" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(subYAML))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func subEnv(t *testing.T) *env {
	e := newEnv(t)
	e.login()
	return e
}

func probeSub(t *testing.T, e *env, body any) map[string]any {
	t.Helper()
	code, b := e.do("POST", "/api/subscriptions/test", body)
	if code != 200 {
		t.Fatalf("预检：%d %s", code, b)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

func TestSubscriptionProbeAndSave(t *testing.T) {
	e := subEnv(t)
	sub := subServer(t)
	url := sub.URL + "/s?token=SECRET999"

	if r := probeSub(t, e, map[string]any{"url": sub.URL + "/404"}); r["ok"] != false || !strings.Contains(r["reason"].(string), "HTTP 404") {
		t.Errorf("404：%v", r)
	}
	// 未预检就保存
	body := map[string]any{"name": "新机场", "url": url, "interval": 3600, "enabled": true}
	if code, b := e.do("POST", "/api/subscriptions", body, "If-Match", "1"); code != 422 || !strings.Contains(string(b), "还没有通过预检") {
		t.Fatalf("未预检：%d %s", code, b)
	}
	r := probeSub(t, e, map[string]any{"url": url, "filter": "香港"})
	if r["ok"] != true || r["filteredCount"].(float64) != 2 || len(r["nodes"].([]any)) != 3 {
		t.Fatalf("预检：%v", r)
	}
	// filter 之后 0 个
	body["filter"] = "美国"
	if code, b := e.do("POST", "/api/subscriptions", body, "If-Match", "1"); code != 422 || !strings.Contains(string(b), "剩 0 个") {
		t.Errorf("filter 0 个：%d %s", code, b)
	}
	body["filter"] = "日本"
	code, b := e.do("POST", "/api/subscriptions", body, "If-Match", "1")
	var created struct {
		Version int64
		ID      string
	}
	json.Unmarshal(b, &created)
	if code != 200 || !strings.HasPrefix(created.ID, "s_") {
		t.Fatalf("保存：%d %s", code, b)
	}
	staged, _ := e.st.StagedAll(context.Background())
	if st := staged[created.ID]; st.URL != url || st.FilteredCount != 1 {
		t.Errorf("暂存 = %+v", st)
	}

	// 修改名称，地址原样提交打码值：不需要预检，地址保持不变
	upd := map[string]any{"name": "改名", "url": mask.URL(url), "interval": 7200, "enabled": true, "filter": "日本"}
	if code, b := e.do("PUT", "/api/subscriptions/"+created.ID, upd, "If-Match", "2"); code != 200 {
		t.Fatalf("改名：%d %s", code, b)
	}
	w, _ := e.st.Working(context.Background())
	if x := w.Snapshot.Subscriptions[findSub(w.Snapshot, created.ID)]; x.URL != url || x.Name != "改名" {
		t.Errorf("改名后 = %+v", x)
	}
	// 换成未预检的地址
	upd["url"] = sub.URL + "/other"
	if code, _ := e.do("PUT", "/api/subscriptions/"+created.ID, upd, "If-Match", "3"); code != 422 {
		t.Errorf("换地址未预检：%d", code)
	}
	if code, _ := e.do("PUT", "/api/subscriptions/nope", upd, "If-Match", "3"); code != 404 {
		t.Errorf("不存在：%d", code)
	}

	// 预检已有订阅：只传 ID（地址打码），用存着的真实地址
	if r := probeSub(t, e, map[string]any{"id": created.ID, "url": mask.URL(url)}); r["ok"] != true {
		t.Errorf("按 ID 预检：%v", r)
	}
	if code, _ := e.do("POST", "/api/subscriptions/test", map[string]any{"url": url, "viaGroup": "gone"}); code != 422 {
		t.Errorf("拉取分组不存在：%d", code)
	}

	// 经分组拉取：连接由内核适配器给的拨号函数建立（经分组当前节点），失败时说明链路
	var dialed string
	e.k.via = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = addr
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(sub.URL, "http://"))
	}
	e.k.viaChain = "代理 → 香港 01"
	if r := probeSub(t, e, map[string]any{"url": "http://sub.example/s?token=SECRET999", "viaGroup": "g1"}); r["ok"] != true || dialed != "sub.example:80" {
		t.Errorf("经分组：%v dialed=%q", r, dialed)
	}
	if r := probeSub(t, e, map[string]any{"url": "http://sub.example/s", "viaGroup": "g1", "filter": "美国"}); r["ok"] != false || r["reason"] != "经「代理 → 香港 01」拉取：解析出 3 个节点，但应用 filter 后剩 0 个" {
		t.Errorf("经分组失败：%v", r)
	}
	e.k.via, e.k.viaErr = nil, errors.New("找不到分组「代理」当前的出口：分组「代理」里没有可用的节点")
	if r := probeSub(t, e, map[string]any{"url": url, "viaGroup": "g1"}); r["ok"] != false || r["reason"] != "找不到分组「代理」当前的出口：分组「代理」里没有可用的节点" {
		t.Errorf("找不到出口：%v", r)
	}
	e.k.viaErr = nil

	// 显示真实地址
	if code, b := e.do("GET", "/api/subscriptions/"+created.ID+"/url", nil); code != 200 || !strings.Contains(string(b), "SECRET999") {
		t.Errorf("显示地址：%d %s", code, b)
	}
	if code, _ := e.do("GET", "/api/subscriptions/nope/url", nil); code != 404 {
		t.Errorf("显示不存在的地址：%d", code)
	}
	// 其他接口不泄露地址
	for _, p := range []string{"/api/working", "/api/subscriptions/status", "/api/diff"} {
		if _, b := e.do("GET", p, nil); strings.Contains(string(b), "SECRET999") {
			t.Errorf("%s 泄露了地址", p)
		}
	}

	// 状态：待应用
	_, b = e.do("GET", "/api/subscriptions/status", nil)
	if !strings.Contains(string(b), `"`+created.ID+`":{"pending":"new","staged":{"filteredCount":1`) {
		t.Errorf("状态 = %s", b)
	}

	// 丢弃修改清掉暂存
	e.applySSE("")
	if staged, _ := e.st.StagedAll(context.Background()); len(staged) != 0 {
		t.Errorf("应用后暂存应清空：%v", staged)
	}
}

func TestSubscriptionDeleteRefreshStatus(t *testing.T) {
	e := subEnv(t)
	e.k.subs = map[string]kernel.SubscriptionInfo{"机场": {Nodes: 5, Total: 100}}
	// s1 被 g1 引用
	if code, b := e.do("DELETE", "/api/subscriptions/s1", nil, "If-Match", "1"); code != 422 || !strings.Contains(string(b), "分组「代理」") {
		t.Errorf("删除被引用的订阅：%d %s", code, b)
	}
	if code, _ := e.do("POST", "/api/subscriptions/s1/refresh", nil); code != 422 {
		t.Error("未应用时更新应被拒绝")
	}
	e.applySSE("")
	if code, b := e.do("POST", "/api/subscriptions/s1/refresh", nil); code != 200 || !strings.Contains(string(b), "已更新，5 个节点") {
		t.Errorf("更新：%d %s", code, b)
	}
	if _, b := e.do("GET", "/api/subscriptions/status", nil); !strings.Contains(string(b), `"s1":{"kernel":{"nodes":5`) {
		t.Errorf("状态 = %s", b)
	}

	w, _ := e.st.Working(context.Background())
	s := w.Snapshot
	s.Groups[0].Providers = nil
	s.Groups[0].Members = []string{"DIRECT"}
	s.NodeRegions = []model.NodeRegion{{SubscriptionID: "s1", NodeName: "a", Country: "HK"}}
	e.st.SaveWorking(context.Background(), s, w.Version)
	e.st.Stage(context.Background(), store.Staged{SubscriptionID: "s1", URL: "https://x", Content: []byte("x")})
	if code, b := e.do("DELETE", "/api/subscriptions/s1", nil, "If-Match", "2"); code != 200 {
		t.Fatalf("删除：%d %s", code, b)
	}
	w, _ = e.st.Working(context.Background())
	staged, _ := e.st.StagedAll(context.Background())
	if len(w.Snapshot.Subscriptions) != 0 || len(w.Snapshot.NodeRegions) != 0 || len(staged) != 0 {
		t.Errorf("删除后 = %+v %v", w.Snapshot, staged)
	}
	if code, _ := e.do("DELETE", "/api/subscriptions/s1", nil, "If-Match", "3"); code != 404 {
		t.Error("重复删除应 404")
	}
	for _, c := range []struct{ m, p string }{{"POST", "/api/subscriptions"}, {"PUT", "/api/subscriptions/s1"}, {"POST", "/api/subscriptions/test"}, {"POST", "/api/groups/preview"}} {
		if code, _ := e.do(c.m, c.p, "x", "If-Match", "4"); code != 400 {
			t.Errorf("%s %s 坏请求：%d", c.m, c.p, code)
		}
	}
}

func TestGroupPreview(t *testing.T) {
	e := subEnv(t)
	sub := subServer(t)
	url := sub.URL + "/s"
	probeSub(t, e, map[string]any{"url": url})
	code, b := e.do("POST", "/api/subscriptions", map[string]any{"name": "新", "url": url, "enabled": true}, "If-Match", "1")
	var created struct{ ID string }
	json.Unmarshal(b, &created)
	if code != 200 {
		t.Fatal(string(b))
	}
	g := model.Group{Name: "x", Type: model.GroupSelect, Providers: []string{created.ID, "s1"}, Filter: "(?i)香港", ExcludeFilter: "02"}
	_, b = e.do("POST", "/api/groups/preview", g)
	var res struct {
		Nodes   []previewNode
		Missing []string
	}
	json.Unmarshal(b, &res)
	if len(res.Nodes) != 1 || res.Nodes[0].Name != "香港 01" || res.Nodes[0].Subscription != "新" || len(res.Missing) != 1 || res.Missing[0] != "机场" {
		t.Errorf("预览 = %s", b)
	}
}

func TestProbeCacheExpiry(t *testing.T) {
	var c probeCache
	now := time.Unix(1000, 0)
	c.put("a", []byte("x"), now)
	if _, ok := c.get("a", now.Add(probeTTL-time.Second)); !ok {
		t.Error("有效期内应命中")
	}
	if _, ok := c.get("a", now.Add(probeTTL+time.Second)); ok {
		t.Error("过期后不应命中")
	}
	c.put("b", []byte("y"), now.Add(probeTTL+time.Second))
	if len(c.m) != 1 {
		t.Errorf("过期条目应清理：%d", len(c.m))
	}
}

func TestUA(t *testing.T) {
	e := newEnv(t)
	s := &Server{Store: e.st}
	if s.ua(context.Background()) != "clash.meta" {
		t.Error("没有版本时")
	}
	s.KernelVersion = func(context.Context) (string, error) { return "v1.19.34", nil }
	if s.ua(context.Background()) != "clash.meta/v1.19.34" {
		t.Error("有版本时")
	}
	// 已应用的原始覆盖设置了 global-ua
	w, _ := e.st.Working(context.Background())
	w.Snapshot.RawOverrides.Mihomo = "global-ua: my-ua/1.0\n"
	e.st.SaveWorking(context.Background(), w.Snapshot, w.Version)
	e.login()
	e.applySSE("")
	if got := s.ua(context.Background()); got != "my-ua/1.0" {
		t.Errorf("global-ua：%q", got)
	}
}

const manualContent = "socks5://user:pass123@1.2.3.4:1080#家里\nhttp://5.6.7.8:8080#公司\n"

func TestManualSubscriptionAPI(t *testing.T) {
	e := subEnv(t)
	ctx := context.Background()

	r := probeSub(t, e, map[string]any{"kind": "manual", "content": manualContent})
	if r["ok"] != true || r["filteredCount"].(float64) != 2 || len(r["nodes"].([]any)) != 2 || r["protocols"].(map[string]any)["socks5"] != 1.0 {
		t.Fatalf("测试手动内容：%v", r)
	}
	if r := probeSub(t, e, map[string]any{"kind": "manual", "content": "hello"}); r["ok"] != false || !strings.Contains(r["reason"].(string), "无法解析") {
		t.Errorf("坏内容：%v", r)
	}
	if code, b := e.do("POST", "/api/subscriptions", map[string]any{"name": "自建", "kind": "manual", "content": "hello", "enabled": true}, "If-Match", "1"); code != 422 || !strings.Contains(string(b), "无法解析") {
		t.Errorf("保存坏内容：%d %s", code, b)
	}
	if code, b := e.do("POST", "/api/subscriptions", map[string]any{"name": "自建", "kind": "manual", "content": manualContent, "enabled": true, "filter": "美国"}, "If-Match", "1"); code != 422 || !strings.Contains(string(b), "剩 0 个") {
		t.Errorf("filter 后 0 个：%d %s", code, b)
	}

	// 地址、更新间隔、拉取分组对手动订阅没有意义，保存时清掉
	body := map[string]any{"name": "自建", "kind": "manual", "content": manualContent, "enabled": true, "url": "https://x", "interval": 3600, "viaGroup": "g1"}
	code, b := e.do("POST", "/api/subscriptions", body, "If-Match", "1")
	var created struct{ ID string }
	json.Unmarshal(b, &created)
	if code != 200 {
		t.Fatalf("保存：%d %s", code, b)
	}
	w, _ := e.st.Working(ctx)
	if x := w.Snapshot.Subscriptions[findSub(w.Snapshot, created.ID)]; x.URL != "" || x.Interval != 0 || x.ViaGroup != "" || x.Content != manualContent {
		t.Errorf("保存后 = %+v", x)
	}
	for _, p := range []string{"/api/working", "/api/subscriptions/status", "/api/diff"} {
		if _, b := e.do("GET", p, nil); strings.Contains(string(b), "pass123") || strings.Contains(string(b), "1.2.3.4") {
			t.Errorf("%s 泄露了节点内容：%s", p, b)
		}
	}
	if _, b := e.do("GET", "/api/working", nil); !strings.Contains(string(b), `"content":"******"`) {
		t.Errorf("内容应打码：%s", b)
	}
	if _, b := e.do("GET", "/api/subscriptions/status", nil); !strings.Contains(string(b), `"`+created.ID+`":{"pending":"new","staged":{"filteredCount":2`) {
		t.Errorf("状态 = %s", b)
	}

	// 原样提交打码值：保留原内容；按 ID 测试也用存着的内容
	upd := map[string]any{"name": "改名", "kind": "manual", "content": mask.Hidden, "enabled": true}
	if code, b := e.do("PUT", "/api/subscriptions/"+created.ID, upd, "If-Match", "2"); code != 200 {
		t.Fatalf("改名：%d %s", code, b)
	}
	w, _ = e.st.Working(ctx)
	if x := w.Snapshot.Subscriptions[findSub(w.Snapshot, created.ID)]; x.Content != manualContent || x.Name != "改名" {
		t.Errorf("改名后 = %+v", x)
	}
	if r := probeSub(t, e, map[string]any{"id": created.ID, "kind": "manual", "content": mask.Hidden}); r["ok"] != true || r["filteredCount"].(float64) != 2 {
		t.Errorf("按 ID 测试：%v", r)
	}
	if code, b := e.do("GET", "/api/subscriptions/"+created.ID+"/url", nil); code != 200 || !strings.Contains(string(b), "pass123") {
		t.Errorf("显示内容：%d %s", code, b)
	}

	e.applySSE("")
	if code, b := e.do("POST", "/api/subscriptions/"+created.ID+"/refresh", nil); code != 422 || !strings.Contains(string(b), "手动订阅") {
		t.Errorf("手动订阅不能立即更新：%d %s", code, b)
	}
	upd["content"] = "socks5://9.9.9.9:1080#新\n"
	if code, b := e.do("PUT", "/api/subscriptions/"+created.ID, upd, "If-Match", "3"); code != 200 {
		t.Fatalf("改内容：%d %s", code, b)
	}
	if _, b := e.do("GET", "/api/subscriptions/status", nil); !strings.Contains(string(b), `"`+created.ID+`":{"pending":"content","staged":{"filteredCount":1`) {
		t.Errorf("改内容后状态 = %s", b)
	}

	// 远程订阅改成手动：地址清掉；“显示”对没有内容的远程订阅只给地址
	if code, b := e.do("PUT", "/api/subscriptions/s1", map[string]any{"name": "机场", "kind": "manual", "content": manualContent, "enabled": true, "url": "https://sub.example.com/****3456"}, "If-Match", "4"); code != 200 {
		t.Fatalf("远程改手动：%d %s", code, b)
	}
	w, _ = e.st.Working(ctx)
	if x := w.Snapshot.Subscriptions[findSub(w.Snapshot, "s1")]; x.URL != "" || x.Content != manualContent {
		t.Errorf("远程改手动后 = %+v", x)
	}
	// 手动改回远程：要预检，内容清掉
	if code, _ := e.do("PUT", "/api/subscriptions/s1", map[string]any{"name": "机场", "url": "https://sub.example.com/new", "enabled": true, "content": mask.Hidden}, "If-Match", "5"); code != 422 {
		t.Errorf("改回远程未预检应拒绝：%d", code)
	}
}
