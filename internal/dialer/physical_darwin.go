//go:build darwin

package dialer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/route"
)

// macOS 上 exclude-uid 不可用，桌面版改为把直连请求绑定到物理网卡（IP_BOUND_IF），连同 DNS 一起绕开 TUN。
// 默认解析器在无 CGO 时经 libSystem 走 mDNSResponder，会被 TUN 的 DNS 劫持，所以解析用绑定网卡的 PreferGo 解析器。

var errNoPhysical = errors.New("没有经物理网卡的默认路由")

const (
	ipv6BoundIF = 125       // netinet6/in6.h，syscall 包没有导出
	rtfIFScope  = 0x1000000 // RTF_IFSCOPE：只对指定网卡生效的路由（其他 VPN 常用）
)

// Physical 返回绑定物理网卡的直连拨号器；回环地址不绑定。
func Physical() DirectDialer {
	return &physical{find: findPhysical, timeout: 10 * time.Second}
}

type physical struct {
	find    func() (int, error)
	timeout time.Duration
}

func (p *physical) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return (&net.Dialer{Timeout: p.timeout}).DialContext(ctx, network, addr)
	}
	idx, err := p.find()
	if err != nil {
		return nil, fmt.Errorf("找不到可用的物理网卡（Wi-Fi / 有线）：%w", err)
	}
	return p.bound(idx).DialContext(ctx, network, addr)
}

func (p *physical) bound(idx int) *net.Dialer {
	dns := &net.Dialer{Timeout: 5 * time.Second, Control: boundControl(idx)}
	return &net.Dialer{
		Timeout:   p.timeout,
		KeepAlive: 30 * time.Second,
		Control:   boundControl(idx),
		Resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dns.DialContext(ctx, network, address)
		}},
	}
}

func boundControl(idx int) func(network, address string, c syscall.RawConn) error {
	return func(network, _ string, c syscall.RawConn) error {
		var level, opt int
		switch network {
		case "tcp4", "udp4":
			level, opt = syscall.IPPROTO_IP, syscall.IP_BOUND_IF
		case "tcp6", "udp6":
			level, opt = syscall.IPPROTO_IPV6, ipv6BoundIF
		default:
			return fmt.Errorf("不支持绑定网卡的网络类型：%s", network)
		}
		var serr error
		if err := c.Control(func(fd uintptr) { serr = syscall.SetsockoptInt(int(fd), level, opt, idx) }); err != nil {
			return err
		}
		return serr
	}
}

type defaultRoute struct {
	ifIndex int
	ifName  string
	scoped  bool
}

func findPhysical() (int, error) {
	routes, err := defaultRoutes()
	if err != nil {
		return 0, err
	}
	return pickPhysical(routes)
}

// pickPhysical 选第一条经物理网卡的默认路由：非 scoped 的优先（系统的主默认路由），其次 scoped。
func pickPhysical(routes []defaultRoute) (int, error) {
	cand := slices.DeleteFunc(slices.Clone(routes), func(r defaultRoute) bool { return isVirtual(r.ifName) })
	slices.SortStableFunc(cand, func(a, b defaultRoute) int {
		switch {
		case a.scoped == b.scoped:
			return 0
		case !a.scoped:
			return -1
		}
		return 1
	})
	if len(cand) == 0 {
		return 0, errNoPhysical
	}
	return cand[0].ifIndex, nil
}

func isVirtual(name string) bool {
	for _, p := range []string{"utun", "tun", "ipsec", "ppp", "lo", "gif", "stf", "bridge", "awdl", "llw", "anpi", "ap"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// defaultRoutes 从路由表读取 IPv4 默认路由（0.0.0.0/0）。
func defaultRoutes() ([]defaultRoute, error) {
	rib, err := route.FetchRIB(syscall.AF_INET, route.RIBTypeRoute, 0)
	if err != nil {
		return nil, fmt.Errorf("读取路由表：%w", err)
	}
	msgs, err := route.ParseRIB(route.RIBTypeRoute, rib)
	if err != nil {
		return nil, fmt.Errorf("解析路由表：%w", err)
	}
	var out []defaultRoute
	for _, m := range msgs {
		rm, ok := m.(*route.RouteMessage)
		if !ok || rm.Flags&syscall.RTF_UP == 0 || len(rm.Addrs) <= syscall.RTAX_NETMASK {
			continue
		}
		dst, ok := rm.Addrs[syscall.RTAX_DST].(*route.Inet4Addr)
		if !ok || dst.IP != [4]byte{} {
			continue
		}
		if mask, ok := rm.Addrs[syscall.RTAX_NETMASK].(*route.Inet4Addr); ok && mask.IP != [4]byte{} {
			continue
		}
		ifi, err := net.InterfaceByIndex(rm.Index)
		if err != nil {
			continue
		}
		out = append(out, defaultRoute{ifIndex: rm.Index, ifName: ifi.Name, scoped: rm.Flags&rtfIFScope != 0})
	}
	return out, nil
}
