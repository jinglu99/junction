package publicsrv

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// SettingKey 是公网访问设置在 settings 表里的键（JSON）。
const SettingKey = "public_access"

type Settings struct {
	Enabled        bool     `json:"enabled"`
	BaseURL        string   `json:"baseUrl"`
	Listen         string   `json:"listen"`
	TrustedProxies []string `json:"trustedProxies"`
}

func DefaultSettings() Settings {
	return Settings{Listen: "127.0.0.1:8081", TrustedProxies: []string{"127.0.0.1", "::1"}}
}

// Normalize 整理并校验设置；reserved 是订阅端口不能使用的端口（管理端口、内核 API）及其说明。
func (s Settings) Normalize(reserved map[string]string) (Settings, []string) {
	var errs []string
	s.BaseURL = strings.TrimSuffix(strings.TrimSpace(s.BaseURL), "/")
	s.Listen = strings.TrimSpace(s.Listen)
	if s.BaseURL != "" || s.Enabled {
		u, err := url.Parse(s.BaseURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			errs = append(errs, "公网地址必须是 https:// 开头、不带路径的地址，例如 https://sub.example.com")
		}
	}
	if host, port, err := net.SplitHostPort(s.Listen); err != nil || port == "" {
		errs = append(errs, "订阅端口监听地址格式为 IP:端口，例如 127.0.0.1:8081")
	} else if _, err := netip.ParseAddr(host); host != "" && err != nil {
		errs = append(errs, "订阅端口监听地址要写 IP，不能写域名，例如 127.0.0.1:8081")
	} else if what, ok := reserved[port]; ok {
		errs = append(errs, fmt.Sprintf("订阅端口不能和%s（%s）相同", what, port))
	}
	trusted := []string{}
	for _, t := range s.TrustedProxies {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		if _, err := parsePrefix(t); err != nil {
			errs = append(errs, fmt.Sprintf("受信任的反向代理「%s」不是 IP 或网段", t))
		}
		trusted = append(trusted, t)
	}
	s.TrustedProxies = trusted
	return s, errs
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// ParseTrusted 把已校验过的可信代理列表转成网段。
func ParseTrusted(list []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(list))
	for _, t := range list {
		p, err := parsePrefix(t)
		if err != nil {
			return nil, fmt.Errorf("受信任的反向代理「%s」不是 IP 或网段", t)
		}
		out = append(out, p)
	}
	return out, nil
}

// Service 按公网访问设置启停订阅端口的监听。FixedListen 非空（环境变量 PUBLIC_LISTEN_ADDR）时监听地址固定、始终监听。
type Service struct {
	Server      *Server
	FixedListen string

	mu   sync.Mutex
	addr string
	srv  *http.Server
	done chan struct{}
}

// ErrListen 表示订阅端口监听失败（端口被占用等）。
var ErrListen = errors.New("订阅端口监听失败")

// Apply 生效一份已校验的设置：先换好监听，再更新开关与可信代理。监听失败时保持原状。
func (v *Service) Apply(s Settings) error {
	trusted, err := ParseTrusted(s.TrustedProxies)
	if err != nil {
		return err
	}
	addr := v.FixedListen
	if addr == "" && s.Enabled {
		addr = s.Listen
	}
	if err := v.listen(addr); err != nil {
		return err
	}
	v.Server.SetPolicy(Policy{Enabled: s.Enabled, Trusted: trusted})
	return nil
}

func (v *Service) listen(addr string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if addr == v.addr {
		return nil
	}
	if addr == "" {
		v.stopLocked()
		v.addr = ""
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil && v.srv != nil {
		// 同一端口换监听 IP 时新地址会和旧监听冲突：先停旧的再绑，还不行就恢复旧监听
		old := v.addr
		v.stopLocked()
		v.addr = ""
		if ln, err = net.Listen("tcp", addr); err != nil {
			if oldLn, oldErr := net.Listen("tcp", old); oldErr == nil {
				v.serveLocked(old, oldLn)
			}
		}
	}
	if err != nil {
		return fmt.Errorf("%w：%s（%v）", ErrListen, addr, err)
	}
	v.stopLocked()
	v.serveLocked(addr, ln)
	return nil
}

func (v *Service) serveLocked(addr string, ln net.Listener) {
	srv := &http.Server{Handler: v.Server, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.Serve(ln)
	}()
	v.addr, v.srv, v.done = addr, srv, done
}

// Addr 返回当前监听地址；没有监听时为空。
func (v *Service) Addr() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.addr
}

// Close 停止监听。
func (v *Service) Close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.stopLocked()
	v.addr = ""
}

func (v *Service) stopLocked() {
	if v.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v.srv.Shutdown(ctx)
	<-v.done
	v.srv, v.done = nil, nil
}
