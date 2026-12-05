package check

import (
	"encoding/base64"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/jinglu99/junction/internal/model"
)

// inboundFindings 检查入站（决策 D51）。端口只和快照里的端口比；管理端口、订阅端口、内核 API 端口由保存接口另外检查。
func inboundFindings(s model.Snapshot) []finding {
	groups := map[string]bool{}
	for _, g := range s.Groups {
		groups[g.ID] = true
	}
	names := map[string]int{}
	for _, x := range s.Inbounds {
		names[x.Name]++
	}
	used := map[int]string{s.BaseSettings.MixedPort: "代理端口"}
	if _, p, err := net.SplitHostPort(s.BaseSettings.DNS.Listen); err == nil {
		if n, err := strconv.Atoi(p); err == nil {
			used[n] = "DNS 监听端口"
		}
	}

	var out []finding
	for _, x := range s.Inbounds {
		add := func(code, msg string) {
			out = append(out, finding{key: "inbound|" + x.ID + "|" + code,
				err: model.ValidationError{Entity: model.ValidateInbound, ID: x.ID, Message: fmt.Sprintf("入站「%s」：%s", x.Name, msg)}})
		}
		switch {
		case strings.TrimSpace(x.Name) == "":
			add("name-empty", "名称不能为空")
		case names[x.Name] > 1:
			add("name-dup", "名称重复")
		}
		if x.Type != model.InboundShadowsocks {
			add("type|"+string(x.Type), fmt.Sprintf("协议「%s」不支持", x.Type))
		}
		if x.Port < 1 || x.Port > 65535 {
			add("port", fmt.Sprintf("端口 %d 不合法，应在 1–65535 之间", x.Port))
		} else if x.Enabled {
			if who, ok := used[x.Port]; ok {
				if who[0] < 0x80 {
					who = " " + who // 中文与英文之间留空格
				}
				add("port-used|"+strconv.Itoa(x.Port), fmt.Sprintf("端口 %d 已被%s占用", x.Port, who))
			} else {
				used[x.Port] = fmt.Sprintf("入站「%s」", x.Name)
			}
		}
		switch {
		case x.Exit == "" || x.Exit == model.Direct:
		case x.Exit == model.Reject:
			add("exit-reject", "出口不能是 REJECT")
		case !groups[x.Exit]:
			add("exit|"+x.Exit, "出口分组不存在")
		}
		if x.Type == model.InboundShadowsocks {
			size, ok := model.SSCiphers[x.Cipher]
			if !ok {
				add("cipher|"+x.Cipher, fmt.Sprintf("加密方式「%s」不支持", x.Cipher))
			} else if key, err := base64.StdEncoding.DecodeString(x.Password); err != nil || len(key) != size {
				add("password", fmt.Sprintf("密钥应为 %d 字节的 base64，请重新生成", size))
			}
		}
	}
	return out
}
