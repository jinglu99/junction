//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/metacubex/mihomo/adapter"
	C "github.com/metacubex/mihomo/constant"

	"github.com/jinglu99/junction/internal/inbound"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/subscription"
)

// freeTCPUDPPort 找一个 TCP 和 UDP 都空闲的本机端口（入站开了 UDP，两者都要监听）。
func freeTCPUDPPort(t *testing.T) int {
	t.Helper()
	for range 100 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		pc, err := net.ListenPacket("udp", net.JoinHostPort("0.0.0.0", fmt.Sprint(port)))
		ln.Close()
		if err != nil {
			continue
		}
		pc.Close()
		return port
	}
	t.Fatal("找不到 TCP 和 UDP 都空闲的端口")
	return 0
}

// inboundClient 像手机一样：导入分享链接，经入站访问网站。
func inboundClient(t *testing.T, x model.Inbound) *http.Client {
	t.Helper()
	link, err := inbound.ShareLink(x, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	proxies, err := subscription.Proxies([]byte(link))
	if err != nil || len(proxies) != 1 {
		t.Fatalf("解析分享链接 %s：%v %v", link, proxies, err)
	}
	p, err := adapter.ParseProxy(proxies[0])
	if err != nil {
		t.Fatal(err)
	}
	dial := func(ctx context.Context, _, addr string) (net.Conn, error) {
		md := &C.Metadata{NetWork: C.TCP}
		if err := md.SetRemoteAddress(addr); err != nil {
			return nil, err
		}
		return p.DialContext(ctx, md)
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true}}
}

// 三种出口：走主规则时按主规则被拒绝；全部直连时不看规则；固定分组时经那个分组出去。
func TestInboundExits(t *testing.T) {
	e := newApplyEnv(t)
	target := "http://" + e.env.FakeAddr + "/"
	e.setRule(t, "127.0.0.1/32", model.Reject)

	w, err := e.st.Working(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := w.Snapshot
	s.Groups = []model.Group{{ID: "g", Name: "代理", Type: model.GroupSelect, Members: []string{model.Direct}}}
	mk := func(id, name, exit string) model.Inbound {
		key, _ := inbound.NewSSKey(inbound.DefaultCipher)
		port := freeTCPUDPPort(t)
		return model.Inbound{ID: id, Name: name, Type: model.InboundShadowsocks, Port: port, Enabled: true,
			Exit: exit, Cipher: inbound.DefaultCipher, Password: key, UDP: true}
	}
	viaRules, direct, viaGroup := mk("a", "走主规则", ""), mk("b", "全部直连", model.Direct), mk("c", "走分组", "g")
	s.Inbounds = []model.Inbound{viaRules, direct, viaGroup}
	if _, err := e.st.SaveWorking(context.Background(), s, w.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.Apply(context.Background(), "入站", nil); err != nil {
		t.Fatal(err)
	}

	if err := get(inboundClient(t, viaRules), target); err == nil {
		t.Error("走主规则的入站应按主规则被拒绝")
	}
	if err := get(inboundClient(t, direct), target); err != nil {
		t.Errorf("全部直连的入站应能访问：%v", err)
	}

	// 固定分组：保持一条连接，在内核的连接表里看它的链路
	c := inboundClient(t, viaGroup)
	if err := get(c, target); err != nil {
		t.Fatalf("固定分组的入站应能访问：%v", err)
	}
	conn, err := c.Transport.(*http.Transport).DialContext(context.Background(), "tcp", e.env.FakeAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var found bool
	for range 20 {
		req, _ := http.NewRequest(http.MethodGet, e.env.KernelAPI+"/connections", nil)
		req.Header.Set("Authorization", "Bearer "+e.env.KernelSecret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Connections []struct {
				Chains []string `json:"chains"`
			} `json:"connections"`
		}
		json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		for _, x := range body.Connections {
			if slices.Equal(x.Chains, []string{model.Direct, "代理"}) {
				found = true
			}
		}
		if found {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		t.Error("固定分组的入站：连接表里没有经「代理」的连接")
	}

	// 主规则不再拦截本机后，同一个走主规则的入站就能访问：前面失败确实是规则拒绝，不是入站没起来
	e.setRule(t, "10.0.0.0/8", model.Reject)
	if _, err := e.a.Apply(context.Background(), "放行本机", nil); err != nil {
		t.Fatal(err)
	}
	if err := get(inboundClient(t, viaRules), target); err != nil {
		t.Errorf("主规则放行后，走主规则的入站应能访问：%v", err)
	}
}
