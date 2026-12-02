package mihomo

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

var _ kernel.Matcher = (*Adapter)(nil)

// 命中测试里的几个等待时长（测试里会调短）。
var (
	matchTimeout = 15 * time.Second       // 等内核完成这次连接的最长时间
	logSettle    = 300 * time.Millisecond // 日志到了之后，给连接表留的时间（连接表里的出口链路是完整的）
	closedGrace  = 2 * time.Second        // 连接被内核关闭后又没有日志时，再等多久
)

// RuleMatch 经内核的代理端口对 target 发起 CONNECT，结果从两个地方读，谁先拿到用谁：
//   - 连接表（/connections）：连接建立后内核会登记它，带命中的规则和完整的出口链路。被规则拒绝的连接
//     也登记，但一瞬就没了（出口是 REJECT）；出口拨号失败的连接不登记（mihomo v1.19.34 实测）。
//   - 内核日志：每条连接匹配后都有一行 info（建立、被拒绝）或 warning（拨号失败）日志，带命中的规则。
//     日志级别高于 warning 时失败的不记录，高于 info 时全都没有。
//
// 用本地端口在连接表里认出这条连接，用来源地址在日志里认出它。
func (a *Adapter) RuleMatch(ctx context.Context, target string, proxyPort int, dial kernel.Dial) (kernel.RuleMatch, error) {
	logs, stop, err := a.Client.Logs(ctx, "info")
	if err != nil {
		return kernel.RuleMatch{}, err
	}
	defer stop()

	conn, err := dial(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(proxyPort)))
	if err != nil {
		return kernel.RuleMatch{}, fmt.Errorf("连接内核的代理端口失败：%w", err)
	}
	defer conn.Close()
	local := conn.LocalAddr().String()
	_, srcPort, _ := net.SplitHostPort(local)

	// 内核先回 200 再去连目标；之后什么都不发，等内核关闭这条连接（测试完由 defer 断开）
	resp := make(chan int, 1)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		fmt.Fprint(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
		br := bufio.NewReader(conn)
		r, err := http.ReadResponse(br, nil)
		if err != nil {
			return
		}
		resp <- r.StatusCode
		io.Copy(io.Discard, br)
	}()

	var (
		hit       *kernel.RuleMatch
		logHit    *kernel.RuleMatch
		logAt     time.Time
		closedAt  time.Time
		responded bool
	)
	fromConnection := func(c Connection) *kernel.RuleMatch {
		return &kernel.RuleMatch{State: kernel.MatchConnected, Rule: c.Rule, Payload: c.RulePayload, Chains: c.Chains}
	}
	deadline := time.Now().Add(matchTimeout)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
loop:
	for hit == nil {
		select {
		case line, ok := <-logs:
			if !ok {
				logs = nil
			} else if m, ok := parseMatchLog(line, local); ok && logHit == nil {
				logHit, logAt = &m, time.Now()
			}
		case code, ok := <-resp:
			resp = nil
			if !ok || code != http.StatusOK {
				return kernel.RuleMatch{}, fmt.Errorf("内核的代理端口没有接受这次连接（HTTP %d）", code)
			}
			responded = true
		case <-closed:
			closed = nil
			closedAt = time.Now()
		case <-tick.C: // 定时醒来看一眼连接表和各个时限
		case <-ctx.Done():
			return kernel.RuleMatch{}, fmt.Errorf("测试超时：%w", ctx.Err())
		}
		switch {
		case time.Now().After(deadline) || !closedAt.IsZero() && time.Since(closedAt) > closedGrace:
			break loop
		case closedAt.IsZero() && logHit == nil:
			// 连接还在、日志还没来：到连接表里找（内核登记连接略晚于回 200）
			if c, ok := a.findConnection(ctx, srcPort); ok {
				hit = fromConnection(c)
			}
		case logHit != nil && time.Since(logAt) >= logSettle:
			// 日志里有了，稍等让连接表补上完整的出口链路；连接已经被内核关闭（被拒绝、拨号失败）时只能用日志
			hit = logHit
			if closedAt.IsZero() {
				if c, ok := a.findConnection(ctx, srcPort); ok {
					hit = fromConnection(c)
				}
			}
		}
	}
	if hit == nil {
		if !responded {
			return kernel.RuleMatch{}, fmt.Errorf("内核在 %s 内没有完成这次连接", matchTimeout)
		}
		return kernel.RuleMatch{State: kernel.MatchFailed, Chains: []string{},
			Error: "连接被内核关闭，没有拿到命中的规则：内核日志级别高于 warning 时，被拒绝或连接失败的请求不留记录"}, nil
	}
	if hit.Chains == nil {
		hit.Chains = []string{}
	}
	// 出口是 REJECT 的连接在连接表和日志里都和“连接建立”一样（内核随后马上关掉它），按实际含义归为被拒绝
	if hit.State == kernel.MatchConnected && len(hit.Chains) > 0 && strings.HasPrefix(hit.Chains[0], "REJECT") {
		hit.State = kernel.MatchRejected
	}
	return *hit, nil
}

