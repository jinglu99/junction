package publicsrv

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"
)

// reverseProxy 起一个 https 的假反向代理：/sub/ 按 sub 处理，其余按 root 处理。
func reverseProxy(t *testing.T, sub, root http.Handler) *httptest.Server {
	t.Helper()
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/sub/") {
			sub.ServeHTTP(w, r)
			return
		}
		root.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func subPort(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	s, _, _, _ := newServer()
	backend := httptest.NewServer(s)
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	return s, httputil.NewSingleHostReverseProxy(u)
}

func status(code int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code >= 300 && code < 400 {
			w.Header().Set("Location", "https://elsewhere.example/")
		}
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	})
}

func TestCheck(t *testing.T) {
	notFound := status(404, "")
	mgmt := status(200, "<!doctype html><html><head><title>Junction</title></head></html>")
	abort := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	cases := []struct {
		name string
		sub  func(proxy http.Handler) http.Handler
		root http.Handler
		ok   bool
		want string
	}{
		{"正常穿透", func(p http.Handler) http.Handler { return p }, notFound, true, "管理界面没有暴露"},
		{"根路径是别的网站", func(p http.Handler) http.Handler { return p }, status(200, "<title>Blog</title>"), true, "返回 200，不是 Junction 管理界面"},
		{"误指管理端口", func(p http.Handler) http.Handler { return p }, mgmt, false, "危险"},
		{"反代自己回 404", func(http.Handler) http.Handler { return notFound }, notFound, false, "没有到达 Junction 的订阅端口"},
		{"反代连不上订阅端口", func(http.Handler) http.Handler { return status(502, "") }, notFound, false, "反向代理连不上订阅端口"},
		{"反代做了跳转", func(http.Handler) http.Handler { return status(301, "") }, notFound, false, "被重定向到 https://elsewhere.example/"},
		{"探测地址返回 200", func(http.Handler) http.Handler { return mgmt }, notFound, false, "返回 200（期望 404）"},
		{"访问根路径出错", func(p http.Handler) http.Handler { return p }, abort, false, "/ 失败"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, proxy := subPort(t)
			ts := reverseProxy(t, c.sub(proxy), c.root)
			got := s.Check(context.Background(), ts.Client(), ts.URL, "127.0.0.1:8081")
			if got.OK != c.ok || !strings.Contains(got.Message, c.want) {
				t.Errorf("Check = %+v，期望 ok=%v 且包含 %q", got, c.ok, c.want)
			}
			if len(s.probes) != 0 {
				t.Errorf("检测结束后探测 token 应清掉：%v", s.probes)
			}
		})
	}
}

func TestCheckProbeBypassesLimits(t *testing.T) {
	s, _, b, _ := newServer()
	// 探测请求不受封禁、不计入错误
	b.m["127.0.0.1"] = ban{until: time.Now().Add(time.Hour).UnixMilli()}
	b.m["203.0.113.1"] = ban{until: 1 << 62}
	hit := s.expectProbe("probe-token-0123456789")
	if w := do(s, "GET", "/sub/probe-token-0123456789", "203.0.113.1:1"); w.Code != 404 || !hit() {
		t.Errorf("探测请求 = %d hit=%v", w.Code, hit())
	}
	if w := do(s, "GET", "/sub/other-token-0123456789", "203.0.113.1:1"); w.Code != 404 {
		t.Errorf("被封禁的 IP 用其他 token = %d", w.Code)
	}
}

func TestCheckTLSError(t *testing.T) {
	s, proxy := subPort(t)
	ts := reverseProxy(t, proxy, status(404, ""))
	got := s.Check(context.Background(), &http.Client{}, ts.URL, "127.0.0.1:8081")
	if got.OK || !strings.Contains(got.Message, "证书校验不通过") {
		t.Errorf("证书不受信任：%+v", got)
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestCheckDialErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"域名解析不到", &net.DNSError{Name: "sub.example.com", Err: "no such host", IsNotFound: true}, "解析不到域名 sub.example.com"},
		{"连接被拒绝", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, "连接被拒绝"},
		{"超时", &net.OpError{Op: "dial", Err: timeoutErr{}}, "NAT 回环"},
		{"其他错误", errors.New("network is unreachable"), "network is unreachable"},
	}
	for _, c := range cases {
		s, _, _, _ := newServer()
		client := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, c.err }}}
		got := s.Check(context.Background(), client, "https://sub.example.com", "127.0.0.1:8081")
		if got.OK || !strings.Contains(got.Message, c.want) || !strings.Contains(got.Message, "https://sub.example.com/sub/<探测 token>") {
			t.Errorf("%s：%+v", c.name, got)
		}
	}
}

func TestExplainCertErrors(t *testing.T) {
	for _, err := range []error{x509.HostnameError{Certificate: &x509.Certificate{}, Host: "a"}, x509.UnknownAuthorityError{}} {
		if msg := explain("https://a", err); !strings.Contains(msg, "证书校验不通过") {
			t.Errorf("%T：%s", err, msg)
		}
	}
	if msg := explain("https://a", context.DeadlineExceeded); !strings.Contains(msg, "超时") {
		t.Errorf("DeadlineExceeded：%s", msg)
	}
	if _, _, _, err := get(context.Background(), http.DefaultClient, "://bad"); err == nil {
		t.Error("非法地址应出错")
	}
}
