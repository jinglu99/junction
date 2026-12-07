// Package inbound 生成入站的密钥、分享链接和导出用的“家里”节点（决策 D51、D53）；与内核无关，按各协议通行的格式。
package inbound

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/jinglu99/junction/internal/model"
)

// DefaultCipher 是新建 Shadowsocks 入站的默认加密方式。
const DefaultCipher = "2022-blake3-aes-128-gcm"

// HostSetting 是入站对外地址（公网 IP 或域名）在 settings 表里的键。
const HostSetting = "inbound_host"

// NewSSKey 按加密方式生成随机密钥（base64）；128 位以上。
func NewSSKey(cipher string) (string, error) {
	size, ok := model.SSCiphers[cipher]
	if !ok {
		return "", fmt.Errorf("加密方式「%s」不支持", cipher)
	}
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("生成密钥：%w", err)
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// cleanHost 检查对外地址只是 IP 或域名，去掉 IPv6 的方括号。
func cleanHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", fmt.Errorf("还没有设置对外地址")
	}
	if strings.ContainsAny(host, "/?#@ ") || strings.Contains(host, "://") {
		return "", fmt.Errorf("对外地址「%s」只能是 IP 或域名，不要带协议、端口或路径", host)
	}
	return strings.Trim(host, "[]"), nil
}

// ShareLink 生成客户端扫码 / 导入用的链接；host 是外部设备连回来用的公网 IP 或域名。
func ShareLink(x model.Inbound, host string) (string, error) {
	h, err := cleanHost(host)
	if err != nil {
		return "", err
	}
	addr := net.JoinHostPort(h, strconv.Itoa(x.Port))
	switch x.Type {
	case model.InboundShadowsocks:
		// SIP002：userinfo 为 base64url(method:password)
		user := base64.RawURLEncoding.EncodeToString([]byte(x.Cipher + ":" + x.Password))
		return "ss://" + user + "@" + addr + "#" + url.PathEscape(x.Name), nil
	}
	return "", fmt.Errorf("协议「%s」不支持分享链接", x.Type)
}

// NodeName 是导出配置里代表这个入站的节点名称。
func NodeName(x model.Inbound) string { return "家里（" + x.Name + "）" }

// ClientProxy 生成导出给客户端的“家里”节点（mihomo proxies 的写法），客户端经它连回这个入站。
func ClientProxy(x model.Inbound, host string) (map[string]any, error) {
	h, err := cleanHost(host)
	if err != nil {
		return nil, err
	}
	switch x.Type {
	case model.InboundShadowsocks:
		return map[string]any{
			"name": NodeName(x), "type": "ss", "server": h, "port": x.Port,
			"cipher": x.Cipher, "password": x.Password, "udp": x.UDP,
		}, nil
	}
	return nil, fmt.Errorf("协议「%s」不支持导出", x.Type)
}
