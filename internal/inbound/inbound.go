// Package inbound 生成入站的密钥和分享链接（决策 D51）；与内核无关，按各协议通行的链接格式。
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

// ShareLink 生成客户端扫码 / 导入用的链接；host 是外部设备连回来用的公网 IP 或域名。
func ShareLink(x model.Inbound, host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", fmt.Errorf("还没有设置对外地址")
	}
	if strings.ContainsAny(host, "/?#@ ") || strings.Contains(host, "://") {
		return "", fmt.Errorf("对外地址「%s」只能是 IP 或域名，不要带协议、端口或路径", host)
	}
	addr := net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(x.Port))
	switch x.Type {
	case model.InboundShadowsocks:
		// SIP002：userinfo 为 base64url(method:password)
		user := base64.RawURLEncoding.EncodeToString([]byte(x.Cipher + ":" + x.Password))
		return "ss://" + user + "@" + addr + "#" + url.PathEscape(x.Name), nil
	}
	return "", fmt.Errorf("协议「%s」不支持分享链接", x.Type)
}
