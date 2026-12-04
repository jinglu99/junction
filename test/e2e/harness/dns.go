package harness

import (
	"encoding/binary"
	"net"
)

// dnsResponder 是最小的 DNS 应答器：只监听 UDP，A 查询一律回答 127.0.0.1，其他类型给空应答。
// 设置页的 DNS 查询用例把它配成内核的上游，验证查询确实经内核发出、结果原样显示。
type dnsResponder struct {
	pc net.PacketConn
}

func startDNS() (*dnsResponder, error) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	d := &dnsResponder{pc: pc}
	go d.serve()
	return d, nil
}

func (d *dnsResponder) addr() string { return d.pc.LocalAddr().String() }

func (d *dnsResponder) serve() {
	buf := make([]byte, 1500)
	for {
		n, peer, err := d.pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if resp := dnsReply(buf[:n]); resp != nil {
			d.pc.WriteTo(resp, peer)
		}
	}
}

// dnsReply 按查询报文生成应答：原样带回问题，A 查询（type 1）追加一条指向 127.0.0.1 的记录。
// 报文是 12 字节报头 + 问题（名字 + QTYPE + QCLASS）+ 其他记录；只处理第一个问题，忽略附加记录。
func dnsReply(q []byte) []byte {
	end, ok := questionEnd(q)
	if !ok || binary.BigEndian.Uint16(q[4:6]) != 1 {
		return nil
	}
	resp := make([]byte, 0, end+16)
	resp = append(resp, q[:2]...)
	resp = append(resp, 0x80|q[2]&0x01, 0x80)   // 应答、保留 RD、递归可用；状态码 0
	resp = append(resp, 0, 1, 0, 0, 0, 0, 0, 0) // 问题 1 个，其余计数 0
	resp = append(resp, q[12:end]...)
	if q[end-4] != 0 || q[end-3] != 1 {
		return resp
	}
	binary.BigEndian.PutUint16(resp[6:8], 1) // 回答 1 条
	resp = append(resp, q[12:end-4]...)      // 名字
	resp = append(resp, 0, 1, 0, 1)          // 类型 A、类 IN
	resp = append(resp, 0, 0, 0, 60)         // TTL 60 秒
	resp = append(resp, 0, 4, 127, 0, 0, 1)  // 长度 4、127.0.0.1
	return resp
}

// questionEnd 返回第一个问题结束后的偏移：沿名字的标签走到根标签，再加 QTYPE 和 QCLASS。
func questionEnd(q []byte) (int, bool) {
	off := 12
	for off < len(q) {
		n := int(q[off])
		if n == 0 {
			off += 1 + 4
			return off, off <= len(q)
		}
		if n&0xc0 != 0 { // 压缩指针不会出现在问题里，出现说明报文不对
			break
		}
		off += n + 1
	}
	return 0, false
}
