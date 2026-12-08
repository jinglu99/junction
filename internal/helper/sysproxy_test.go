package helper

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// fakeNetworksetup 模拟 networksetup：按服务保存三种代理与跳过列表。
type fakeNetworksetup struct {
	services []string
	state    map[string]*ServiceProxy
	calls    [][]string
	failOn   string
}

func newFakeNS(services ...string) *fakeNetworksetup {
	f := &fakeNetworksetup{services: services, state: map[string]*ServiceProxy{}}
	for _, s := range services {
		if !strings.HasPrefix(s, "*") {
			f.state[s] = &ServiceProxy{}
		}
	}
	return f
}

func (f *fakeNetworksetup) run(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, args)
	if args[0] == f.failOn {
		return "", errors.New("boom")
	}
	if args[0] == "-listallnetworkservices" {
		return "An asterisk (*) denotes that a network service is disabled.\n" + strings.Join(f.services, "\n") + "\n", nil
	}
	sp := f.state[args[1]]
	pick := func(k string) *ProxySetting {
		switch {
		case strings.Contains(k, "secureweb"):
			return &sp.Secure
		case strings.Contains(k, "socks"):
			return &sp.Socks
		}
		return &sp.Web
	}
	switch {
	case args[0] == "-getproxybypassdomains":
		if len(sp.Bypass) == 0 {
			return "There aren't any bypass domains set on " + args[1] + ".\n", nil
		}
		return strings.Join(sp.Bypass, "\n") + "\n", nil
	case args[0] == "-setproxybypassdomains":
		sp.Bypass = nil
		if args[2] != "Empty" {
			sp.Bypass = slices.Clone(args[2:])
		}
	case strings.HasPrefix(args[0], "-get"):
		s := pick(args[0])
		yes := "No"
		if s.Enabled {
			yes = "Yes"
		}
		return fmt.Sprintf("Enabled: %s\nServer: %s\nPort: %d\nAuthenticated Proxy Enabled: 0\n", yes, s.Server, s.Port), nil
	case strings.HasSuffix(args[0], "state"):
		pick(args[0]).Enabled = args[2] == "on"
	default:
		s := pick(args[0])
		s.Server = args[2]
		fmt.Sscan(args[3], &s.Port)
	}
	return "", nil
}

