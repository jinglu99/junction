// Package publicsrv 是独立的订阅端口：只提供 GET /sub/:token，其余一律 404；按真实客户端 IP 限流与封禁。
package publicsrv

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/export"
	"github.com/jinglu99/junction/internal/mask"
)

const (
	RateLimit  = 10 // 每个 IP 每个 RateWindow 内最多请求次数
	RateWindow = time.Minute
	FailLimit  = 5 // FailWindow 内 404 达到此次数即封禁
	FailWindow = 10 * time.Minute
	BanFor     = time.Hour
)

// Fetcher 按 token 取客户端配置；ok=false 表示 token 无效或链接未允许公网访问。
type Fetcher interface {
	Fetch(ctx context.Context, token, clientIP, source string, requirePublic bool) (body []byte, ok bool, err error)
}

// Bans 是持久化的封禁表，重启后封禁仍然生效。时间均为毫秒。
type Bans interface {
	BanUntil(ctx context.Context, ip string, now int64) (int64, error)
	Ban(ctx context.Context, ip string, until int64, failCount int, now int64) error
}

// DefaultTrusted 是默认信任的反向代理地址：本机。
var DefaultTrusted = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}

// Policy 是订阅端口的运行时开关：公网总开关关闭时所有请求都按 404 处理；
// 只信任 Trusted 传来的 X-Forwarded-For，nil 时用 DefaultTrusted。
type Policy struct {
	Enabled bool
	Trusted []netip.Prefix
}

type Server struct {
	Exports Fetcher
	Bans    Bans
	Now     func() time.Time
	Log     *slog.Logger

	mu     sync.Mutex
	policy Policy
	hits   map[netip.Addr][]time.Time
	fails  map[netip.Addr][]time.Time
	swept  time.Time
	probes map[string]bool // 公网可达检测登记的一次性 token → 是否已到达
}

func (s *Server) SetPolicy(p Policy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policy = p
}

func (s *Server) currentPolicy() Policy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token, isSub := subToken(r)
	// 探测 token 只有发起检测的管理服务知道，照常回 404，不计入限流和错误
	if isSub && s.takeProbe(token) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	now := s.now()
	policy := s.currentPolicy()
	ip := clientIP(r, policy.Trusted)
	until, err := s.Bans.BanUntil(ctx, ip.String(), now.UnixMilli())
	if err != nil {
		s.logError("读取封禁记录出错", "ip", ip, "err", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if until > 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !s.allow(ip, now) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	var body []byte
	found := false
	if isSub && policy.Enabled {
		body, found, err = s.Exports.Fetch(ctx, token, ip.String(), "public", true)
		if err != nil {
			s.logError("公网订阅拉取出错", "token", mask.Token(token), "ip", ip, "err", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	if !found {
		s.fail(ctx, ip, now)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	export.WriteSubscriptionResponse(w, body)
}

func subToken(r *http.Request) (string, bool) {
	if r.Method != http.MethodGet {
		return "", false
	}
	token, ok := strings.CutPrefix(r.URL.Path, "/sub/")
	if !ok || token == "" || strings.Contains(token, "/") {
		return "", false
	}
	return token, true
}

// clientIP 取真实客户端 IP：直连方不是可信代理时忽略 X-Forwarded-For；
// 是可信代理时从右往左跳过可信代理，取第一个不可信的地址，客户端自己塞在左边的假地址不起作用。
func clientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	remote := ap.Addr().Unmap()
	if !isTrusted(trusted, remote) {
		return remote
	}
	var parts []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		parts = append(parts, strings.Split(v, ",")...)
	}
	for i := len(parts) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			return remote
		}
		if a = a.Unmap(); !isTrusted(trusted, a) {
			return a
		}
	}
	return remote
}

func isTrusted(list []netip.Prefix, a netip.Addr) bool {
	if list == nil {
		list = DefaultTrusted
	}
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (s *Server) allow(ip netip.Addr, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	h := recent(s.hits[ip], now.Add(-RateWindow))
	if len(h) >= RateLimit {
		s.hits[ip] = h
		return false
	}
	s.hits[ip] = append(h, now)
	return true
}

func (s *Server) fail(ctx context.Context, ip netip.Addr, now time.Time) {
	s.mu.Lock()
	f := append(recent(s.fails[ip], now.Add(-FailWindow)), now)
	if len(f) < FailLimit {
		s.fails[ip] = f
		s.mu.Unlock()
		return
	}
	delete(s.fails, ip)
	s.mu.Unlock()
	if err := s.Bans.Ban(ctx, ip.String(), now.Add(BanFor).UnixMilli(), len(f), now.UnixMilli()); err != nil {
		s.logError("写入封禁记录出错", "ip", ip, "err", err)
		return
	}
	if s.Log != nil {
		s.Log.Warn("订阅端口封禁 IP", "ip", ip, "failures", len(f), "for", BanFor)
	}
}

// sweep 每分钟清理一次过期的计数，避免大量一次性 IP 占住内存。调用方持有锁。
func (s *Server) sweep(now time.Time) {
	if s.hits == nil {
		s.hits, s.fails, s.swept = map[netip.Addr][]time.Time{}, map[netip.Addr][]time.Time{}, now
		return
	}
	if now.Sub(s.swept) < RateWindow {
		return
	}
	s.swept = now
	for ip, ts := range s.hits {
		if ts = recent(ts, now.Add(-RateWindow)); len(ts) == 0 {
			delete(s.hits, ip)
		} else {
			s.hits[ip] = ts
		}
	}
	for ip, ts := range s.fails {
		if ts = recent(ts, now.Add(-FailWindow)); len(ts) == 0 {
			delete(s.fails, ip)
		} else {
			s.fails[ip] = ts
		}
	}
}

func recent(ts []time.Time, after time.Time) []time.Time {
	i := 0
	for i < len(ts) && !ts[i].After(after) {
		i++
	}
	return ts[i:]
}

func (s *Server) logError(msg string, args ...any) {
	if s.Log != nil {
		s.Log.Error(msg, args...)
	}
}
