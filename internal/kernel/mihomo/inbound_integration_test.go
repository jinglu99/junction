//go:build integration

package mihomo

import (
	"context"
	"fmt"
	"io"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/metacubex/mihomo/adapter"

	"github.com/jinglu99/junction/internal/inbound"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/subscription"
)

// 真实 mihomo v1.19.34：Shadowsocks 2022 入站经分享链接连得进来；出口指定分组时流量走那个分组，
// 不指定时走主规则（这里兜底是 DIRECT）。
func TestShadowsocksInboundLive(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go io.Copy(c, c)
		}
	}()

	s := baseSnapshot(t, freePort(t))
	s.Rules = []model.Rule{{ID: "m", Order: 0, Type: model.RuleMatch, Target: model.Direct, Enabled: true}}
	key, _ := inbound.NewSSKey(inbound.DefaultCipher)
	viaGroup := model.Inbound{ID: "a", Name: "走分组", Type: model.InboundShadowsocks, Port: freePort(t), Enabled: true,
		Exit: "g", Cipher: inbound.DefaultCipher, Password: key, UDP: true}
	viaRules := viaGroup
	viaRules.ID, viaRules.Name, viaRules.Port, viaRules.Exit = "b", "走规则", freePort(t), ""
	s.Inbounds = []model.Inbound{viaGroup, viaRules}
	k := startKernel(t, s)

	for _, c := range []struct {
		in     model.Inbound
		chains []string
	}{
		{viaGroup, []string{"DIRECT", "选择"}},
		{viaRules, []string{"DIRECT"}},
	} {
		link, err := inbound.ShareLink(c.in, "127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		proxies, err := subscription.Proxies([]byte(link))
		if err != nil || len(proxies) != 1 {
			t.Fatalf("解析分享链接：%v %v", proxies, err)
		}
		client, err := adapter.ParseProxy(proxies[0])
		if err != nil {
			t.Fatal(err)
		}
		md, _ := metadata(echo.Addr().String())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		conn, err := client.DialContext(ctx, md)
		cancel()
		if err != nil {
			t.Fatalf("%s：经入站连接失败：%v\n%s", c.in.Name, err, k.log())
		}
		msg := []byte(fmt.Sprintf("hello via %s", c.in.Name))
		conn.Write(msg)
		got := make([]byte, len(msg))
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadFull(conn, got); err != nil || string(got) != string(msg) {
			t.Fatalf("%s：回显 %q（%v）\n%s", c.in.Name, got, err, k.log())
		}

		conns, err := k.client.Connections(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, x := range conns {
			if x.Metadata.DestinationPort == fmt.Sprint(echo.Addr().(*net.TCPAddr).Port) && reflect.DeepEqual(x.Chains, c.chains) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s：没有找到链路为 %v 的连接：%+v", c.in.Name, c.chains, conns)
		}
		conn.Close()
		// 等这条连接从连接表里消失，免得和下一个入站的连接混在一起
		time.Sleep(300 * time.Millisecond)
	}
}
