package probe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
)

// fakeAPI 起一个假的探测接口：status 是应答状态码，body 是应答内容，hang 表示收下连接后不应答。
func fakeAPI(t *testing.T, status int, body string, hang ...bool) kernel.Dial {
	t.Helper()
	if len(hang) > 0 && hang[0] {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() { io.Copy(io.Discard, c); c.Close() }()
			}
		}()
		return dialTo(ln.Addr().String())
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return dialTo(strings.TrimPrefix(srv.URL, "http://"))
}

func dialTo(addr string) kernel.Dial {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}

func TestProbe(t *testing.T) {
	var got []NodeResult
	p := New("http://ipinfo.test/json")
	p.Concurrency = 3
	p.Timeout = 2 * time.Second
	p.OnResult = func(r NodeResult) { got = append(got, r) }
	broken := kernel.Dial(func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("socks connect: refused")
	})
	hang := fakeAPI(t, 0, "", true)
	nodes := []Node{
		{Name: "hk", Dial: fakeAPI(t, 200, `{"ip":"1.2.3.4","country":"HK","city":"Hong Kong"}`)},
		{Name: "jp-lower", Dial: fakeAPI(t, 200, `{"country_code":" jp "}`)},
		{Name: "web", Dial: fakeAPI(t, 200, `<!DOCTYPE html><html>请登录</html>`)},
		{Name: "none", Dial: fakeAPI(t, 200, `{"ip":"1.2.3.4"}`, false)},
		{Name: "bad-code", Dial: fakeAPI(t, 200, `{"country":"Hong Kong"}`)},
		{Name: "http500", Dial: fakeAPI(t, 500, `oops`)},
		{Name: "refused", Dial: broken},
		{Name: "slow", Dial: hang},
		{Name: "no-config"},
	}
	unknown := "未知"
	want := []NodeResult{
		{Name: "hk", Country: "HK", Region: "香港"},
		{Name: "jp-lower", Country: "JP", Region: "日本"},
		{Name: "web", Region: unknown, Error: "应答不是 JSON，可能被劫持成了网页"},
		{Name: "none", Region: unknown, Error: "应答里没有国家代码"},
		{Name: "bad-code", Region: unknown, Error: "应答里没有国家代码"},
		{Name: "http500", Region: unknown, Error: "探测接口返回 HTTP 500"},
		{Name: "refused", Region: unknown, Error: "socks connect: refused"},
		{Name: "slow", Region: unknown, Error: "节点不通或太慢，超时了"},
		{Name: "no-config", Region: unknown, Error: "订阅缓存里没有这个节点的配置"},
	}
	results := p.Probe(context.Background(), nodes)
	if !reflect.DeepEqual(results, want) {
		t.Fatalf("结果不对：\n得到 %v\n应为 %v", results, want)
	}
	if len(got) != len(nodes) || results[0].Region != "香港" || results[1].Region != "日本" || results[2].Region != "未知" {
		t.Errorf("每个节点都应回调一次；地区名不对：%v", got)
	}
}

func TestProbeConcurrency(t *testing.T) {
	var active, peak atomic.Int32
	slow := kernel.Dial(func(ctx context.Context, network, addr string) (net.Conn, error) {
		n := active.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
		active.Add(-1)
		return nil, errors.New("done")
	})
	p := New("http://ipinfo.test/json")
	p.Concurrency = 4
	nodes := make([]Node, 11)
	for i := range nodes {
		nodes[i] = Node{Name: fmt.Sprint(i), Dial: slow}
	}
	start := time.Now()
	p.Probe(context.Background(), nodes)
	if got := peak.Load(); got != 4 {
		t.Errorf("同时在探测的节点最多应为 %d 个，实际 %d 个", p.Concurrency, got)
	}
	if el := time.Since(start); el < 200*time.Millisecond || el > 2*time.Second {
		t.Errorf("11 个节点、并发 4、每个 80ms，应分三批约 240ms，实际 %s", el)
	}
}

func TestProbeCancelAndBadURL(t *testing.T) {
	hang := fakeAPI(t, 0, "", true)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	results := New("http://ipinfo.test/json").Probe(ctx, []Node{{Name: "a", Dial: hang}})
	if len(results) != 1 || results[0].Error != "已取消" {
		t.Errorf("取消后应返回“已取消”，得到 %v", results)
	}
	results = New("://bad").Probe(context.Background(), []Node{{Name: "a", Dial: fakeAPI(t, 200, `{}`, false)}})
	if len(results) != 1 || !strings.HasPrefix(results[0].Error, "探测地址不合法") {
		t.Errorf("探测地址不合法时应说明，得到 %v", results)
	}
}

func TestCountryName(t *testing.T) {
	for code, want := range map[string]string{"HK": "香港", "us": "美国", "ZZ": "ZZ", "": ""} {
		if got := CountryName(code); got != want {
			t.Errorf("CountryName(%q) = %q，应为 %q", code, got, want)
		}
	}
}
