// Package mihomo 是 mihomo 内核的适配器。
package mihomo

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/jinglu99/junction/internal/check"
	"github.com/jinglu99/junction/internal/inline"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/mask"
	"github.com/jinglu99/junction/internal/model"
)

const (
	header          = "由 Junction 管理服务生成，请勿手动修改（内核：mihomo）"
	clientDNSListen = "127.0.0.1:1053"
	defaultTest     = "https://www.gstatic.com/generate_204"
	defaultTestIv   = 300
	defaultTol      = 50
)

// 客户端导出时不合并的控制与监听顶层键（避免覆盖客户端自身的控制端口或把局域网暴露出去）。
var clientDropKeys = []string{
	"external-controller", "external-controller-tls", "external-controller-unix", "external-controller-pipe",
	"external-ui", "external-ui-url", "external-ui-name",
	"secret", "bind-address", "allow-lan",
}

// Render 把快照渲染为 mihomo 配置。只渲染启用的订阅和规则；分组、规则引用的 ID 换成名称。
// opt.Client 非空时渲染为外部设备直接导入的客户端配置。
func Render(s model.Snapshot, opt kernel.RenderOptions) (kernel.RenderResult, error) {
	s = model.Normalize(s)
	b := &builder{s: s, opt: opt}
	root := b.base()

	subs := slices.DeleteFunc(slices.Clone(s.Subscriptions), func(x model.Subscription) bool { return !x.Enabled })
	if home := b.home(); home != nil {
		add(root, "proxies", b.payload([]map[string]any{home}))
	}
	if len(subs) > 0 && !b.homeOnly() {
		add(root, "proxy-providers", b.providers(subs))
	}
	b.collapse(subs)
	if len(s.Groups) > len(b.collapsed) {
		add(root, "proxy-groups", b.groups(subs))
	}
	if rp := b.ruleProviders(); len(rp.Content) > 0 {
		add(root, "rule-providers", rp)
	}
	add(root, "rules", b.rules())
	// 入站只在旁路由上开，导出给客户端的配置里不带（决策 D51）
	if ls := b.listeners(); opt.Client == nil && len(ls.Content) > 0 {
		add(root, "listeners", ls)
	}
	// 原始覆盖：对象递归合并、数组整体替换；由管理服务生成的部分一律不合并（保存时也会被 check 拦下）
	if over, err := check.ParseMihomoOverride(s.RawOverrides.Mihomo); err != nil {
		return kernel.RenderResult{}, fmt.Errorf("mihomo 原始覆盖%w", err)
	} else if over != nil {
		for i := 0; i+1 < len(over.Content); i += 2 {
			k := over.Content[i].Value
			if slices.Contains(check.MihomoManaged, k) {
				continue
			}
			if opt.Client != nil && (slices.Contains(clientDropKeys, k) || (!opt.Client.IncludeTUN && k == "tun")) {
				continue
			}
			merge(root, &yaml.Node{Kind: yaml.MappingNode, Content: over.Content[i : i+2]})
		}
		if opt.Client != nil {
			sanitizeClient(root)
		}
	}

	head := header
	if opt.Client != nil {
		head = fmt.Sprintf("Junction 导出的客户端配置（来自版本 #%d）\n适用于 mihomo 内核客户端（Clash Verge Rev / Clash Meta for Android / FlClash / Clash Nyanpasu 等）", opt.Client.Revision)
	}
	doc := &yaml.Node{Kind: yaml.DocumentNode, HeadComment: head, Content: []*yaml.Node{root}}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return kernel.RenderResult{}, fmt.Errorf("生成 mihomo 配置：%w", err)
	}
	enc.Close()

	lines, err := b.lineRefs(buf.Bytes())
	if err != nil {
		return kernel.RenderResult{}, err
	}
	return kernel.RenderResult{Config: buf.Bytes(), Lines: lines}, nil
}

type builder struct {
	s   model.Snapshot
	opt kernel.RenderOptions
	// 各段按输出顺序记录条目 ID，编码后据此回填行号。
	subIDs, groupIDs, ruleSetIDs, ruleIDs, inboundIDs []string
	extraRules                                        int             // 客户端额外规则条数，它们排在主规则前面、不对应快照条目
	collapsed                                         map[string]bool // 只经家里导出时去掉的分组（只剩家里节点），引用改为直接指向家里
}

