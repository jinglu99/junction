package mihomo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/model"
)

// 订阅缓存里的节点用 mihomo 的 direct 类型，拨号直接连到目标，便于验证拨号确实经该节点建立。
const viaCache = `proxies:
  - {name: 香港 01, type: direct}
  - {name: 香港 02, type: direct}
  - {name: 日本 01, type: direct}
`

func viaFixture(t *testing.T, proxies map[string]proxyInfo) (*Adapter, model.Snapshot) {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, _ := url.PathUnescape(strings.TrimPrefix(r.URL.EscapedPath(), "/proxies/"))
		p, ok := proxies[name]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"resource not found"}`)
			return
		}
		json.NewEncoder(w).Encode(p)
	}))
	t.Cleanup(api.Close)
	dir := t.TempDir()
	a := &Adapter{Validator: Validator{DataDir: dir}, Client: &Client{BaseURL: api.URL}}
	os.MkdirAll(filepath.Join(dir, "providers", "proxy"), 0o700)
	os.WriteFile(a.SubscriptionCache("s1"), []byte(viaCache), 0o600)
	s := model.Snapshot{
		Subscriptions: []model.Subscription{{ID: "s1", Name: "机场", Enabled: true}, {ID: "s2", Name: "停用", Enabled: false}},
		Groups: []model.Group{
			{ID: "g1", Name: "代理", Type: model.GroupSelect, Members: []string{"g2"}},
			{ID: "g2", Name: "自动", Type: model.GroupURLTest, Providers: []string{"s1"}},
			{ID: "g3", Name: "新分组", Type: model.GroupSelect, Members: []string{model.Reject, "g4"}},
			{ID: "g4", Name: "香港", Type: model.GroupSelect, Providers: []string{"s2", "s1"}, Filter: "香港", ExcludeFilter: "01"},
			{ID: "g5", Name: "空", Type: model.GroupSelect, Providers: []string{"s1"}, Filter: "美国"},
			{ID: "g6", Name: "直连", Type: model.GroupSelect, Members: []string{model.Reject, model.Direct}},
		},
	}
	return a, s
}

func TestGroupDialerRunning(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer target.Close()
	a, s := viaFixture(t, map[string]proxyInfo{
		"代理":     {Name: "代理", Type: "Selector", Now: "自动", All: []string{"自动", "DIRECT"}},
		"自动":     {Name: "自动", Type: "URLTest", Now: "日本 01", All: []string{"香港 01", "日本 01"}},
		"日本 01":  {Name: "日本 01", Type: "Direct"},
		"兜底":     {Name: "兜底", Type: "LoadBalance", All: []string{"DIRECT"}},
		"DIRECT": {Name: "DIRECT", Type: "Direct"},
		"拒绝":     {Name: "拒绝", Type: "Selector", Now: "REJECT", All: []string{"REJECT"}},
		"REJECT": {Name: "REJECT", Type: "Reject"},
		"缺节点":    {Name: "缺节点", Type: "Selector", Now: "美国 01", All: []string{"美国 01"}},
		"美国 01":  {Name: "美国 01", Type: "Shadowsocks"},
	})
	dial, chain, err := a.GroupDialer(context.Background(), s, "g1")
	if err != nil || chain != "代理 → 自动 → 日本 01" || dial == nil {
		t.Fatalf("按内核的选择逐层找到节点：%v %q", err, chain)
	}
	c := &http.Client{Transport: &http.Transport{DialContext: dial}}
	resp, err := c.Get(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "ok" {
		t.Errorf("经节点拨号：%q", b)
	}

	add := func(id, name string) {
		s.Groups = append(s.Groups, model.Group{ID: id, Name: name, Type: model.GroupSelect})
	}
	add("lb", "兜底")
	add("rj", "拒绝")
	add("miss", "缺节点")
	if dial, chain, err := a.GroupDialer(context.Background(), s, "lb"); err != nil || dial != nil || chain != "兜底 → DIRECT" {
		t.Errorf("出口是 DIRECT 时直连：%v %q", err, chain)
	}
	if _, _, err := a.GroupDialer(context.Background(), s, "rj"); err == nil || !strings.Contains(err.Error(), "当前走的是 REJECT") {
		t.Errorf("拒绝：%v", err)
	}
	if _, _, err := a.GroupDialer(context.Background(), s, "miss"); err == nil || !strings.Contains(err.Error(), "订阅缓存里找不到节点「美国 01」") {
		t.Errorf("缓存里没有节点：%v", err)
	}
}

// 分组还没在内核里运行（新建 / 改名未应用）：按配置顺序选第一个可用出口。
func TestGroupDialerStatic(t *testing.T) {
	a, s := viaFixture(t, map[string]proxyInfo{})
	cases := []struct{ id, chain, err string }{
		{"g3", "新分组 → 香港 → 香港 02", ""},
		{"g6", "直连 → DIRECT", ""},
		{"g5", "", "分组「空」里没有可用的节点"},
		{"nope", "", "分组不存在"},
	}
	for _, c := range cases {
		dial, chain, err := a.GroupDialer(context.Background(), s, c.id)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s：%v", c.id, err)
			}
			continue
		}
		if err != nil || chain != c.chain || (c.chain != "直连 → DIRECT") != (dial != nil) {
			t.Errorf("%s：%v %q", c.id, err, chain)
		}
	}

	a.Client.BaseURL = "http://127.0.0.1:1"
	if _, _, err := a.GroupDialer(context.Background(), s, "g1"); err == nil || !strings.Contains(err.Error(), "无法连接内核 API") {
		t.Errorf("内核不可达：%v", err)
	}
}

func TestMetadata(t *testing.T) {
	md, err := metadata("1.2.3.4:443")
	if err != nil || md.DstIP.String() != "1.2.3.4" || md.Host != "" || md.DstPort != 443 {
		t.Errorf("IP：%+v %v", md, err)
	}
	md, err = metadata("example.com:80")
	if err != nil || md.Host != "example.com" || md.DstPort != 80 {
		t.Errorf("域名：%+v %v", md, err)
	}
	for _, x := range []string{"noport", "a:99999"} {
		if _, err := metadata(x); err == nil {
			t.Errorf("%s 应报错", x)
		}
	}
}
