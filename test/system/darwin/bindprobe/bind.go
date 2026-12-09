//go:build darwin

package main

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"
)

// syscall 包没有导出 darwin 的 IPV6_BOUND_IF（netinet6/in6.h）。
const ipv6BoundIF = 125

func boundControl(ifIndex int) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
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
		if err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), level, opt, ifIndex)
		}); err != nil {
			return err
		}
		return serr
	}
}

func dialer(ifIndex int, timeout time.Duration) *net.Dialer {
	d := &net.Dialer{Timeout: timeout}
	if ifIndex != 0 {
		d.Control = boundControl(ifIndex)
	}
	return d
}

// dns 为空时用默认解析器（darwin 无 CGO 时经 libSystem，绑网卡对它无效）。
func newResolver(ifIndex int, dns string) *net.Resolver {
	if dns == "" {
		return net.DefaultResolver
	}
	d := dialer(ifIndex, 5*time.Second)
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, dns)
		},
	}
}