func (b *builder) base() *yaml.Node {
	bs := b.s.BaseSettings
	root := mapping()
	add(root, "mixed-port", num(bs.MixedPort))
	if b.opt.Client != nil {
		add(root, "allow-lan", boolean(false))
	} else {
		add(root, "allow-lan", boolean(bs.AllowLAN))
		add(root, "bind-address", str("*"))
	}
	add(root, "mode", str("rule"))
	add(root, "log-level", str(bs.LogLevel))
	add(root, "ipv6", boolean(bs.IPv6))
	if b.opt.Client == nil {
		secret := b.opt.Secret
		if b.opt.Mask {
			secret = mask.Secret(secret)
		}
		add(root, "external-controller", str(b.opt.Controller))
		add(root, "secret", str(secret))
	}
	add(root, "profile", mapping("store-selected", boolean(true)))
	add(root, "dns", b.dns())

	if b.opt.Client == nil {
		uids := []int{b.opt.ManagerUID}
		for _, u := range bs.TUN.ExcludeUID {
			if !slices.Contains(uids, u) {
				uids = append(uids, u)
			}
		}
		kv := []any{"enable", boolean(bs.TUN.Enable), "stack", str(bs.TUN.Stack), "auto-route", boolean(bs.TUN.AutoRoute)}
		if !b.opt.Desktop {
			kv = append(kv, "auto-redirect", boolean(bs.TUN.AutoRedirect))
		}
		kv = append(kv, "auto-detect-interface", boolean(true), "dns-hijack", strs(bs.TUN.DNSHijack))
		if !b.opt.Desktop {
			kv = append(kv, "exclude-uid", nums(uids))
		}
		add(root, "tun", mapping(kv...))
	} else if b.opt.Client.IncludeTUN {
		add(root, "tun", mapping(
			"enable", boolean(true),
			"stack", str("mixed"),
			"auto-route", boolean(true),
			"auto-detect-interface", boolean(true),
			"dns-hijack", strs([]string{"any:53", "tcp://any:53"}),
		))
	}
	add(root, "sniffer", mapping(
		"enable", boolean(bs.Sniff),
		"sniff", mapping(
			"HTTP", mapping("ports", flow(num(80), str("8080-8880")), "override-destination", boolean(true)),
			"TLS", mapping("ports", flow(num(443), num(8443))),
			"QUIC", mapping("ports", flow(num(443), num(8443))),
		),
	))
	return root
}

func (b *builder) dns() *yaml.Node {
	d := b.s.BaseSettings.DNS
	listen := d.Listen
	if b.opt.Client != nil {
		listen = clientDNSListen
	}
	domestic := ""
	if len(d.Domestic.RuleSets) > 0 {
		domestic = "rule-set:" + strings.Join(d.Domestic.RuleSets, ",")
	}
	n := mapping(
		"enable", boolean(true),
		"listen", str(listen),
		"ipv6", boolean(b.s.BaseSettings.IPv6),
		"enhanced-mode", str(d.Mode),
	)
	if d.Mode == "fake-ip" {
		var filter []string
		if d.Domestic.RealIP && domestic != "" {
			filter = append(filter, domestic)
		}
		filter = append(filter, d.FakeIPFilter...)
		add(n, "fake-ip-range", str(d.FakeIPRange))
		add(n, "fake-ip-filter", strs(filter))
	}
	if d.PreventLeak {
		add(n, "respect-rules", boolean(true))
	}
	add(n, "default-nameserver", strs(d.BootstrapNameservers))
	add(n, "proxy-server-nameserver", strs(d.BootstrapNameservers))
	add(n, "nameserver", strs(d.Nameservers))
	if domestic != "" && len(d.Domestic.Nameservers) > 0 {
		add(n, "nameserver-policy", mapping(domestic, strs(d.Domestic.Nameservers)))
	}
	return n
}

