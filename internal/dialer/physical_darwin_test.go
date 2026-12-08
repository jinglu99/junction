//go:build darwin

package dialer

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestPickPhysical(t *testing.T) {
	cases := []struct {
		name   string
		routes []defaultRoute
		want   int
		ok     bool
	}{
		{"只有物理网卡", []defaultRoute{{ifIndex: 15, ifName: "en0"}}, 15, true},
		{"TUN 在前时跳过", []defaultRoute{{ifIndex: 30, ifName: "utun6"}, {ifIndex: 15, ifName: "en0"}}, 15, true},
		{"其他 VPN 的 scoped 默认路由", []defaultRoute{{ifIndex: 25, ifName: "utun4", scoped: true}, {ifIndex: 15, ifName: "en0"}}, 15, true},
		{"物理网卡的 scoped 路由排在非 scoped 之后", []defaultRoute{{ifIndex: 7, ifName: "en7", scoped: true}, {ifIndex: 5, ifName: "en5"}}, 5, true},
		{"只剩 scoped 的物理网卡", []defaultRoute{{ifIndex: 7, ifName: "en7", scoped: true}}, 7, true},
		{"全是虚拟网卡", []defaultRoute{{ifIndex: 30, ifName: "utun6"}, {ifIndex: 31, ifName: "ipsec0"}, {ifIndex: 32, ifName: "ppp0"}}, 0, false},
		{"没有默认路由", nil, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := pickPhysical(c.routes)
			if (err == nil) != c.ok || got != c.want {
				t.Fatalf("pickPhysical = %d, %v；期望 %d, ok=%v", got, err, c.want, c.ok)
			}
		})
	}
}

func TestIsVirtual(t *testing.T) {
	for name, want := range map[string]bool{
		"en0": false, "en7": false, "bridge0": true, "utun3": true, "ipsec0": true, "ppp0": true,
		"lo0": true, "awdl0": true, "llw0": true, "anpi0": true, "gif0": true, "stf0": true, "tun0": true, "ap1": true,
	} {
		if got := isVirtual(name); got != want {
			t.Errorf("isVirtual(%q) = %v，期望 %v", name, got, want)
		}
	}
}

func TestPhysicalDialerLoopbackNotBound(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	d := &physical{find: func() (int, error) { return 9999, nil }, timeout: time.Second}
	conn, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("回环地址不应绑定网卡：%v", err)
	}
	conn.Close()
}

func TestPhysicalDialerBindsInterface(t *testing.T) {
	lo, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	bad := &physical{find: func() (int, error) { return 9999, nil }, timeout: time.Second}
	if c, err := bad.bound(9999).DialContext(context.Background(), "tcp", ln.Addr().String()); err == nil {
		c.Close()
		t.Fatal("绑定不存在的网卡应失败")
	}
	good := &physical{find: func() (int, error) { return lo.Index, nil }, timeout: time.Second}
	c, err := good.bound(lo.Index).DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("绑定 lo0 连回环应成功：%v", err)
	}
	c.Close()
}

func TestPhysicalDialerNoInterface(t *testing.T) {
	d := &physical{find: func() (int, error) { return 0, errNoPhysical }, timeout: time.Second}
	if _, err := d.DialContext(context.Background(), "tcp", "192.0.2.1:80"); err == nil {
		t.Fatal("找不到物理网卡时应报错")
	}
}

func TestDefaultRoutesReadable(t *testing.T) {
	routes, err := defaultRoutes()
	if err != nil {
		t.Fatalf("读取路由表失败：%v", err)
	}
	idx, err := pickPhysical(routes)
	t.Logf("默认路由 %+v，选中网卡 %d（%v）", routes, idx, err)
}
