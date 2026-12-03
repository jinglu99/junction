package mihomo

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/dlclark/regexp2"
	"github.com/metacubex/mihomo/adapter"
	C "github.com/metacubex/mihomo/constant"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/subscription"
)

var errNotFound = errors.New("内核里没有找到")

type proxyInfo struct {
	Name string   `json:"name"`
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

// Proxy 查询内核里的代理或分组（GET /proxies/{name}）；不存在时返回 errNotFound。
func (c *Client) Proxy(ctx context.Context, name string) (proxyInfo, error) {
	var p proxyInfo
	b, err := c.do(ctx, "GET", "/proxies/"+url.PathEscape(name), nil)
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(b, &p)
}

// GroupDialer 经分组当前选中的节点拨号：分组已在内核里运行时按内核的实际选择逐层找到节点；
// 还没生效（新建或改名后未应用）时按配置选第一个可用出口。节点配置从订阅缓存里读，用 mihomo 的出站代码拨号。
func (a *Adapter) GroupDialer(ctx context.Context, s model.Snapshot, groupID string) (kernel.Dial, string, error) {
	name := model.GroupName(s, groupID)
	chain := []string{name}
	leaf, err := a.runningLeaf(ctx, &chain)
	if errors.Is(err, errNotFound) {
		chain = []string{name}
		leaf, err = a.staticLeaf(s, groupID, &chain, 0)
	}
	if err != nil {
		return nil, "", fmt.Errorf("找不到分组「%s」当前的出口：%w", name, err)
	}
	desc := strings.Join(chain, " → ")
	switch leaf {
	case model.Direct:
		return nil, desc, nil
	case model.Reject, "REJECT-DROP", "PASS":
		return nil, desc, fmt.Errorf("分组「%s」当前走的是 %s（%s），无法经它拉取", name, leaf, desc)
	}
	p, err := a.nodeProxy(s, leaf)
	if err != nil {
		return nil, desc, err
	}
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		md, err := metadata(addr)
		if err != nil {
			return nil, err
		}
		return p.DialContext(ctx, md)
	}, desc, nil
}

func (a *Adapter) runningLeaf(ctx context.Context, chain *[]string) (string, error) {
	name := (*chain)[0]
	for range 10 {
		p, err := a.Client.Proxy(ctx, name)
		if err != nil {
			return "", err
		}
		if len(p.All) == 0 {
			return name, nil
		}
		name = cmp.Or(p.Now, p.All[0])
		*chain = append(*chain, name)
	}
	return "", errors.New("分组嵌套超过 10 层")
}

// staticLeaf 按配置顺序（先成员、后订阅节点）找第一个能用的出口；跳过 REJECT。
func (a *Adapter) staticLeaf(s model.Snapshot, groupID string, chain *[]string, depth int) (string, error) {
	if depth > 10 {
		return "", errors.New("分组嵌套超过 10 层")
	}
	var g *model.Group
	for i := range s.Groups {
		if s.Groups[i].ID == groupID {
			g = &s.Groups[i]
		}
	}
	if g == nil {
		return "", errors.New("分组不存在")
	}
	for _, m := range g.Members {
		if m == model.Direct {
			*chain = append(*chain, m)
			return m, nil
		}
		if model.IsBuiltin(m) {
			continue
		}
		n := len(*chain)
		*chain = append(*chain, model.GroupName(s, m))
		if leaf, err := a.staticLeaf(s, m, chain, depth+1); err == nil {
			return leaf, nil
		}
		*chain = (*chain)[:n]
	}
	for _, id := range g.Providers {
		for _, sub := range s.Subscriptions {
			if sub.ID != id || !sub.Enabled {
				continue
			}
			b, err := os.ReadFile(a.SubscriptionCache(id))
			if err != nil {
				continue
			}
			p, err := subscription.Parse(b, sub.Filter)
			if err != nil {
				continue
			}
			for _, node := range p.Filtered {
				if matchAny(g.Filter, node.Name, true) && !matchAny(g.ExcludeFilter, node.Name, false) {
					*chain = append(*chain, node.Name)
					return node.Name, nil
				}
			}
		}
	}
	return "", fmt.Errorf("分组「%s」里没有可用的节点", g.Name)
}