func (b *builder) providers(subs []model.Subscription) *yaml.Node {
	n := mapping()
	for _, p := range subs {
		var v *yaml.Node
		switch {
		case b.opt.Client != nil:
			v = mapping("type", str("inline"), "payload", b.payload(b.opt.Client.Nodes[p.ID]))
		case p.Manual():
			// 内容由管理服务在应用时写入这个缓存文件（决策 D55）
			v = mapping("type", str("file"), "path", str("./providers/proxy/"+p.ID+".yaml"))
		default:
			url := p.URL
			if b.opt.Mask {
				url = mask.URL(url)
			}
			v = mapping(
				"type", str("http"),
				"url", str(url),
				"path", str("./providers/proxy/"+p.ID+".yaml"),
				"interval", num(p.Interval),
			)
		}
		if p.Filter != "" {
			add(v, "filter", str(p.Filter))
		}
		if p.ViaGroup != "" && b.opt.Client == nil && !p.Manual() {
			add(v, "proxy", str(model.GroupName(b.s, p.ViaGroup)))
		}
		hc := mapping("enable", boolean(true), "url", str(defaultTest), "interval", num(600))
		hc.Style = yaml.FlowStyle
		add(v, "health-check", hc)
		add(n, p.Name, v)
		b.subIDs = append(b.subIDs, p.ID)
	}
	return n
}

// payload 把节点写成单行映射；打码时只留名称和类型，其余字段（服务器、密码、uuid 等）一律隐藏。
func (b *builder) payload(nodes []map[string]any) *yaml.Node {
	n := flow()
	for _, m := range nodes {
		if b.opt.Mask {
			hidden := map[string]any{}
			for k, x := range m {
				if k == "name" || k == "type" {
					hidden[k] = x
				} else {
					hidden[k] = mask.Hidden
				}
			}
			m = hidden
		}
		var item yaml.Node
		// 节点来自 yaml / json 解码，不会编码失败
		_ = item.Encode(m)
		item.Style = yaml.FlowStyle
		n.Content = append(n.Content, &item)
	}
	if len(n.Content) > 0 {
		n.Style = 0
	}
	return n
}

func (b *builder) groups(enabledSubs []model.Subscription) *yaml.Node {
	enabled := map[string]bool{}
	for _, x := range enabledSubs {
		enabled[x.ID] = true
	}
	subName := func(id string) string {
		for _, x := range b.s.Subscriptions {
			if x.ID == id {
				return x.Name
			}
		}
		return "<缺失:" + id + ">"
	}

	home := b.home()
	n := seq()
	for _, g := range b.s.Groups {
		if b.collapsed[g.ID] {
			continue
		}
		v := mapping("name", str(g.Name), "type", str(string(g.Type)))
		var members []string
		for _, m := range g.Members {
			members = append(members, b.groupName(m))
		}
		var use []*yaml.Node
		for _, id := range g.Providers {
			if enabled[id] {
				use = append(use, str(subName(id)))
			}
		}
		// 只经家里上网时，原来从订阅取节点的分组改为家里的节点（DIRECT、REJECT 和子分组照旧）；
		// 家里和订阅节点都带时，手动选择的分组把家里排在最前，自动类分组只放订阅节点
		viaHome := b.homeOnly() && len(use) > 0
		switch {
		case viaHome:
			members, use = append(members, home["name"].(string)), nil
		case home != nil && len(use) > 0 && g.Type == model.GroupSelect:
			members = append([]string{home["name"].(string)}, members...)
		}
		var names []*yaml.Node
		seen := map[string]bool{}
		for _, m := range members {
			if !seen[m] {
				seen[m] = true
				names = append(names, str(m))
			}
		}
		if len(names) > 0 {
			add(v, "proxies", flow(names...))
		}
		if len(use) > 0 {
			add(v, "use", flow(use...))
		}
		if g.Filter != "" && !viaHome {
			add(v, "filter", str(g.Filter))
		}
		if g.ExcludeFilter != "" && !viaHome {
			add(v, "exclude-filter", str(g.ExcludeFilter))
		}
		if g.Type != model.GroupSelect {
			add(v, "url", str(cmp.Or(g.TestURL, defaultTest)))
			add(v, "interval", num(cmp.Or(g.TestInterval, defaultTestIv)))
			if g.Type == model.GroupURLTest {
				add(v, "tolerance", num(cmp.Or(g.Tolerance, defaultTol)))
			}
		}
		n.Content = append(n.Content, v)
		b.groupIDs = append(b.groupIDs, g.ID)
	}
	return n
}

var ruleExt = map[string]string{"mrs": "mrs", "yaml": "yaml", "text": "txt"}

