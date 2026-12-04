package harness

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
)

// socksNode 是订阅里的代理节点：最简的 SOCKS5（无认证、只支持 CONNECT），统计经过它的连接数，
// 用来证明流量确实走了订阅里的节点。
type socksNode struct {
	ln   net.Listener
	hits atomic.Int64
	// answer 不为空时，目标是其中某个“主机:端口”的连接不转发，直接用它准备好的 HTTP 应答来回答（模拟探测接口）。
	// 出口地区探测用例靠它让不同节点报出不同的国家。
	answer map[string]string
	// drop 为 true 时收到请求就断开，模拟不通的节点
	drop bool
}

func startSocks() (*socksNode, error) { return startSocksWith(nil, false) }

func startSocksWith(answer map[string]string, drop bool) (*socksNode, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	n := &socksNode{ln: ln, answer: answer, drop: drop}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go n.serve(c)
		}
	}()
	return n, nil
}

func (n *socksNode) port() int { return n.ln.Addr().(*net.TCPAddr).Port }

func (n *socksNode) serve(c net.Conn) {
	defer c.Close()
	buf := make([]byte, 262)
	// 问候：VER NMETHODS METHODS...
	if _, err := io.ReadFull(c, buf[:2]); err != nil || buf[0] != 5 {
		return
	}
	if _, err := io.ReadFull(c, buf[:buf[1]]); err != nil {
		return
	}
	c.Write([]byte{5, 0})
	// 请求：VER CMD RSV ATYP DST.ADDR DST.PORT
	if _, err := io.ReadFull(c, buf[:4]); err != nil || buf[1] != 1 || n.drop {
		return
	}
	var host string
	switch buf[3] {
	case 1:
		io.ReadFull(c, buf[:4])
		host = net.IP(buf[:4]).String()
	case 3:
		io.ReadFull(c, buf[:1])
		l := int(buf[0])
		io.ReadFull(c, buf[:l])
		host = string(buf[:l])
	case 4:
		io.ReadFull(c, buf[:16])
		host = net.IP(buf[:16]).String()
	default:
		return
	}
	io.ReadFull(c, buf[:2])
	port := binary.BigEndian.Uint16(buf[:2])
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))
	if resp, ok := n.answer[target]; ok {
		n.answerProbe(c, resp)
		return
	}
	up, err := net.Dial("tcp", target)
	if err != nil {
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	n.hits.Add(1)
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go io.Copy(up, c)
	io.Copy(c, up)
}

// subscriptionYAML 是假订阅的内容：一个指向本地 SOCKS5 节点的节点。
func (n *socksNode) subscriptionYAML() string {
	return fmt.Sprintf("proxies:\n  - {name: 测试节点 A, type: socks5, server: 127.0.0.1, port: %d}\n", n.port())
}

// answerProbe 把自己当成探测接口：告诉客户端隧道已经建立，读完它的 HTTP 请求后用准备好的应答回答。
func (n *socksNode) answerProbe(c net.Conn, resp string) {
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	br := bufio.NewReader(c)
	if _, err := http.ReadRequest(br); err != nil {
		return
	}
	io.WriteString(c, resp)
}

// regionsYAML 是出口地区探测用例的订阅：三个节点，分别经不同的假节点出站。
func regionsMovedYAML(hk, mystery int) string {
	return fmt.Sprintf("proxies:\n  - {name: 香港 01, type: socks5, server: 127.0.0.1, port: %d}\n  - {name: 神秘 01, type: socks5, server: 127.0.0.1, port: %d}\n", hk, mystery)
}

func regionsYAML(hk, jp, mystery int) string {
	return fmt.Sprintf("proxies:\n  - {name: 香港 01, type: socks5, server: 127.0.0.1, port: %d}\n  - {name: 日本 01, type: socks5, server: 127.0.0.1, port: %d}\n  - {name: 神秘 01, type: socks5, server: 127.0.0.1, port: %d}\n", hk, jp, mystery)
}