var _ kernel.NodeDialer = (*Adapter)(nil)

// NodeDialers 返回订阅里每个节点（应用 filter 后的）的拨号函数，用于出口地区探测：节点配置从订阅缓存读出，
// 用 mihomo 的出站代码拨号，不经过内核。还没应用过的订阅没有缓存。
func (a *Adapter) NodeDialers(_ context.Context, s model.Snapshot, subID string) (map[string]kernel.Dial, error) {
	i := slices.IndexFunc(s.Subscriptions, func(x model.Subscription) bool { return x.ID == subID })
	if i < 0 {
		return nil, errors.New("订阅不存在（可能已在其他页面删除），请刷新")
	}
	sub := s.Subscriptions[i]
	b, err := os.ReadFile(a.SubscriptionCache(subID))
	if err != nil {
		return nil, fmt.Errorf("订阅「%s」还没有节点缓存：应用一次之后才能探测", sub.Name)
	}
	parsed, err := subscription.Parse(b, sub.Filter)
	if err != nil {
		return nil, fmt.Errorf("读取订阅「%s」的节点失败：%w", sub.Name, err)
	}
	proxies, _ := subscription.Proxies(b)
	out := make(map[string]kernel.Dial, len(parsed.Filtered))
	for _, n := range parsed.Filtered {
		var m map[string]any
		for _, x := range proxies {
			if name, _ := x["name"].(string); name == n.Name {
				m = x
				break
			}
		}
		node, err := adapter.ParseProxy(m)
		if err != nil {
			return nil, fmt.Errorf("节点「%s」的配置无法解析：%w", n.Name, err)
		}
		out[n.Name] = func(ctx context.Context, _, addr string) (net.Conn, error) {
			md, err := metadata(addr)
			if err != nil {
				return nil, err
			}
			return node.DialContext(ctx, md)
		}
	}
	return out, nil
}

// matchAny 按 mihomo 的分组 filter 语义：反引号分隔多条正则，命中任一条即算；pattern 为空时返回 empty。
func matchAny(pattern, name string, empty bool) bool {
	if pattern == "" {
		return empty
	}
	for _, f := range strings.Split(pattern, "`") {
		if r, err := regexp2.Compile(f, regexp2.None); err == nil {
			if ok, _ := r.MatchString(name); ok {
				return true
			}
		}
	}
	return false
}

// nodeProxy 在启用的订阅缓存里按名称找到节点配置，解析成 mihomo 的出站代理。
func (a *Adapter) nodeProxy(s model.Snapshot, name string) (C.Proxy, error) {
	for _, sub := range s.Subscriptions {
		if !sub.Enabled {
			continue
		}
		b, err := os.ReadFile(a.SubscriptionCache(sub.ID))
		if err != nil {
			continue
		}
		proxies, err := subscription.Proxies(b)
		if err != nil {
			continue
		}
		for _, m := range proxies {
			if n, _ := m["name"].(string); n == name {
				p, err := adapter.ParseProxy(m)
				if err != nil {
					return nil, fmt.Errorf("节点「%s」的配置无法解析：%w", name, err)
				}
				return p, nil
			}
		}
	}
	return nil, fmt.Errorf("订阅缓存里找不到节点「%s」的配置", name)
}

func metadata(addr string) (*C.Metadata, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("端口不合法：%s", port)
	}
	md := &C.Metadata{NetWork: C.TCP, Host: host, DstPort: uint16(n)}
	if ip, err := netip.ParseAddr(host); err == nil {
		md.Host, md.DstIP = "", ip
	}
	return md, nil
}
