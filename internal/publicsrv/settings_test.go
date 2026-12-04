package publicsrv

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	reserved := map[string]string{"8080": "管理端口", "9090": "内核 API 端口"}
	cases := []struct {
		name string
		in   Settings
		out  Settings
		errs []string
	}{
		{"默认值", DefaultSettings(), DefaultSettings(), nil},
		{"开启并去掉末尾斜杠与空格",
			Settings{Enabled: true, BaseURL: " https://sub.example.com/ ", Listen: " 0.0.0.0:8081 ", TrustedProxies: []string{" 192.168.1.0/24 ", "", "::1"}},
			Settings{Enabled: true, BaseURL: "https://sub.example.com", Listen: "0.0.0.0:8081", TrustedProxies: []string{"192.168.1.0/24", "::1"}}, nil},
		{"带端口的公网地址", Settings{Enabled: true, BaseURL: "https://sub.example.com:8443", Listen: "127.0.0.1:8081"},
			Settings{Enabled: true, BaseURL: "https://sub.example.com:8443", Listen: "127.0.0.1:8081", TrustedProxies: []string{}}, nil},
		{"开启但没填公网地址", Settings{Enabled: true, Listen: "127.0.0.1:8081"}, Settings{}, []string{"公网地址必须是 https://"}},
		{"http 地址", Settings{BaseURL: "http://sub.example.com", Listen: "127.0.0.1:8081"}, Settings{}, []string{"公网地址必须是 https://"}},
		{"带路径", Settings{Enabled: true, BaseURL: "https://sub.example.com/junction", Listen: "127.0.0.1:8081"}, Settings{}, []string{"不带路径"}},
		{"带账号", Settings{Enabled: true, BaseURL: "https://u:p@sub.example.com", Listen: "127.0.0.1:8081"}, Settings{}, []string{"公网地址"}},
		{"监听地址格式错", Settings{Listen: "8081"}, Settings{}, []string{"IP:端口"}},
		{"监听地址是域名", Settings{Listen: "localhost:8081"}, Settings{}, []string{"不能写域名"}},
		{"和管理端口相同", Settings{Listen: "127.0.0.1:8080"}, Settings{}, []string{"不能和管理端口（8080）相同"}},
		{"和内核 API 相同", Settings{Listen: ":9090"}, Settings{}, []string{"内核 API 端口"}},
		{"可信代理写错", Settings{Listen: "127.0.0.1:8081", TrustedProxies: []string{"nginx", "10.0.0.0/33"}}, Settings{},
			[]string{"「nginx」不是 IP 或网段", "「10.0.0.0/33」不是 IP 或网段"}},
	}
	for _, c := range cases {
		got, errs := c.in.Normalize(reserved)
		if len(errs) != len(c.errs) {
			t.Errorf("%s：errs = %v，期望 %v", c.name, errs, c.errs)
			continue
		}
		for i := range errs {
			if !strings.Contains(errs[i], c.errs[i]) {
				t.Errorf("%s：第 %d 条 %q 不含 %q", c.name, i, errs[i], c.errs[i])
			}
		}
		if c.errs == nil && !reflect.DeepEqual(got, c.out) {
			t.Errorf("%s：%+v，期望 %+v", c.name, got, c.out)
		}
	}
}

func TestParseTrusted(t *testing.T) {
	got, err := ParseTrusted([]string{"127.0.0.1", "::ffff:10.0.0.1", "192.168.1.9/24", "fd00::/8"})
	want := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("10.0.0.1/32"),
		netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("fd00::/8"),
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ParseTrusted = %v %v", got, err)
	}
	if _, err := ParseTrusted([]string{"bogus"}); err == nil {
		t.Error("非法地址应报错")
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func reachable(addr string) int {
	resp, err := http.Get("http://" + addr + "/sub/" + good)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestServiceApply(t *testing.T) {
	s, _, _, _ := newServer()
	v := &Service{Server: s}
	defer v.Close()
	addr := freeAddr(t)
	on := Settings{Enabled: true, Listen: addr, TrustedProxies: []string{"127.0.0.1"}}

	if err := v.Apply(Settings{Listen: addr}); err != nil || v.Addr() != "" || s.currentPolicy().Enabled {
		t.Fatalf("关闭时不监听：%v %q", err, v.Addr())
	}
	if err := v.Apply(on); err != nil || v.Addr() != addr {
		t.Fatalf("开启后监听：%v %q", err, v.Addr())
	}
	if code := reachable(addr); code != 200 {
		t.Errorf("开启后拉取 = %d", code)
	}
	if err := v.Apply(on); err != nil || v.Addr() != addr {
		t.Errorf("重复生效同一设置：%v", err)
	}

	// 新地址被占用：报错并保留原来的监听
	busy, _ := net.Listen("tcp", "127.0.0.1:0")
	defer busy.Close()
	moved := on
	moved.Listen = busy.Addr().String()
	if err := v.Apply(moved); !errors.Is(err, ErrListen) || v.Addr() != addr {
		t.Fatalf("新地址被占用：%v %q", err, v.Addr())
	}
	if code := reachable(addr); code != 200 {
		t.Errorf("失败后原监听仍可用 = %d", code)
	}

	// 换到另一个空闲地址
	next := on
	next.Listen = freeAddr(t)
	if err := v.Apply(next); err != nil || v.Addr() != next.Listen || reachable(addr) != 0 || reachable(next.Listen) != 200 {
		t.Errorf("换地址：%v %q", err, v.Addr())
	}

	if err := v.Apply(Settings{Listen: next.Listen}); err != nil || v.Addr() != "" || reachable(next.Listen) != 0 {
		t.Errorf("关闭后停止监听：%v %q", err, v.Addr())
	}
	if err := v.Apply(Settings{TrustedProxies: []string{"bogus"}}); err == nil {
		t.Error("可信代理非法应报错")
	}
}

func TestServiceFixedListen(t *testing.T) {
	s, _, _, _ := newServer()
	addr := freeAddr(t)
	v := &Service{Server: s, FixedListen: addr}
	if err := v.Apply(Settings{Listen: "127.0.0.1:1"}); err != nil || v.Addr() != addr {
		t.Fatalf("固定监听地址：%v %q", err, v.Addr())
	}
	if code := reachable(addr); code != 404 {
		t.Errorf("总开关关闭时 = %d，期望 404", code)
	}
	if err := v.Apply(Settings{Enabled: true, Listen: "127.0.0.1:1"}); err != nil || reachable(addr) != 200 {
		t.Errorf("开启后 = %v", err)
	}
	v.Close()
	if v.Addr() != "" || reachable(addr) != 0 {
		t.Error("Close 后应停止监听")
	}
}
