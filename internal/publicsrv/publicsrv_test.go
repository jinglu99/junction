package publicsrv

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/export"
	"github.com/jinglu99/junction/internal/store"
)

var (
	_ Fetcher = (*export.Manager)(nil)
	_ Bans    = (*store.Store)(nil)
)

type link struct {
	body   string
	public bool
}

type fakeFetcher struct {
	links map[string]link
	err   error
	calls []string // 记录 "ip source"
}

func (f *fakeFetcher) Fetch(_ context.Context, token, ip, source string, requirePublic bool) ([]byte, bool, error) {
	if f.err != nil {
		return nil, false, f.err
	}
	l, ok := f.links[token]
	if !ok || (requirePublic && !l.public) {
		return nil, false, nil
	}
	f.calls = append(f.calls, ip+" "+source)
	return []byte(l.body), true, nil
}

type ban struct {
	until int64
	fails int
}

type fakeBans struct {
	m        map[string]ban
	readErr  error
	writeErr error
}

func (b *fakeBans) BanUntil(_ context.Context, ip string, now int64) (int64, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}
	if x, ok := b.m[ip]; ok && x.until > now {
		return x.until, nil
	}
	return 0, nil
}

func (b *fakeBans) Ban(_ context.Context, ip string, until int64, fails int, _ int64) error {
	if b.writeErr != nil {
		return b.writeErr
	}
	b.m[ip] = ban{until, fails}
	return nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock               { return &clock{time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)} }

const good, private = "goodtoken0123456789abcdef", "privatetoken0123456789ab"

func newServer() (*Server, *fakeFetcher, *fakeBans, *clock) {
	f := &fakeFetcher{links: map[string]link{good: {"mixed-port: 7890\n", true}, private: {"x", false}}}
	b := &fakeBans{m: map[string]ban{}}
	c := newClock()
	var logs bytes.Buffer
	s := &Server{Exports: f, Bans: b, Now: c.now, Log: slog.New(slog.NewTextHandler(&logs, nil))}
	s.SetPolicy(Policy{Enabled: true})
	return s, f, b, c
}

