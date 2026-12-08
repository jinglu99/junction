//go:build darwin

package main

import (
	"net"
	"testing"
	"time"
)

func TestBoundControl(t *testing.T) {
	lo, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, network, listen string
		idx                   int
		ok                    bool
	}{
		{"v4 绑 lo0 连回环", "tcp4", "127.0.0.1:0", lo.Index, true},
		{"v6 绑 lo0 连回环", "tcp6", "[::1]:0", lo.Index, true},
		{"绑不存在的网卡", "tcp4", "127.0.0.1:0", 9999, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ln, err := net.Listen(c.network, c.listen)
			if err != nil {
				t.Skipf("本机不支持 %s：%v", c.network, err)
			}
			defer ln.Close()
			d := net.Dialer{Control: boundControl(c.idx), Timeout: time.Second}
			conn, err := d.Dial(c.network, ln.Addr().String())
			if conn != nil {
				conn.Close()
			}
			if (err == nil) != c.ok {
				t.Fatalf("期望成功=%v，实际 err=%v", c.ok, err)
			}
		})
	}
}

func TestBoundControlRejectsOtherNetworks(t *testing.T) {
	if err := boundControl(1)("unix", "/tmp/x", nil); err == nil {
		t.Fatal("unix 网络应返回错误")
	}
}

func TestNewResolverUnbound(t *testing.T) {
	if newResolver(0, "") != net.DefaultResolver {
		t.Fatal("不绑网卡且不指定 DNS 时应使用默认解析器")
	}
	if r := newResolver(1, "192.0.2.1:53"); r == net.DefaultResolver || !r.PreferGo {
		t.Fatal("指定 DNS 时应使用 PreferGo 解析器")
	}
}