func TestSysProxyEnableDisableRestores(t *testing.T) {
	f := newFakeNS("Wi-Fi", "USB LAN", "*Bluetooth PAN")
	*f.state["Wi-Fi"] = ServiceProxy{Web: ProxySetting{Enabled: true, Server: "10.0.0.2", Port: 3128}, Bypass: []string{"*.corp"}}
	p := SysProxy{Run: f.run}
	ctx := context.Background()

	saved, err := p.Enable(ctx, 7890, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, svc := range []string{"Wi-Fi", "USB LAN"} {
		sp := f.state[svc]
		for _, s := range []ProxySetting{sp.Web, sp.Secure, sp.Socks} {
			if s != (ProxySetting{Enabled: true, Server: "127.0.0.1", Port: 7890}) {
				t.Fatalf("%s 未指向 Junction：%+v", svc, s)
			}
		}
		if !slices.Contains(sp.Bypass, "192.168.0.0/16") {
			t.Fatalf("%s 跳过列表 %v", svc, sp.Bypass)
		}
	}
	if port, _ := p.Port(ctx); port != 7890 {
		t.Fatalf("Port = %d", port)
	}
	// 换端口再开一次：原设置不被 Junction 的设置覆盖
	saved, err = p.Enable(ctx, 7891, saved)
	if err != nil {
		t.Fatal(err)
	}
	if saved["Wi-Fi"].Web.Server != "10.0.0.2" {
		t.Fatalf("原设置被覆盖：%+v", saved["Wi-Fi"])
	}
	if err := p.Disable(ctx, saved); err != nil {
		t.Fatal(err)
	}
	wifi := f.state["Wi-Fi"]
	if wifi.Web != (ProxySetting{Enabled: true, Server: "10.0.0.2", Port: 3128}) || wifi.Secure.Enabled || !slices.Equal(wifi.Bypass, []string{"*.corp"}) {
		t.Fatalf("Wi-Fi 未恢复：%+v", wifi)
	}
	if usb := f.state["USB LAN"]; usb.Web.Enabled || usb.Socks.Enabled || usb.Bypass != nil {
		t.Fatalf("USB LAN 未恢复：%+v", usb)
	}
	if port, _ := p.Port(ctx); port != 0 {
		t.Fatalf("关闭后 Port = %d", port)
	}
	for _, c := range f.calls {
		if c[0] != "-listallnetworkservices" && strings.Contains(c[1], "Bluetooth") {
			t.Fatal("不应修改停用的服务")
		}
	}
}

func TestSysProxyDisableWithoutRecord(t *testing.T) {
	f := newFakeNS("Wi-Fi")
	*f.state["Wi-Fi"] = ServiceProxy{Web: ProxySetting{Enabled: true, Server: "127.0.0.1", Port: 7890}}
	if err := (SysProxy{Run: f.run}).Disable(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if f.state["Wi-Fi"].Web.Enabled {
		t.Fatal("没有记录时应关闭代理")
	}
}

// 没在 Junction 里开过系统代理就退出时，用户自己配的代理（公司 PAC、别的工具）不能被清掉
func TestSysProxyDisableKeepsForeignSettings(t *testing.T) {
	f := newFakeNS("Wi-Fi", "Ethernet")
	corp := ServiceProxy{Web: ProxySetting{Enabled: true, Server: "10.1.1.1", Port: 8080}, Bypass: []string{"*.corp"}}
	*f.state["Wi-Fi"] = corp
	*f.state["Ethernet"] = ServiceProxy{Web: ProxySetting{Enabled: true, Server: "127.0.0.1", Port: 7890}}
	if err := (SysProxy{Run: f.run}).Disable(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := *f.state["Wi-Fi"]; got.Web != corp.Web || len(got.Bypass) != 1 || got.Bypass[0] != "*.corp" {
		t.Fatalf("用户自己的代理被改了：%+v", got)
	}
	if f.state["Ethernet"].Web.Enabled {
		t.Fatal("指向本机的残留代理应关闭")
	}
}

func TestSysProxyPortMismatch(t *testing.T) {
	f := newFakeNS("Wi-Fi", "Ethernet")
	*f.state["Wi-Fi"] = ServiceProxy{Web: ProxySetting{Enabled: true, Server: "127.0.0.1", Port: 7890}}
	*f.state["Ethernet"] = ServiceProxy{Web: ProxySetting{Enabled: true, Server: "127.0.0.1", Port: 7897}}
	if port, err := (SysProxy{Run: f.run}).Port(context.Background()); err != nil || port != 0 {
		t.Fatalf("端口不一致时应视为没开：%d %v", port, err)
	}
}

func TestSysProxyErrors(t *testing.T) {
	for _, op := range []string{"-listallnetworkservices", "-getwebproxy", "-setwebproxy", "-getproxybypassdomains"} {
		f := newFakeNS("Wi-Fi")
		f.failOn = op
		if _, err := (SysProxy{Run: f.run}).Enable(context.Background(), 7890, nil); err == nil {
			t.Errorf("%s 失败时 Enable 应报错", op)
		}
	}
	f := newFakeNS("Wi-Fi")
	*f.state["Wi-Fi"] = ServiceProxy{Web: ProxySetting{Enabled: true, Server: "127.0.0.1", Port: 7890}}
	f.failOn = "-setwebproxystate"
	if err := (SysProxy{Run: f.run}).Disable(context.Background(), nil); err == nil {
		t.Error("Disable 失败时应报错")
	}
}
