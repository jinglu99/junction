// Package dialer 提供管理服务自身的直连拨号。所有直连请求（订阅预检、出口探测）都经它发出：
// Linux 上管理服务的 uid 已被加入 TUN 的 exclude-uid，普通拨号即绕开 TUN；macOS 绑定物理网卡在 M5 实现。
package dialer

import (
	"context"
	"net"
	"time"
)

type DirectDialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// Direct 返回本机直连拨号器。
func Direct() DirectDialer {
	return &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
}
