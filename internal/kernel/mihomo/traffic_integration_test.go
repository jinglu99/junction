//go:build integration

package mihomo

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

// 真实 mihomo v1.19.34：经嵌套分组的连接，chains 是「出口, 内层分组, 外层分组」，累计流量随收发增长。
func TestConnectionTrafficLive(t *testing.T) {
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

	mixed := freePort(t)
	s := baseSnapshot(t, mixed)
	s.Groups = []model.Group{
		{ID: "outer", Name: "外层", Type: model.GroupSelect, Members: []string{"inner"}},
		{ID: "inner", Name: "内层", Type: model.GroupSelect, Members: []string{"DIRECT"}},
	}
	s.Rules = []model.Rule{
		{ID: "m", Order: 1, Type: model.RuleMatch, Target: "outer", Enabled: true},
	}
	k := startKernel(t, s)
	a := &Adapter{Client: k.client}

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", mixed))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	target := echo.Addr().String()
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	br := bufio.NewReader(conn)
	if resp, err := http.ReadResponse(br, nil); err != nil || resp.StatusCode != 200 {
		t.Fatalf("CONNECT 失败：%v %v", resp, err)
	}
	payload := make([]byte, 64<<10)
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(br, payload); err != nil {
		t.Fatal(err)
	}

	var got kernel.ConnTraffic
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		conns, err := a.ConnectionTraffic(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range conns {
			if reflect.DeepEqual(c.Chains, []string{"DIRECT", "内层", "外层"}) {
				got = c
			}
		}
		if got.Upload >= int64(len(payload)) && got.Download >= int64(len(payload)) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got.ID == "" || got.Upload < int64(len(payload)) || got.Download < int64(len(payload)) {
		t.Fatalf("经嵌套分组的连接 = %+v，期望 chains 为 [DIRECT 内层 外层] 且收发各不少于 %d 字节", got, len(payload))
	}
	t.Logf("嵌套分组连接：%+v", got)
}
