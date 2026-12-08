//go:build darwin

// bindprobe 是 M5-I1 实测用的小工具：可选绑定网卡，解析域名后发一次 HTTP GET，打印一行结果。
// 用法：bindprobe [-iface 网卡] [-dns ip:53] [-timeout 5s] <http URL>
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func main() {
	iface := flag.String("iface", "", "绑定的网卡名，空为不绑")
	dns := flag.String("dns", "", "DNS 服务器 ip:53，空为系统默认解析器")
	timeout := flag.Duration("timeout", 5*time.Second, "整体超时")
	flag.Parse()
	if flag.NArg() != 1 {
		fail("args", fmt.Errorf("用法：bindprobe [-iface 网卡] [-dns ip:53] [-timeout 5s] <http URL>"))
	}
	u, err := url.Parse(flag.Arg(0))
	if err != nil || u.Scheme != "http" {
		fail("args", fmt.Errorf("只支持 http 地址：%q", flag.Arg(0)))
	}
	idx := 0
	if *iface != "" {
		ifi, err := net.InterfaceByName(*iface)
		if err != nil {
			fail("args", err)
		}
		idx = ifi.Index
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	host := u.Hostname()
	ips, err := newResolver(idx, *dns).LookupHost(ctx, host)
	if err != nil {
		fail("resolve", err)
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	conn, err := dialer(idx, *timeout).DialContext(ctx, "tcp", net.JoinHostPort(ips[0], port))
	if err != nil {
		fail("dial", err)
	}
	local, remote := conn.LocalAddr().String(), conn.RemoteAddr().String()
	used := false
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			if used {
				return nil, fmt.Errorf("连接只能用一次")
			}
			used = true
			return conn, nil
		},
	}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	resp, err := client.Do(req)
	if err != nil {
		fail("http", err)
	}
	resp.Body.Close()
	fmt.Printf("ok resolved=%s local=%s remote=%s status=%d\n", strings.Join(ips, ","), local, remote, resp.StatusCode)
}

func fail(stage string, err error) {
	fmt.Printf("fail stage=%s err=%v\n", stage, err)
	os.Exit(1)
}
