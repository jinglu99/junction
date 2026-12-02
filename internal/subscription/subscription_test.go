package subscription

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/dialer"
)

const clashYAML = `proxies:
  - {name: 香港 01, type: ss, server: 1.1.1.1, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: 香港 02, type: trojan, server: 1.1.1.2, port: 443, password: pw, sni: a.com}
  - {name: 日本 01, type: ss, server: 1.1.1.3, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: 剩余流量 10G, type: ss, server: 1.1.1.4, port: 8388, cipher: aes-128-gcm, password: pw}
`

func ssLink(name string) string {
	return "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:pw")) + "@1.2.3.4:8388#" + name
}

func TestParse(t *testing.T) {
	tests := []struct {
		name, content, filter string
		all                   int
		filtered              []string
		err                   string
	}{
		{"Clash YAML", clashYAML, "", 4, []string{"香港 01", "香港 02", "日本 01", "剩余流量 10G"}, ""},
		{"filter 命中任一条，按正则顺序", clashYAML, "日本`香港", 4, []string{"日本 01", "香港 01", "香港 02"}, ""},
		{"regexp2 语法", clashYAML, "(?i)^香港", 4, []string{"香港 01", "香港 02"}, ""},
		{"base64 分享链接", base64.StdEncoding.EncodeToString([]byte(ssLink("A") + "\n" + ssLink("B"))), "", 2, []string{"A", "B"}, ""},
		{"明文分享链接", ssLink("C"), "", 1, []string{"C"}, ""},
		{"不是订阅", "hello world", "", 0, nil, "无法解析"},
		{"filter 非法", clashYAML, "(?<=港", 0, nil, "filter 不是合法的正则"},
		{"节点非法", "proxies:\n  - {name: 坏, type: ss, server: 1.1.1.1}\n", "", 0, nil, "第 1 个节点「坏」无法解析"},
		{"被 filter 排除的非法节点不报错", "proxies:\n  - {name: 坏, type: ss, server: 1.1.1.1}\n  - {name: 好, type: ss, server: 1.1.1.1, port: 1, cipher: aes-128-gcm, password: p}\n", "好", 2, []string{"好"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.content), tt.filter)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v，期望包含 %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, n := range p.Filtered {
				names = append(names, n.Name)
			}
			if len(p.Nodes) != tt.all || strings.Join(names, ",") != strings.Join(tt.filtered, ",") {
				t.Errorf("全部 %d 个，筛选后 %v", len(p.Nodes), names)
			}
		})
	}
	p, _ := Parse([]byte(clashYAML), "")
	if pr := p.Protocols(); pr["shadowsocks"] != 3 || pr["trojan"] != 1 {
		t.Errorf("协议统计 = %v", pr)
	}
}

func TestProbe(t *testing.T) {
	var gotUA string
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/ok":
			w.Write([]byte(clashYAML))
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!DOCTYPE html><html>登录</html>"))
		case "/ok-as-html":
			// 有的机场（如 JMS）把订阅内容标成 text/html 返回
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			w.Write([]byte(clashYAML))
		case "/html-plain":
			w.Write([]byte("  <html><body>x</body></html>"))
		case "/empty":
			w.Write([]byte("proxies: []\n"))
		case "/slow":
			<-release
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(release)
	f := &Fetcher{Dialer: dialer.Direct(), Timeout: 300 * time.Millisecond}
	ctx := context.Background()

	r := f.Probe(ctx, srv.URL+"/ok", "香港", "clash.meta/v1.19.34", nil)
	if !r.OK || r.FilteredCount != 2 || len(r.Nodes) != 4 || len(r.Content) == 0 || gotUA != "clash.meta/v1.19.34" {
		t.Fatalf("正常：%+v ua=%q", r, gotUA)
	}
	if r := f.Probe(ctx, srv.URL+"/ok-as-html", "", "ua", nil); !r.OK || len(r.Nodes) != 4 {
		t.Errorf("内容是订阅、Content-Type 是 text/html 时应通过：%+v", r)
	}
	for _, c := range []struct{ path, filter, want string }{
		{"/404", "", "HTTP 404"},
		{"/html", "", "网页"},
		{"/html-plain", "", "网页"},
		{"/empty", "", "解析出 0 个节点"},
		{"/ok", "美国", "应用 filter 后剩 0 个"},
		{"/slow", "", "该地址直连不通"},
	} {
		r := f.Probe(ctx, srv.URL+c.path, c.filter, "ua", nil)
		if r.OK || !strings.Contains(r.Reason, c.want) || r.Content != nil || r.Nodes == nil {
			t.Errorf("%s：%+v", c.path, r)
		}
	}
	for _, u := range []string{"ftp://x/y", "not a url", "http://"} {
		if r := f.Probe(ctx, u, "", "ua", nil); r.OK || !strings.Contains(r.Reason, "http(s)") {
			t.Errorf("%q：%+v", u, r)
		}
	}
	if r := f.Probe(ctx, "http://127.0.0.1:1/x", "", "ua", nil); r.OK || !strings.Contains(r.Reason, "无法连接") {
		t.Errorf("连不上：%+v", r)
	}
}