// 远程规则集没有 mihomo 地址时跳过（不兼容提示由适配器的兼容检查负责）。
func (b *builder) ruleProviders() *yaml.Node {
	n := mapping()
	for _, r := range b.s.RuleSets {
		var v *yaml.Node
		if r.Kind == model.KindInline {
			v = mapping("type", str("inline"), "behavior", str(string(r.Behavior)), "payload", strs(inline.MihomoPayload(r.Behavior, r.Entries)))
		} else {
			src := r.Sources.Mihomo
			if src == nil {
				continue
			}
			v = mapping(
				"type", str("http"),
				"behavior", str(string(r.Behavior)),
				"format", str(src.Format),
				"url", str(src.URL),
				"path", str("./providers/rule/"+r.ID+"."+ruleExt[src.Format]),
				"interval", num(r.Interval),
			)
			if r.ViaGroup != "" {
				add(v, "proxy", str(b.groupName(r.ViaGroup)))
			}
		}
		add(n, r.Name, v)
		b.ruleSetIDs = append(b.ruleSetIDs, r.ID)
	}
	return n
}

func (b *builder) rules() *yaml.Node {
	n := seq()
	matchTarget := ""
	if c := b.opt.Client; c != nil {
		for _, r := range c.ExtraRules {
			v := str(ruleText(r.Type, r.Value, b.groupName(r.Target), r.NoResolve))
			v.LineComment = r.Note
			n.Content = append(n.Content, v)
		}
		b.extraRules = len(c.ExtraRules)
		if c.MatchTarget != "" {
			matchTarget = b.groupName(c.MatchTarget)
		}
	}
	for _, r := range b.s.Rules {
		if !r.Enabled {
			continue
		}
		text := ruleText(r.Type, r.Value, b.groupName(r.Target), r.NoResolve)
		if r.Type == model.RuleMatch && matchTarget != "" {
			text = "MATCH," + matchTarget
		}
		v := str(text)
		if r.Note != "" {
			v.LineComment = r.Note
		}
		n.Content = append(n.Content, v)
		b.ruleIDs = append(b.ruleIDs, r.ID)
	}
	return n
}

// ruleText 与 model.RuleText 写法一致，目标已换成名称。
func ruleText(t model.RuleType, value, target string, noResolve bool) string {
	if t == model.RuleMatch {
		return "MATCH," + target
	}
	parts := []string{string(t), value, target}
	if noResolve && t.IsIPRule() {
		parts = append(parts, "no-resolve")
	}
	return strings.Join(parts, ",")
}

// groupName 把规则目标、分组成员等引用换成名称；去掉的分组和 HomeTarget 换成家里节点。
func (b *builder) groupName(id string) string {
	if home := b.home(); home != nil && (id == kernel.HomeTarget || b.collapsed[id]) {
		return home["name"].(string)
	}
	return model.GroupName(b.s, id)
}

// homeOnly 表示客户端只经家里上网、不带订阅节点。
func (b *builder) homeOnly() bool {
	return b.home() != nil && len(b.opt.Client.Nodes) == 0
}

// collapse 找出只经家里导出时只剩家里节点的分组：用订阅节点、其余成员都是这类分组（逐层向上直到不再变化）。
func (b *builder) collapse(enabledSubs []model.Subscription) {
	b.collapsed = map[string]bool{}
	if !b.homeOnly() {
		return
	}
	enabled := map[string]bool{}
	for _, x := range enabledSubs {
		enabled[x.ID] = true
	}
	for changed := true; changed; {
		changed = false
		for _, g := range b.s.Groups {
			if b.collapsed[g.ID] {
				continue
			}
			home := slices.ContainsFunc(g.Providers, func(id string) bool { return enabled[id] })
			only := true
			for _, m := range g.Members {
				if !b.collapsed[m] {
					only = false
					break
				}
				home = true
			}
			if home && only {
				b.collapsed[g.ID] = true
				changed = true
			}
		}
	}
}

// home 是客户端经家里入站上网时的节点；其余情况为 nil。
func (b *builder) home() map[string]any {
	if b.opt.Client == nil {
		return nil
	}
	return b.opt.Client.Home
}

// listeners 渲染启用的入站；出口为空时不写 proxy，连进来的流量走主规则。
func (b *builder) listeners() *yaml.Node {
	n := seq()
	for _, x := range b.s.Inbounds {
		if !x.Enabled {
			continue
		}
		password := x.Password
		if b.opt.Mask {
			password = mask.Secret(password)
		}
		v := mapping("name", str(x.Name), "type", str(string(x.Type)), "listen", str("0.0.0.0"), "port", num(x.Port),
			"cipher", str(x.Cipher), "password", str(password), "udp", boolean(x.UDP))
		if x.Exit != "" {
			add(v, "proxy", str(model.GroupName(b.s, x.Exit)))
		}
		n.Content = append(n.Content, v)
		b.inboundIDs = append(b.inboundIDs, x.ID)
	}
	return n
}

