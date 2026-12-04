// Package mask 是订阅地址、token、secret 的统一打码函数；日志、API、历史、差异、预览都经它输出。
package mask

import (
	"net/url"
	"strings"
)

const Hidden = "******"

// URL 只保留协议、域名和最后 4 位，例如 https://example.com/****ab12。
// 地址剩余部分太短时不显示末尾，避免整段露出。
func URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if len(raw) > 8 {
			return "****" + raw[len(raw)-4:]
		}
		return "****"
	}
	prefix := u.Scheme + "://" + u.Host
	rest := strings.TrimPrefix(raw, prefix)
	if len(rest) <= 8 {
		return prefix + "/****"
	}
	return prefix + "/****" + rest[len(rest)-4:]
}

// Secret 不显示任何内容。
func Secret(string) string { return Hidden }

// Token 只保留开头 4 位和末尾 4 位（如 abcd…wxyz）；太短时整段隐藏。
func Token(raw string) string {
	if len(raw) < 12 {
		return "****"
	}
	return raw[:4] + "…" + raw[len(raw)-4:]
}
