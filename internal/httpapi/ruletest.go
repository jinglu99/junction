package httpapi

import (
	"context"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

// 域名：点分的若干段，每段以字母、数字或下划线开头和结尾、中间可以有连字符、不超过 63 个字符；结尾可以带一个点。
var hostname = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?(?:\.[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?)*\.?$`)

type ruleTestReq struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type matchedRule struct {
	ID     string `json:"id"`
	Order  int    `json:"order"` // 在页面规则列表里的序号（与“#”一列一致）
	Type   string `json:"type"`
	Value  string `json:"value"`
	Target string `json:"target"` // 分组名称或 DIRECT / REJECT
}

// ruleTestResp 是命中测试的结果；Matched 是它对应已应用配置里的哪条规则（按顺序的第一条），对不上或没有经过规则时为空。
type ruleTestResp struct {
	kernel.RuleMatch
	Matched *matchedRule `json:"matched"`
}

// ruleTarget 校验并整理要测试的地址；端口不填按 443。
func ruleTarget(host string, port int) (string, int, *apiError) {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	switch {
	case host == "":
		return "", 0, &apiError{Code: "invalid", Message: "请输入要测试的域名或 IP"}
	case net.ParseIP(host) == nil && (!hostname.MatchString(host) || len(host) > 253):
		return "", 0, &apiError{Code: "invalid", Message: "只填域名或 IP，不要带 http:// 和路径，例如 api.anthropic.com"}
	}
	if port == 0 {
		port = 443
	}
	if port < 1 || port > 65535 {
		return "", 0, &apiError{Code: "invalid", Message: "端口应在 1–65535 之间"}
	}
	return host, port, nil
}

// testRule 规则命中测试：经内核的代理端口对目标发起一次连接，读出内核给它匹配的规则和出口。
// 测的是内核当前运行的配置，不是草稿。
func (s *Server) testRule(w http.ResponseWriter, r *http.Request) {
	var body ruleTestReq
	if !decode(w, r, &body) {
		return
	}
	host, port, e := ruleTarget(body.Host, body.Port)
	if e != nil {
		writeError(w, http.StatusUnprocessableEntity, e.Code, e.Message, nil)
		return
	}
	m, ok := s.Applier.Kernel.(kernel.Matcher)
	if !ok || s.MixedPort == nil {
		writeError(w, http.StatusUnprocessableEntity, "unsupported", "当前内核不支持规则命中测试", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	// 用内核实际监听的端口（原始覆盖可以改 mixed-port）
	proxyPort, err := s.MixedPort(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, "kernel_unreachable", "读不到内核的代理端口："+err.Error(), nil)
		return
	}
	if proxyPort < 1 || proxyPort > 65535 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "内核没有开启代理端口（mixed-port），无法发起测试连接", nil)
		return
	}
	match, err := m.RuleMatch(ctx, net.JoinHostPort(host, strconv.Itoa(port)), proxyPort, s.Dialer.DialContext)
	if err != nil {
		writeError(w, http.StatusBadGateway, "kernel_unreachable", err.Error(), nil)
		return
	}
	resp := ruleTestResp{RuleMatch: match}
	if applied, _, has, err := s.appliedSnapshot(r.Context()); err == nil && has {
		for i, rule := range applied.Rules {
			if rule.Enabled && m.MatchesRule(match, rule) {
				resp.Matched = &matchedRule{ID: rule.ID, Order: i + 1, Type: string(rule.Type), Value: rule.Value, Target: model.GroupName(applied, rule.Target)}
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