// findConnection 在连接表里按来源端口找这条连接。
func (a *Adapter) findConnection(ctx context.Context, srcPort string) (Connection, bool) {
	conns, err := a.Client.Connections(ctx)
	if err != nil {
		return Connection{}, false
	}
	for _, c := range conns {
		if c.Metadata.SourcePort == srcPort {
			return c, true
		}
	}
	return Connection{}, false
}

// kernelRuleTypes 是页面上的规则类型在内核里的名称（连接表和日志里给的就是它）。内核不分 IPv4 和 IPv6 网段。
var kernelRuleTypes = map[model.RuleType][]string{
	model.RuleDomain:        {"Domain"},
	model.RuleDomainSuffix:  {"DomainSuffix"},
	model.RuleDomainKeyword: {"DomainKeyword"},
	model.RuleDomainRegex:   {"DomainRegex"},
	model.RuleGeosite:       {"GeoSite"},
	model.RuleIPCIDR:        {"IPCIDR"},
	model.RuleIPCIDR6:       {"IPCIDR"},
	model.RuleGeoIP:         {"GeoIP"},
	model.RuleSrcIPCIDR:     {"SrcIPCIDR"},
	model.RuleDstPort:       {"DstPort"},
	model.RuleProcessName:   {"ProcessName"},
	model.RuleRuleSet:       {"RuleSet"},
	model.RuleMatch:         {"Match"},
}

func (a *Adapter) MatchesRule(m kernel.RuleMatch, r model.Rule) bool {
	names, ok := kernelRuleTypes[r.Type]
	return ok && slices.Contains(names, m.Rule) && (r.Type == model.RuleMatch || r.Value == m.Payload)
}

// parseMatchLog 解析内核为每条 TCP 连接打的日志；不是来自 src 这条连接的日志时 ok 为 false。两种写法：
//
//	[TCP] <来源> --> <目标> match <规则>(<内容>) using <出口>           连接建立（info）
//	[TCP] dial <出口> (match <规则>/<内容>) <来源> --> <目标> error: …  被拒绝或拨号失败（warning）
//
// 没有经过规则时没有 match 部分（如 "<来源> --> <目标> using GLOBAL"）。来源地址后面可能跟一段括号里的进程信息
// （里面有空格），出口名里也可以有空格和括号，所以按来源地址所在的位置来切分。
func parseMatchLog(line, src string) (kernel.RuleMatch, bool) {
	rest, ok := strings.CutPrefix(line, "[TCP] ")
	if !ok {
		return kernel.RuleMatch{}, false
	}
	head, tail, ok := strings.Cut(rest, " --> ")
	if !ok {
		return kernel.RuleMatch{}, false
	}
	k := strings.LastIndex(head, src)
	if k < 0 || (k > 0 && head[k-1] != ' ') {
		return kernel.RuleMatch{}, false
	}
	if after := head[k+len(src):]; after != "" && !(strings.HasPrefix(after, "(") && strings.HasSuffix(after, ")")) {
		return kernel.RuleMatch{}, false
	}
	before := strings.TrimSuffix(head[:k], " ")
	out := kernel.RuleMatch{Chains: []string{}}
	_, tail, _ = strings.Cut(tail, " ") // 去掉目标地址，后面是 match / using / error

	dial, failed := strings.CutPrefix(before, "dial ")
	if !failed {
		out.State = kernel.MatchConnected
		if t, ok := strings.CutPrefix(tail, "match "); ok {
			token, chains, _ := strings.Cut(t, " using ")
			out.Rule, out.Payload, _ = strings.Cut(token, "(")
			out.Payload = strings.TrimSuffix(out.Payload, ")")
			out.Chains = parseChain(chains)
		} else if t, ok := strings.CutPrefix(tail, "using "); ok {
			out.Chains = parseChain(t)
		}
		return out, true
	}

	out.State = kernel.MatchFailed
	out.Error, _ = strings.CutPrefix(tail, "error: ")
	if name, rule, ok := strings.Cut(dial, " (match "); ok && strings.HasSuffix(rule, ")") {
		out.Rule, out.Payload, _ = strings.Cut(strings.TrimSuffix(rule, ")"), "/")
		if strings.HasPrefix(name, "REJECT") {
			out.State = kernel.MatchRejected
		}
	} else if strings.HasPrefix(dial, "REJECT") {
		out.State = kernel.MatchRejected
	}
	return out, true
}

// parseChain 把日志里的出口写法拆成链路：DIRECT → [DIRECT]；代理[香港 01] → [香港 01 代理]（出口在前）。
func parseChain(s string) []string {
	outer, leaf, ok := strings.Cut(s, "[")
	if !ok {
		return []string{s}
	}
	return []string{strings.TrimSuffix(leaf, "]"), outer}
}