// 经分组拉取：请求发给内核代理端口（这里用一个假代理代替）。
// to 返回一个把所有连接都转到 addr 的拨号函数（代替经分组节点拨号），并记下请求的目标。
func to(addr string, dialed *string) Dial {
	return func(ctx context.Context, network, target string) (net.Conn, error) {
		*dialed = target
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}

// 经分组拉取：连接经调用方给的拨号函数建立（这里转到本地假服务器）。
func TestProbeViaGroup(t *testing.T) {
	var host, dialed string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host = r.Host
		w.Write([]byte(clashYAML))
	}))
	defer srv.Close()
	f := &Fetcher{Dialer: dialer.Direct(), Timeout: time.Second}
	r := f.Probe(context.Background(), "http://sub.example.com/s?t=1", "", "ua", to(strings.TrimPrefix(srv.URL, "http://"), &dialed))
	if !r.OK || dialed != "sub.example.com:80" || host != "sub.example.com" {
		t.Errorf("经分组：%+v dialed=%q host=%q", r, dialed, host)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(time.Second) }))
	defer slow.Close()
	f = &Fetcher{Dialer: dialer.Direct(), Timeout: 200 * time.Millisecond}
	if r := f.Probe(context.Background(), "http://sub.example.com/", "", "ua", to(strings.TrimPrefix(slow.URL, "http://"), &dialed)); r.OK || !strings.Contains(r.Reason, "经分组拉取超时") {
		t.Errorf("经分组超时：%+v", r)
	}
}

func TestDownload(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/ok.mrs":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte{0x4d, 0x52, 0x53, 0x01})
		case "/empty":
		case "/page":
			w.Write([]byte("<!DOCTYPE html><html></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &Fetcher{Dialer: dialer.Direct(), Timeout: 2 * time.Second}
	b, err := f.Download(context.Background(), srv.URL+"/ok.mrs", "clash.meta", nil)
	if err != nil || len(b) != 4 || gotUA != "clash.meta" {
		t.Fatalf("正常：%v %v %q", b, err, gotUA)
	}
	for path, want := range map[string]string{"/empty": "内容为空", "/page": "不是规则集", "/404": "规则集服务器返回 HTTP 404"} {
		if _, err := f.Download(context.Background(), srv.URL+path, "ua", nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s：%v", path, err)
		}
	}
	if _, err := f.Download(context.Background(), "ftp://x", "ua", nil); err == nil || !strings.Contains(err.Error(), "规则集地址必须是 http(s)") {
		t.Errorf("非 http：%v", err)
	}

	// 经分组：连接由拨号函数建立
	var dialed string
	if _, err := f.Download(context.Background(), "http://rules.example/ok.mrs", "ua", to(strings.TrimPrefix(srv.URL, "http://"), &dialed)); err != nil || dialed != "rules.example:80" {
		t.Errorf("经分组：%v %q", err, dialed)
	}
}
