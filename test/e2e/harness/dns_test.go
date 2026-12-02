package harness

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// query 生成一个标准查询：固定 ID、递归期望、1 个问题；extra 是问题之后的其他记录。
func query(name []string, qType uint16, flags byte, extra ...byte) []byte {
	q := []byte{0x12, 0x34, flags, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, label := range name {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0)
	q = binary.BigEndian.AppendUint16(q, qType)
	q = binary.BigEndian.AppendUint16(q, 1)
	return append(q, extra...)
}

var exampleA = query([]string{"example", "com"}, 1, 0x01)

func TestDNSReply(t *testing.T) {
	t.Run("A 查询：带回问题并回答 127.0.0.1", func(t *testing.T) {
		resp := dnsReply(exampleA)
		// 回答记录 = 名字（example.com. 共 13 字节）+ 类型、类、TTL、长度（共 10 字节）+ 4 字节地址
		if want := len(exampleA) + 13 + 14; len(resp) != want {
			t.Fatalf("应答长度 %d，应为 %d", len(resp), want)
		}
		if id := binary.BigEndian.Uint16(resp[0:2]); id != 0x1234 {
			t.Errorf("ID = %#x，应原样带回 0x1234", id)
		}
		if flags := binary.BigEndian.Uint16(resp[2:4]); flags != 0x8180 {
			t.Errorf("标志 = %#04x，应为 0x8180（应答、RD、RA、状态码 0）", flags)
		}
		if qd, an := binary.BigEndian.Uint16(resp[4:6]), binary.BigEndian.Uint16(resp[6:8]); qd != 1 || an != 1 {
			t.Errorf("问题 %d 个、回答 %d 条，应为 1 个、1 条", qd, an)
		}
		if !bytes.Equal(resp[12:len(exampleA)], exampleA[12:]) {
			t.Error("问题没有被原样带回")
		}
		rr := resp[len(exampleA):]
		want := append(query([]string{"example", "com"}, 1, 0)[12:len(exampleA)-4], 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 127, 0, 0, 1)
		if !bytes.Equal(rr, want) {
			t.Errorf("回答记录不对：\n得到 % x\n应为 % x", rr, want)
		}
	})

	t.Run("其他类型给空应答；查询里的 RD 位原样保留", func(t *testing.T) {
		q := query([]string{"example", "com"}, 28, 0x00)
		resp := dnsReply(q)
		if len(resp) != len(q) || binary.BigEndian.Uint16(resp[6:8]) != 0 {
			t.Fatalf("AAAA 查询应为空应答，得到 %d 字节、回答 %d 条", len(resp), binary.BigEndian.Uint16(resp[6:8]))
		}
		if flags := binary.BigEndian.Uint16(resp[2:4]); flags != 0x8080 {
			t.Errorf("标志 = %#04x，查询没有 RD 时应为 0x8080（只有应答和 RA）", flags)
		}
	})

	t.Run("问题后面带附加记录（EDNS）时按名字的长度找问题结尾", func(t *testing.T) {
		opt := []byte{0, 41, 4, 0xD0, 0, 0, 0, 0, 0, 0, 0} // 附加记录：根名 + OPT + UDP 载荷 1232
		withOpt := query([]string{"a"}, 1, 0x01, opt...)
		resp := dnsReply(withOpt)
		if an := binary.BigEndian.Uint16(resp[6:8]); an != 1 {
			t.Fatalf("回答 %d 条，应为 1 条", an)
		}
		// 应答里不带附加记录：问题之后紧跟回答记录，记录的名字是 a.
		if want := len(withOpt) - len(opt) + 3 + 14; len(resp) != want {
			t.Fatalf("应答长度 %d，应为 %d", len(resp), want)
		}
		if rr := resp[len(withOpt)-len(opt):]; rr[0] != 1 || rr[1] != 'a' || rr[2] != 0 {
			t.Errorf("回答记录的名字不对：% x", rr[:3])
		}
	})

	t.Run("报文不对时不回应", func(t *testing.T) {
		if dnsReply(nil) != nil || dnsReply(exampleA[:10]) != nil {
			t.Error("太短的报文应返回 nil")
		}
		zero := bytes.Clone(exampleA)
		zero[5] = 0
		if dnsReply(zero) != nil {
			t.Error("没有问题的报文应返回 nil")
		}
		overrun := bytes.Clone(exampleA)
		overrun[12] = 0x40 // 标签长度超出报文
		if dnsReply(overrun) != nil {
			t.Error("标签长度超出报文时应返回 nil")
		}
	})
}

func TestStartDNS(t *testing.T) {
	d, err := startDNS()
	if err != nil {
		t.Fatal(err)
	}
	defer d.pc.Close()
	c, err := net.Dial("udp", d.addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(query([]string{"x"}, 1, 0x01)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if resp := buf[:n]; !bytes.Equal(resp[len(resp)-4:], []byte{127, 0, 0, 1}) {
		t.Errorf("经 UDP 查询没有得到 127.0.0.1：% x", resp)
	}
}