// 把生成的配置再解析一遍，按各段的输出顺序取行号。
func (b *builder) lineRefs(out []byte) ([]kernel.LineRef, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(out, &doc); err != nil {
		return nil, fmt.Errorf("解析生成的配置：%w", err)
	}
	root := doc.Content[0]
	var refs []kernel.LineRef
	collect := func(entity model.ValidationEntity, ids []string, lines []int) {
		for i, id := range ids {
			refs = append(refs, kernel.LineRef{Line: lines[i], Entity: entity, ID: id})
		}
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		v := root.Content[i+1]
		switch root.Content[i].Value {
		case "proxy-providers":
			collect(model.ValidateSubscription, b.subIDs, keyLines(v))
		case "proxy-groups":
			collect(model.ValidateGroup, b.groupIDs, itemLines(v))
		case "rule-providers":
			collect(model.ValidateRuleSet, b.ruleSetIDs, keyLines(v))
		case "rules":
			collect(model.ValidateRule, b.ruleIDs, itemLines(v)[b.extraRules:])
		case "listeners":
			collect(model.ValidateInbound, b.inboundIDs, itemLines(v))
		}
	}
	slices.SortFunc(refs, func(a, b kernel.LineRef) int { return a.Line - b.Line })
	return refs, nil
}

func keyLines(m *yaml.Node) []int {
	var out []int
	for i := 0; i < len(m.Content); i += 2 {
		out = append(out, m.Content[i].Line)
	}
	return out
}

func itemLines(s *yaml.Node) []int {
	var out []int
	for _, x := range s.Content {
		out = append(out, x.Line)
	}
	return out
}

func str(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func num(v int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(v)}
}

func boolean(v bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(v)}
}

func seq(items ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items}
}

func flow(items ...*yaml.Node) *yaml.Node {
	n := seq(items...)
	n.Style = yaml.FlowStyle
	return n
}

func strs(v []string) *yaml.Node {
	var items []*yaml.Node
	for _, x := range v {
		items = append(items, str(x))
	}
	if len(items) == 0 {
		return flow()
	}
	return seq(items...)
}

func nums(v []int) *yaml.Node {
	var items []*yaml.Node
	for _, x := range v {
		items = append(items, num(x))
	}
	return flow(items...)
}

// mapping 接收交替的键（string）和值（*yaml.Node）。
func mapping(kv ...any) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(kv); i += 2 {
		add(n, kv[i].(string), kv[i+1].(*yaml.Node))
	}
	return n
}

func add(m *yaml.Node, key string, v *yaml.Node) {
	m.Content = append(m.Content, str(key), v)
}

// merge 把 src 映射深度合并进 dst：两边都是映射的键递归合并，其余直接替换或追加。
func merge(dst, src *yaml.Node) {
	for i := 0; i+1 < len(src.Content); i += 2 {
		k, v := src.Content[i], src.Content[i+1]
		j := slices.IndexFunc(dst.Content, func(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Value == k.Value })
		switch {
		case j < 0 || j%2 != 0:
			dst.Content = append(dst.Content, k, v)
		case dst.Content[j+1].Kind == yaml.MappingNode && v.Kind == yaml.MappingNode:
			merge(dst.Content[j+1], v)
		default:
			dst.Content[j+1] = v
		}
	}
}

// sanitizeClient 在合并原始覆盖后清理旁路由专属的子键，避免把 53 端口监听和宿主机 uid 带到客户端。
func sanitizeClient(root *yaml.Node) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		v := root.Content[i+1]
		if v.Kind != yaml.MappingNode {
			continue
		}
		switch root.Content[i].Value {
		case "dns":
			merge(v, mapping("listen", str(clientDNSListen)))
		case "tun":
			deleteKeys(v, "exclude-uid", "exclude-user", "auto-redirect")
		}
	}
}

func deleteKeys(m *yaml.Node, keys ...string) {
	var out []*yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		if !slices.Contains(keys, m.Content[i].Value) {
			out = append(out, m.Content[i], m.Content[i+1])
		}
	}
	m.Content = out
}
