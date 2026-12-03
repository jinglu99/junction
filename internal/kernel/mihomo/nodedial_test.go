package mihomo

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/probe"
)

func TestNodeDialers(t *testing.T) {
	a, s := viaFixture(t, nil)

	t.Run("订阅缓存里的每个节点（应用 filter 后）都有一个拨号函数，经它能连到目标", func(t *testing.T) {
		dials, err := a.NodeDialers(context.Background(), s, "s1")
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for name := range dials {
			names = append(names, name)
		}
		slices.Sort(names)
		if !reflect.DeepEqual(names, []string{"日本 01", "香港 01", "香港 02"}) {
			t.Fatalf("节点不对：%v", names)
		}
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
		defer target.Close()
		conn, err := dials["日本 01"](context.Background(), "tcp", strings.TrimPrefix(target.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
		if body, _ := io.ReadAll(conn); !strings.Contains(string(body), "ok") {
			t.Errorf("经节点「日本 01」没有连到目标：%q", body)
		}
	})

	t.Run("应用订阅的 filter", func(t *testing.T) {
		s.Subscriptions[0].Filter = "香港`日本"
		dials, err := a.NodeDialers(context.Background(), s, "s1")
		if err != nil || len(dials) != 3 {
			t.Fatalf("filter 为“香港`日本”时应有 3 个节点：%v %v", len(dials), err)
		}
		s.Subscriptions[0].Filter = "美国"
		if dials, err := a.NodeDialers(context.Background(), s, "s1"); err != nil || len(dials) != 0 {
			t.Fatalf("filter 不命中时没有节点：%v %v", dials, err)
		}
	})

	t.Run("订阅不存在、没有缓存、缓存坏了、节点配置不对", func(t *testing.T) {
		s.Subscriptions[0].Filter = ""
		if _, err := a.NodeDialers(context.Background(), s, "nope"); err == nil || !strings.Contains(err.Error(), "订阅不存在") {
			t.Errorf("订阅不存在：%v", err)
		}
		if _, err := a.NodeDialers(context.Background(), s, "s2"); err == nil || !strings.Contains(err.Error(), "订阅「停用」还没有节点缓存") {
			t.Errorf("没有缓存：%v", err)
		}
		os.WriteFile(a.SubscriptionCache("s1"), []byte("这不是订阅"), 0o600)
		if _, err := a.NodeDialers(context.Background(), s, "s1"); err == nil || !strings.Contains(err.Error(), "读取订阅「机场」的节点失败") {
			t.Errorf("缓存坏了：%v", err)
		}
		os.WriteFile(a.SubscriptionCache("s1"), []byte("proxies:\n  - {name: x, type: no-such-type}\n"), 0o600)
		if _, err := a.NodeDialers(context.Background(), s, "s1"); err == nil {
			t.Error("节点类型不存在时应报错")
		}
	})
}

// 适配器给出的拨号函数直接交给探测器：经节点请求探测地址，读出国家。
func TestNodeDialersWithProber(t *testing.T) {
	a, s := viaFixture(t, nil)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ip":"1.2.3.4","country":"HK","ua":%q}`, r.Header.Get("User-Agent"))
	}))
	defer api.Close()
	dials, err := a.NodeDialers(context.Background(), s, "s1")
	if err != nil {
		t.Fatal(err)
	}
	nodes := []probe.Node{{Name: "坏节点", Dial: nil}}
	for name, dial := range dials {
		nodes = append(nodes, probe.Node{Name: name, Dial: dial})
	}
	results := probe.New(api.URL).Probe(context.Background(), nodes)
	known := 0
	for _, r := range results {
		if r.Name == "坏节点" {
			if r.Country != "" || r.Error == "" {
				t.Errorf("没有拨号函数的节点应记为失败：%+v", r)
			}
		} else if r.Country != "HK" || r.Error != "" {
			t.Errorf("%+v", r)
		} else {
			known++
		}
	}
	if known != 3 {
		t.Errorf("应有 3 个节点探测到 HK，实际 %d：%v", known, results)
	}
}
