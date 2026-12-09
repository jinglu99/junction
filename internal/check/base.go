package check

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"

	"github.com/jinglu99/junction/internal/model"
)

var (
	logLevels = []string{"debug", "info", "warning", "error", "silent"}
	dnsModes  = []string{"fake-ip", "redir-host"}
	tunStacks = []string{"system", "gvisor", "mixed"}
)

// baseFindings 检查通用设置里内核不一定能定位到的错误。
func baseFindings(s model.Snapshot) []finding {
	b := s.BaseSettings
	var out []finding
	add := func(code, msg string) {
		out = append(out, finding{key: "base|" + code, err: model.ValidationError{Entity: model.ValidateBase, Message: msg}})
	}
	if b.MixedPort < 1 || b.MixedPort > 65535 {
		add("mixed-port", fmt.Sprintf("代理端口 %d 不合法，应在 1–65535 之间", b.MixedPort))
	}
	if !slices.Contains(logLevels, b.LogLevel) {
		add("log-level", fmt.Sprintf("日志级别「%s」不支持", b.LogLevel))
	}

	d := b.DNS
	if !slices.Contains(dnsModes, d.Mode) {
		add("dns-mode", fmt.Sprintf("DNS 模式「%s」不支持，只能是 fake-ip 或 redir-host", d.Mode))
	}
	if host, port, err := net.SplitHostPort(d.Listen); err != nil || net.ParseIP(host) == nil {
		add("dns-listen", fmt.Sprintf("DNS 监听地址「%s」应为 IP:端口，例如 0.0.0.0:53", d.Listen))
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		add("dns-listen", fmt.Sprintf("DNS 监听地址「%s」的端口不合法", d.Listen))
	}
	if d.Mode == "fake-ip" {
		if _, err := netip.ParsePrefix(d.FakeIPRange); err != nil {
			add("fake-ip-range", fmt.Sprintf("fake-ip 网段「%s」不是合法的 CIDR", d.FakeIPRange))
		}
	}
	if len(d.Nameservers) == 0 {
		add("nameservers", "至少需要一个 DNS 上游")
	}
	for _, ns := range d.BootstrapNameservers {
		// system 是内核按系统设置取 DNS（决策 D56）
		if ns != "system" && net.ParseIP(ns) == nil {
			add("bootstrap|"+ns, fmt.Sprintf("引导 DNS「%s」必须是 IP 地址或 system（用来解析 DoH 服务器和代理节点的域名）", ns))
		}
	}
	ruleSets := map[string]model.RuleSetBehavior{}
	for _, r := range s.RuleSets {
		ruleSets[r.Name] = r.Behavior
	}
	for _, name := range d.Domestic.RuleSets {
		switch b, ok := ruleSets[name]; {
		case !ok:
			add("domestic|"+name, fmt.Sprintf("国内域名判定引用的规则集「%s」不存在", name))
		case b == model.BehaviorIPCIDR:
			add("domestic-ipcidr|"+name, fmt.Sprintf("国内域名判定只能引用域名类规则集，「%s」是 ipcidr", name))
		}
	}

	if !slices.Contains(tunStacks, b.TUN.Stack) {
		add("tun-stack", fmt.Sprintf("TUN 协议栈「%s」不支持，只能是 system、gvisor 或 mixed", b.TUN.Stack))
	}
	for _, u := range b.TUN.ExcludeUID {
		if u < 0 {
			add("exclude-uid", fmt.Sprintf("排除的 uid %d 不合法", u))
		}
	}
	return out
}
