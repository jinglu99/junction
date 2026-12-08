package helper

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// 系统代理跳过的地址：本机、局域网和链路本地地址。
var proxyBypass = []string{"127.0.0.1", "localhost", "*.local", "169.254.0.0/16", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "::1", "fe80::/10"}

// ProxySetting 是一个网络服务上一种代理的设置。
type ProxySetting struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server,omitempty"`
	Port    int    `json:"port,omitempty"`
}

// ServiceProxy 是一个网络服务开启 Junction 代理之前的原设置。
type ServiceProxy struct {
	Web    ProxySetting `json:"web"`
	Secure ProxySetting `json:"secure"`
	Socks  ProxySetting `json:"socks"`
	Bypass []string     `json:"bypass,omitempty"`
}

var proxyKinds = []struct{ get, set, state string }{
	{"-getwebproxy", "-setwebproxy", "-setwebproxystate"},
	{"-getsecurewebproxy", "-setsecurewebproxy", "-setsecurewebproxystate"},
	{"-getsocksfirewallproxy", "-setsocksfirewallproxy", "-setsocksfirewallproxystate"},
}

// SysProxy 经 networksetup 设置所有启用的网络服务的 HTTP / HTTPS / SOCKS 代理。
type SysProxy struct {
	// Run 执行 networksetup 并返回输出；测试里替换。
	Run func(ctx context.Context, args ...string) (string, error)
}

func RunNetworksetup(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/networksetup", args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("networksetup %s：%w：%s", args[0], err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// Services 列出启用的网络服务（名称前带 * 的是停用的）。
func (p SysProxy) Services(ctx context.Context) ([]string, error) {
	out, err := p.Run(ctx, "-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	var svcs []string
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if i == 0 && strings.Contains(line, "asterisk") || line == "" || strings.HasPrefix(line, "*") {
			continue
		}
		svcs = append(svcs, line)
	}
	return svcs, nil
}

func (p SysProxy) read(ctx context.Context, svc string) (ServiceProxy, error) {
	var sp ServiceProxy
	dst := []*ProxySetting{&sp.Web, &sp.Secure, &sp.Socks}
	for i, k := range proxyKinds {
		out, err := p.Run(ctx, k.get, svc)
		if err != nil {
			return sp, err
		}
		*dst[i] = parseProxy(out)
	}
	out, err := p.Run(ctx, "-getproxybypassdomains", svc)
	if err != nil {
		return sp, err
	}
	if !strings.Contains(out, "aren't any") {
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				sp.Bypass = append(sp.Bypass, l)
			}
		}
	}
	return sp, nil
}

func parseProxy(out string) ProxySetting {
	var s ProxySetting
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Enabled":
			s.Enabled = v == "Yes"
		case "Server":
			s.Server = v
		case "Port":
			s.Port, _ = strconv.Atoi(v)
		}
	}
	return s
}

func (p SysProxy) write(ctx context.Context, svc string, sp ServiceProxy) error {
	src := []ProxySetting{sp.Web, sp.Secure, sp.Socks}
	for i, k := range proxyKinds {
		s := src[i]
		if s.Server != "" && s.Port > 0 {
			if _, err := p.Run(ctx, k.set, svc, s.Server, strconv.Itoa(s.Port)); err != nil {
				return err
			}
		}
		state := "off"
		if s.Enabled {
			state = "on"
		}
		if _, err := p.Run(ctx, k.state, svc, state); err != nil {
			return err
		}
	}
	bypass := sp.Bypass
	if len(bypass) == 0 {
		bypass = []string{"Empty"}
	}
	_, err := p.Run(ctx, append([]string{"-setproxybypassdomains", svc}, bypass...)...)
	return err
}

// Enable 把所有启用的网络服务指向 127.0.0.1:port；saved 里没有的服务先记下原设置（已记过的不覆盖，
// 这样重复开启或换端口时恢复的仍是开启 Junction 之前的设置）。返回更新后的原设置。
func (p SysProxy) Enable(ctx context.Context, port int, saved map[string]ServiceProxy) (map[string]ServiceProxy, error) {
	svcs, err := p.Services(ctx)
	if err != nil {
		return saved, err
	}
	if saved == nil {
		saved = map[string]ServiceProxy{}
	}
	on := ProxySetting{Enabled: true, Server: "127.0.0.1", Port: port}
	for _, svc := range svcs {
		if _, ok := saved[svc]; !ok {
			orig, err := p.read(ctx, svc)
			if err != nil {
				return saved, err
			}
			saved[svc] = orig
		}
		if err := p.write(ctx, svc, ServiceProxy{Web: on, Secure: on, Socks: on, Bypass: proxyBypass}); err != nil {
			return saved, err
		}
	}
	return saved, nil
}

// Disable 恢复开启前的设置。没有记录的服务只在它指向本机（Junction 残留的设置）时关掉，
// 用户自己配的代理保持不动。
func (p SysProxy) Disable(ctx context.Context, saved map[string]ServiceProxy) error {
	svcs, err := p.Services(ctx)
	if err != nil {
		return err
	}
	for _, svc := range svcs {
		orig, ok := saved[svc]
		if !ok {
			cur, err := p.read(ctx, svc)
			if err != nil {
				return err
			}
			if cur.Web.Server != "127.0.0.1" && cur.Secure.Server != "127.0.0.1" && cur.Socks.Server != "127.0.0.1" {
				continue
			}
			orig = ServiceProxy{}
		}
		if err := p.write(ctx, svc, orig); err != nil {
			return err
		}
	}
	return nil
}

// Port 返回系统代理当前指向的本机端口：所有启用的服务的 HTTP 代理都是 127.0.0.1:port 才算开着，否则为 0。
func (p SysProxy) Port(ctx context.Context) (int, error) {
	svcs, err := p.Services(ctx)
	if err != nil {
		return 0, err
	}
	port := 0
	for _, svc := range svcs {
		out, err := p.Run(ctx, "-getwebproxy", svc)
		if err != nil {
			return 0, err
		}
		s := parseProxy(out)
		if !s.Enabled || s.Server != "127.0.0.1" || (port != 0 && s.Port != port) {
			return 0, nil
		}
		port = s.Port
	}
	return port, nil
}
