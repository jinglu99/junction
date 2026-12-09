// Package inline 处理手动规则集：与内核无关的逐行写法（docs/design/rules.md「规则集」），校验、计数和各内核的翻译。
package inline

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dlclark/regexp2"

	"github.com/jinglu99/junction/internal/model"
)

// MaxEntries 以上建议改用远程规则集（只提示，不拒绝）。
const MaxEntries = 5000

var ClassicalTypes = []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "DOMAIN-REGEX", "IP-CIDR", "IP-CIDR6", "SRC-IP-CIDR", "DST-PORT", "PROCESS-NAME"}

var domainRe = regexp.MustCompile(`^(?i)[a-z0-9_]([a-z0-9_-]*[a-z0-9])?(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9])?)*$`)

type Issue struct {
	Line    int // 1 起；0 表示整体问题
	Message string
}

type line struct {
	no   int
	text string
}

// lines 去掉空行和 # 注释，保留原始行号。
func lines(entries []string) []line {
	var out []line
	for i, e := range entries {
		t := strings.TrimSpace(e)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, line{i + 1, t})
	}
	return out
}

// Count 是有效条目数。
func Count(entries []string) int { return len(lines(entries)) }

func checkCIDR(v string) string {
	if strings.Contains(v, "/") {
		if _, err := netip.ParsePrefix(v); err != nil {
			return fmt.Sprintf("「%s」不是合法的网段", v)
		}
		return ""
	}
	if _, err := netip.ParseAddr(v); err != nil {
		return fmt.Sprintf("「%s」不是合法的 IP 或网段", v)
	}
	return ""
}

// Validate 逐行检查；mihomo 遇到非法条目只记警告并跳过（-t 也能通过），所以必须在保存时拦住。
func Validate(behavior model.RuleSetBehavior, entries []string) []Issue {
	items := lines(entries)
	if len(items) == 0 {
		return []Issue{{0, "至少需要一条有效条目"}}
	}
	var out []Issue
	add := func(l line, format string, args ...any) {
		out = append(out, Issue{l.no, fmt.Sprintf("第 %d 行：", l.no) + fmt.Sprintf(format, args...)})
	}
	for _, l := range items {
		switch behavior {
		case model.BehaviorDomain:
			if !domainRe.MatchString(strings.TrimPrefix(l.text, "+.")) {
				add(l, "「%s」不是合法的域名，写法为 example.com 或 +.example.com", l.text)
			}
		case model.BehaviorIPCIDR:
			if msg := checkCIDR(l.text); msg != "" {
				add(l, "%s", msg)
			}
		default:
			parts := strings.Split(l.text, ",")
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			typ := parts[0]
			if !slices.Contains(ClassicalTypes, typ) {
				add(l, "不支持的类型「%s」，可用：%s", typ, strings.Join(ClassicalTypes, " / "))
				continue
			}
			if len(parts) < 2 || parts[1] == "" {
				add(l, "「%s」缺少值", l.text)
				continue
			}
			v := parts[1]
			switch typ {
			case "IP-CIDR", "IP-CIDR6", "SRC-IP-CIDR":
				if msg := checkCIDR(v); msg != "" {
					add(l, "%s", msg)
				}
			case "DST-PORT":
				if !validPort(v) {
					add(l, "「%s」不是合法的端口或端口范围", v)
				}
			case "DOMAIN-REGEX":
				if _, err := regexp2.Compile(v, regexp2.None); err != nil {
					add(l, "「%s」不是合法的正则：%v", v, err)
				}
			}
			if len(parts) > 2 && !(len(parts) == 3 && parts[2] == "no-resolve") {
				add(l, "未知选项「%s」，只支持 no-resolve", strings.Join(parts[2:], ","))
			}
		}
	}
	return out
}

func validPort(v string) bool {
	lo, hi, isRange := strings.Cut(v, "-")
	a, err := strconv.Atoi(lo)
	if err != nil || a < 0 || a > 65535 {
		return false
	}
	if !isRange {
		return true
	}
	b, err := strconv.Atoi(hi)
	return err == nil && b >= a && b <= 65535
}

// MihomoPayload 是渲染给 mihomo 的 payload：条目原样写入，ipcidr 的单个 IP 补齐前缀长度。
func MihomoPayload(behavior model.RuleSetBehavior, entries []string) []string {
	var out []string
	for _, l := range lines(entries) {
		t := l.text
		if behavior == model.BehaviorIPCIDR && !strings.Contains(t, "/") {
			if ip, err := netip.ParseAddr(t); err == nil {
				t = netip.PrefixFrom(ip, ip.BitLen()).String()
			}
		}
		out = append(out, t)
	}
	return out
}
