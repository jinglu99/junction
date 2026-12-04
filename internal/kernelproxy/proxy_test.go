package kernelproxy

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type seen struct {
	method, path, auth, cookie, body string
}

func backend(t *testing.T) (*httptest.Server, chan seen) {
	t.Helper()
	ch := make(chan seen, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		ch <- seen{r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), r.Header.Get("Cookie"), string(b)}
		if r.Header.Get("Upgrade") == "websocket" {
			conn, rw, _ := w.(http.Hijacker).Hijack()
			rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			rw.Flush()
			line, _ := rw.ReadString('\n')
			rw.WriteString("echo:" + line)
			rw.Flush()
			conn.Close()
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv, ch
}

func proxy(t *testing.T, target string) *httptest.Server {
	u, _ := url.Parse(target)
	srv := httptest.NewServer(http.StripPrefix("/kernel", New(u, "s3cret")))
	t.Cleanup(srv.Close)
	return srv
}

func TestWhitelist(t *testing.T) {
	be, ch := backend(t)
	p := proxy(t, be.URL)
	tests := []struct {
		method, path string
		ok           bool
	}{
		{"GET", "/version", true},
		{"GET", "/configs", true},
		{"GET", "/proxies", true},
		{"GET", "/proxies/%E4%BB%A3%E7%90%86", true},
		{"GET", "/proxies/a%2Fb/delay?url=x&timeout=5000", true},
		{"GET", "/group/g1/delay", true},
		{"GET", "/providers/proxies/sub-a/healthcheck", true},
		{"GET", "/providers/proxies/sub-a/node1/healthcheck", true},
		{"GET", "/providers/rules", true},
		{"GET", "/rules", true},
		{"GET", "/connections", true},
		{"GET", "/dns/query?name=a.com", true},
		{"GET", "/traffic", true},
		{"GET", "/memory", true},
		{"GET", "/logs?level=info", true},
		{"PUT", "/proxies/g1", true},
		{"DELETE", "/proxies/g1", true},
		{"PUT", "/providers/proxies/sub-a", true},
		{"PUT", "/providers/rules/cn", true},
		{"DELETE", "/connections", true},
		{"DELETE", "/connections/abc", true},
		{"POST", "/configs/geo", true},
		{"POST", "/cache/fakeip/flush", true},
		{"POST", "/cache/dns/flush", true},
		{"POST", "/restart", true},
		// 拦截
		{"PUT", "/configs", false},
		{"POST", "/upgrade", false},
		{"POST", "/upgrade/ui", false},
		{"GET", "/upgrade/ui", false},
		{"POST", "/configs", false},
		{"PUT", "/proxies/a/b", false},
		{"GET", "/proxies/a/b/c", false},
		{"DELETE", "/providers/proxies/sub-a", false},
		{"GET", "/debug/pprof", false},
		{"GET", "/../api/state", false},
	}
	for _, tt := range tests {
		req, _ := http.NewRequest(tt.method, p.URL+"/kernel"+tt.path, nil)
		req.AddCookie(&http.Cookie{Name: "junction_session", Value: "x"})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if tt.ok {
			if resp.StatusCode != 200 {
				t.Errorf("%s %s：%d %s", tt.method, tt.path, resp.StatusCode, b)
				continue
			}
			s := <-ch
			want := strings.SplitN(tt.path, "?", 2)[0]
			if s.method != tt.method || s.path != want || s.auth != "Bearer s3cret" || s.cookie != "" {
				t.Errorf("%s %s 转发为 %+v", tt.method, tt.path, s)
			}
		} else if resp.StatusCode != 403 || !strings.Contains(string(b), `"forbidden"`) {
			t.Errorf("%s %s 应被拦截：%d %s", tt.method, tt.path, resp.StatusCode, b)
		}
	}
	select {
	case s := <-ch:
		t.Errorf("被拦截的请求不应到达内核：%+v", s)
	default:
	}
}

func TestPatchConfigs(t *testing.T) {
	be, ch := backend(t)
	p := proxy(t, be.URL)
	tests := []struct {
		body string
		ok   bool
		want string
	}{
		{`{"mode":"global"}`, true, `{"mode":"global"}`},
		{`{"mode":"direct","log-level":"debug"}`, true, `{"log-level":"debug","mode":"direct"}`},
		{`{"allow-lan":true}`, false, "只能改 mode 和 log-level"},
		{`{"mode":"rule","tun":{"enable":false}}`, false, "不允许临时修改 tun"},
		{`{"mode":"weird"}`, false, "取值"},
		{`{"mode":1}`, false, "取值"},
		{`[1]`, false, "JSON 对象"},
	}
	for _, tt := range tests {
		req, _ := http.NewRequest("PATCH", p.URL+"/kernel/configs", strings.NewReader(tt.body))
		resp, _ := http.DefaultClient.Do(req)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if tt.ok {
			s := <-ch
			if resp.StatusCode != 200 || s.body != tt.want {
				t.Errorf("%s：%d 转发 %q", tt.body, resp.StatusCode, s.body)
			}
		} else if resp.StatusCode != 403 || !strings.Contains(string(b), tt.want) {
			t.Errorf("%s 应被拒绝：%d %s", tt.body, resp.StatusCode, b)
		}
	}
}

func TestWebSocket(t *testing.T) {
	be, ch := backend(t)
	p := proxy(t, be.URL)
	conn, err := net.Dial("tcp", strings.TrimPrefix(p.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(conn, "GET /kernel/traffic HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nCookie: junction_session=x\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("升级失败：%v %v", resp, err)
	}
	io.WriteString(conn, "hello\n")
	line, _ := br.ReadString('\n')
	if line != "echo:hello\n" {
		t.Errorf("双向转发 = %q", line)
	}
	if s := <-ch; s.auth != "Bearer s3cret" || s.cookie != "" || s.path != "/traffic" {
		t.Errorf("升级请求转发为 %+v", s)
	}
}

func TestKernelDown(t *testing.T) {
	p := proxy(t, "http://127.0.0.1:1")
	resp, _ := http.Get(p.URL + "/kernel/version")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 502 || !strings.Contains(string(b), "无法连接内核 API") {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
}
