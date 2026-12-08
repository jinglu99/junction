package inbound

import (
	"encoding/base64"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/subscription"
)

func TestNewSSKey(t *testing.T) {
	for cipher, size := range model.SSCiphers {
		a, err := NewSSKey(cipher)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := NewSSKey(cipher)
		raw, err := base64.StdEncoding.DecodeString(a)
		if err != nil || len(raw) != size || a == b {
			t.Errorf("%s：%q（%d 字节，%v），两次相同：%v", cipher, a, len(raw), err, a == b)
		}
	}
	if _, err := NewSSKey("aes-128-gcm"); err == nil {
		t.Error("不支持的加密方式应报错")
	}
}

// 生成的链接用 mihomo 自己解析分享链接的代码读回来，字段一致才算客户端能导入。
func TestShareLinkRoundTrip(t *testing.T) {
	x := model.Inbound{Name: "回家 #1", Type: model.InboundShadowsocks, Port: 8388,
		Cipher: "2022-blake3-aes-256-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="}
	for _, host := range []string{"home.example.com", "203.0.113.7", "2001:db8::1", "[2001:db8::2]"} {
		link, err := ShareLink(x, " "+host+" ")
		if err != nil {
			t.Fatal(err)
		}
		proxies, err := subscription.Proxies([]byte(link))
		if err != nil || len(proxies) != 1 {
			t.Fatalf("%s：mihomo 读不出 %s：%v %v", host, link, proxies, err)
		}
		p := proxies[0]
		want := map[string]any{"type": "ss", "name": "回家 #1", "server": strings.Trim(host, "[]"), "cipher": x.Cipher, "password": x.Password}
		for k, v := range want {
			if p[k] != v {
				t.Errorf("%s：%s = %v，期望 %v（%s）", host, k, p[k], v, link)
			}
		}
		if fmt.Sprint(p["port"]) != "8388" {
			t.Errorf("%s：port = %v", host, p["port"])
		}
	}
}

func TestShareLinkErrors(t *testing.T) {
	ss := model.Inbound{Type: model.InboundShadowsocks, Port: 1, Cipher: DefaultCipher, Password: "x"}
	for _, host := range []string{"", "  ", "https://a.com", "a.com/x", "a.com:443x?"} {
		if _, err := ShareLink(ss, host); err == nil {
			t.Errorf("对外地址 %q 应报错", host)
		}
	}
	if _, err := ShareLink(model.Inbound{Type: "vmess"}, "a.com"); err == nil {
		t.Error("不支持的协议应报错")
	}
}

func TestClientProxy(t *testing.T) {
	x := model.Inbound{ID: "in-1", Name: "回家", Type: model.InboundShadowsocks, Port: 8388, Enabled: true,
		Cipher: "2022-blake3-aes-128-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZg==", UDP: true}
	tests := []struct {
		host, server string
	}{
		{"home.example.com", "home.example.com"},
		{" 203.0.113.7 ", "203.0.113.7"},
		{"[2001:db8::1]", "2001:db8::1"},
	}
	for _, tt := range tests {
		got, err := ClientProxy(x, tt.host)
		if err != nil {
			t.Fatalf("%s: %v", tt.host, err)
		}
		want := map[string]any{"name": "家里（回家）", "type": "ss", "server": tt.server, "port": 8388,
			"cipher": x.Cipher, "password": x.Password, "udp": true}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v，期望 %+v", tt.host, got, want)
		}
	}
	for _, host := range []string{"", "  ", "https://a.com", "a.com/x"} {
		if _, err := ClientProxy(x, host); err == nil {
			t.Errorf("%q 应报错", host)
		}
	}
	x.Type = "vless"
	if _, err := ClientProxy(x, "a.com"); err == nil {
		t.Error("不支持的协议应报错")
	}
}