func do(s *Server, method, path, remote string, xff ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.RemoteAddr = remote
	for _, v := range xff {
		r.Header.Add("X-Forwarded-For", v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestRoutes(t *testing.T) {
	cases := []struct {
		method, path string
		want         int
	}{
		{"GET", "/sub/" + good, 200},
		{"GET", "/sub/" + good + "?flag=clash", 200},
		{"GET", "/sub/" + private, 404},
		{"GET", "/sub/wrongtoken0123456789abc", 404},
		{"GET", "/sub/", 404},
		{"GET", "/sub/" + good + "/x", 404},
		{"GET", "/sub", 404},
		{"GET", "/", 404},
		{"GET", "/index.html", 404},
		{"GET", "/api/state", 404},
		{"POST", "/api/login", 404},
		{"GET", "/kernel/version", 404},
		{"POST", "/sub/" + good, 404},
		{"HEAD", "/sub/" + good, 404},
		{"PUT", "/sub/" + good, 404},
	}
	for i, c := range cases {
		s, f, _, _ := newServer()
		w := do(s, c.method, c.path, "198.51.100.7:4000")
		if w.Code != c.want {
			t.Errorf("#%d %s %s = %d，期望 %d", i, c.method, c.path, w.Code, c.want)
			continue
		}
		if c.want == 404 && w.Body.Len() != 0 {
			t.Errorf("#%d 404 不应有响应体：%q", i, w.Body.String())
		}
		if c.want == 200 {
			if w.Body.String() != "mixed-port: 7890\n" ||
				w.Header().Get("Content-Disposition") != `attachment; filename="Junction.yaml"` ||
				w.Header().Get("Profile-Update-Interval") != "24" {
				t.Errorf("#%d 响应 = %q %v", i, w.Body.String(), w.Header())
			}
			if len(f.calls) != 1 || f.calls[0] != "198.51.100.7 public" {
				t.Errorf("#%d 访问记录 = %v", i, f.calls)
			}
		}
	}
}

func TestClientIP(t *testing.T) {
	lan := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	cases := []struct {
		name    string
		trusted []netip.Prefix
		remote  string
		xff     []string
		want    string
	}{
		{"直连不信任 XFF", nil, "198.51.100.1:1", []string{"203.0.113.5"}, "198.51.100.1"},
		{"可信代理没带 XFF", nil, "127.0.0.1:1", nil, "127.0.0.1"},
		{"可信代理单个地址", nil, "127.0.0.1:1", []string{"203.0.113.5"}, "203.0.113.5"},
		{"客户端伪造左侧地址", nil, "127.0.0.1:1", []string{"1.1.1.1, 203.0.113.5"}, "203.0.113.5"},
		{"多层可信代理", nil, "127.0.0.1:1", []string{"9.9.9.9, 203.0.113.5, 127.0.0.1"}, "203.0.113.5"},
		{"多个 XFF 头", nil, "127.0.0.1:1", []string{"9.9.9.9", "203.0.113.5"}, "203.0.113.5"},
		{"右侧乱写退回直连地址", nil, "127.0.0.1:1", []string{"203.0.113.5, bogus"}, "127.0.0.1"},
		{"全是可信代理", nil, "127.0.0.1:1", []string{"::1, 127.0.0.1"}, "127.0.0.1"},
		{"IPv4 映射地址", nil, "127.0.0.1:1", []string{"::ffff:203.0.113.9"}, "203.0.113.9"},
		{"IPv6 可信代理", nil, "[::1]:1", []string{"2001:db8::1"}, "2001:db8::1"},
		{"自定义网段", lan, "10.1.1.1:1", []string{"10.2.2.2, 198.51.100.1, 10.3.3.3"}, "198.51.100.1"},
		{"自定义后本机不再可信", lan, "127.0.0.1:1", []string{"203.0.113.5"}, "127.0.0.1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := clientIP(r, c.trusted).String(); got != c.want {
			t.Errorf("%s：%s，期望 %s", c.name, got, c.want)
		}
	}
}

func TestRateLimit(t *testing.T) {
	s, _, b, c := newServer()
	path := "/sub/" + good
	for i := 0; i < RateLimit; i++ {
		// 每次在左边塞不同的假地址，仍按可信代理右侧的真实 IP 计数
		if w := do(s, "GET", path, "127.0.0.1:1", "10.0.0."+string(rune('0'+i))+", 203.0.113.5"); w.Code != 200 {
			t.Fatalf("第 %d 次 = %d", i+1, w.Code)
		}
		c.add(time.Second)
	}
	if w := do(s, "GET", path, "127.0.0.1:1", "8.8.8.8, 203.0.113.5"); w.Code != 429 {
		t.Fatalf("第 11 次 = %d，期望 429", w.Code)
	}
	if w := do(s, "GET", path, "127.0.0.1:1", "203.0.113.6"); w.Code != 200 {
		t.Errorf("其他 IP 不受影响：%d", w.Code)
	}
	if len(b.m) != 0 {
		t.Errorf("限流不算错误，不应封禁：%v", b.m)
	}
	c.add(RateWindow - 9*time.Second)
	if w := do(s, "GET", path, "127.0.0.1:1", "203.0.113.5"); w.Code != 200 {
		t.Errorf("最早的请求滑出窗口后应放行：%d", w.Code)
	}
}

func TestBan(t *testing.T) {
	s, _, b, c := newServer()
	const ip = "203.0.113.8:5000"
	for i := 0; i < FailLimit-1; i++ {
		do(s, "GET", "/sub/wrong"+string(rune('a'+i))+"0123456789abcdef", ip)
		c.add(time.Second)
	}
	if w := do(s, "GET", "/sub/"+good, ip); w.Code != 200 {
		t.Fatalf("错 4 次仍可访问：%d", w.Code)
	}
	c.add(time.Minute) // 避开限流
	banAt := c.t
	if w := do(s, "GET", "/api/state", ip); w.Code != 404 {
		t.Fatalf("第 5 次错误 = %d", w.Code)
	}
	if got := b.m["203.0.113.8"]; got.until != banAt.Add(BanFor).UnixMilli() || got.fails != FailLimit {
		t.Fatalf("封禁记录 = %+v", got)
	}
	c.add(time.Minute)
	if w := do(s, "GET", "/sub/"+good, ip); w.Code != 404 {
		t.Errorf("封禁期间正确 token 也应 404：%d", w.Code)
	}
	if w := do(s, "GET", "/sub/"+good, "203.0.113.9:1"); w.Code != 200 {
		t.Errorf("其他 IP 不受影响：%d", w.Code)
	}
	c.t = banAt.Add(BanFor)
	if w := do(s, "GET", "/sub/"+good, ip); w.Code != 200 {
		t.Errorf("封禁到期后应恢复：%d", w.Code)
	}
}

func TestFailuresOutsideWindowDoNotBan(t *testing.T) {
	s, _, b, c := newServer()
	const ip = "203.0.113.10:1"
	do(s, "GET", "/x", ip)
	c.add(FailWindow + time.Second)
	for i := 0; i < FailLimit-1; i++ {
		do(s, "GET", "/x", ip)
	}
	if len(b.m) != 0 {
		t.Errorf("10 分钟外的错误不应计入：%v", b.m)
	}
	do(s, "GET", "/x", ip)
	if _, ok := b.m["203.0.113.10"]; !ok {
		t.Error("窗口内第 5 次错误应封禁")
	}
}

func TestErrors(t *testing.T) {
	s, f, b, _ := newServer()
	f.err = errors.New("db down")
	if w := do(s, "GET", "/sub/"+good, "203.0.113.1:1"); w.Code != 500 {
		t.Errorf("取配置出错 = %d", w.Code)
	}
	f.err = nil
	b.readErr = errors.New("db down")
	if w := do(s, "GET", "/sub/"+good, "203.0.113.1:1"); w.Code != 500 {
		t.Errorf("读封禁出错 = %d", w.Code)
	}
	b.readErr, b.writeErr = nil, errors.New("db down")
	for i := 0; i < FailLimit; i++ {
		if w := do(s, "GET", "/x", "203.0.113.2:1"); w.Code != 404 {
			t.Errorf("写封禁出错时仍返回 404：%d", w.Code)
		}
	}
	s.Log = nil
	f.err = errors.New("db down")
	if w := do(s, "GET", "/sub/"+good, "203.0.113.3:1"); w.Code != 500 {
		t.Errorf("无日志时取配置出错 = %d", w.Code)
	}
}

func TestSweep(t *testing.T) {
	s, _, _, c := newServer()
	do(s, "GET", "/sub/"+good, "203.0.113.1:1")
	do(s, "GET", "/x", "203.0.113.2:1")
	c.add(RateWindow + time.Second)
	do(s, "GET", "/sub/"+good, "203.0.113.3:1")
	if _, ok := s.hits[netip.MustParseAddr("203.0.113.1")]; ok {
		t.Error("过期的请求计数应被清理")
	}
	if _, ok := s.fails[netip.MustParseAddr("203.0.113.2")]; !ok {
		t.Error("10 分钟内的错误计数应保留")
	}
	c.add(FailWindow)
	do(s, "GET", "/sub/"+good, "203.0.113.3:1")
	if len(s.fails) != 0 || len(s.hits) != 1 {
		t.Errorf("清理后 hits=%d fails=%d", len(s.hits), len(s.fails))
	}
}

func TestDefaultsAndBadRemote(t *testing.T) {
	s := &Server{Exports: &fakeFetcher{}, Bans: &fakeBans{m: map[string]ban{}}}
	if w := do(s, "GET", "/x", "not-an-addr"); w.Code != 404 {
		t.Errorf("无法解析的来源地址 = %d", w.Code)
	}
	if s.now().IsZero() {
		t.Error("默认时钟")
	}
}

func TestDisabled(t *testing.T) {
	s, f, b, _ := newServer()
	s.SetPolicy(Policy{Enabled: false})
	for i := 0; i < FailLimit; i++ {
		if w := do(s, "GET", "/sub/"+good, "203.0.113.20:1"); w.Code != 404 {
			t.Fatalf("总开关关闭时 = %d，期望 404", w.Code)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("总开关关闭时不应取配置：%v", f.calls)
	}
	if _, ok := b.m["203.0.113.20"]; !ok {
		t.Error("总开关关闭时的 404 同样计入错误")
	}
}
