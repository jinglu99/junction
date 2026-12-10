// Package model 定义工作副本快照及其实体；JSON 字段与前端 web/src/types.ts 保持一致。
package model

type Snapshot struct {
	Subscriptions []Subscription `json:"subscriptions"`
	Groups        []Group        `json:"groups"`
	RuleSets      []RuleSet      `json:"ruleSets"`
	Rules         []Rule         `json:"rules"`
	BaseSettings  BaseSettings   `json:"baseSettings"`
	RawOverrides  RawOverrides   `json:"rawOverrides"`
	NodeRegions   []NodeRegion   `json:"nodeRegions"`
	Inbounds      []Inbound      `json:"inbounds"`
}

// 内置目标，规则目标和分组成员中直接写名称而不是 ID。
const (
	Direct = "DIRECT"
	Reject = "REJECT"
)

func IsBuiltin(id string) bool { return id == Direct || id == Reject }

type Subscription struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Interval int    `json:"interval"`
	Filter   string `json:"filter,omitempty"`
	Enabled  bool   `json:"enabled"`
	ViaGroup string `json:"viaGroup,omitempty"`
	// DialerGroup 是前置代理（链式）：这个订阅的节点先经该分组连出（决策 D63）
	DialerGroup string `json:"dialerGroup,omitempty"`
	// Kind 为空是远程订阅；manual 是手动填写的节点，Content 是节点内容（等同账号凭据）
	Kind    SubscriptionKind `json:"kind,omitempty"`
	Content string           `json:"content,omitempty"`
}

type SubscriptionKind string

const SubManual SubscriptionKind = "manual"

func (s Subscription) Manual() bool { return s.Kind == SubManual }

// GroupUsesSub 判断分组（含逐层的子分组）是否用到了订阅的节点；用于拒绝前置代理形成循环。
func GroupUsesSub(s Snapshot, groupID, subID string) bool {
	seen := map[string]bool{}
	var walk func(id string) bool
	walk = func(id string) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		for _, g := range s.Groups {
			if g.ID != id {
				continue
			}
			for _, p := range g.Providers {
				if p == subID {
					return true
				}
			}
			for _, m := range g.Members {
				if walk(m) {
					return true
				}
			}
		}
		return false
	}
	return walk(groupID)
}

type GroupType string

const (
	GroupSelect      GroupType = "select"
	GroupURLTest     GroupType = "url-test"
	GroupFallback    GroupType = "fallback"
	GroupLoadBalance GroupType = "load-balance"
)

type Group struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Type          GroupType `json:"type"`
	Members       []string  `json:"members"`   // 分组 ID 或 DIRECT / REJECT
	Providers     []string  `json:"providers"` // 订阅 ID
	Filter        string    `json:"filter,omitempty"`
	ExcludeFilter string    `json:"excludeFilter,omitempty"`
	TestURL       string    `json:"testUrl,omitempty"`
	TestInterval  int       `json:"testInterval,omitempty"`
	Tolerance     int       `json:"tolerance,omitempty"`
	Order         int       `json:"order"`
	Auto          string    `json:"auto,omitempty"` // region | fallback：出口探测自动生成
}

type RuleSetBehavior string

const (
	BehaviorDomain    RuleSetBehavior = "domain"
	BehaviorIPCIDR    RuleSetBehavior = "ipcidr"
	BehaviorClassical RuleSetBehavior = "classical"
)

type RuleSetKind string

const (
	KindRemote RuleSetKind = "remote"
	KindInline RuleSetKind = "inline"
)

type RuleSet struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Behavior RuleSetBehavior `json:"behavior"`
	Kind     RuleSetKind     `json:"kind"`
	Entries  []string        `json:"entries,omitempty"` // inline，每行一条
	Interval int             `json:"interval"`
	ViaGroup string          `json:"viaGroup,omitempty"`
	Sources  RuleSetSources  `json:"sources"`
}

type RuleSetSources struct {
	Mihomo  *RuleSetSource `json:"mihomo,omitempty"`  // format: mrs | yaml | text
	Singbox *RuleSetSource `json:"singbox,omitempty"` // format: srs | json
}

type RuleSetSource struct {
	URL    string `json:"url"`
	Format string `json:"format"`
}

type RuleType string

const (
	RuleDomain        RuleType = "DOMAIN"
	RuleDomainSuffix  RuleType = "DOMAIN-SUFFIX"
	RuleDomainKeyword RuleType = "DOMAIN-KEYWORD"
	RuleDomainRegex   RuleType = "DOMAIN-REGEX"
	RuleGeosite       RuleType = "GEOSITE"
	RuleIPCIDR        RuleType = "IP-CIDR"
	RuleIPCIDR6       RuleType = "IP-CIDR6"
	RuleGeoIP         RuleType = "GEOIP"
	RuleSrcIPCIDR     RuleType = "SRC-IP-CIDR"
	RuleDstPort       RuleType = "DST-PORT"
	RuleProcessName   RuleType = "PROCESS-NAME"
	RuleRuleSet       RuleType = "RULE-SET"
	RuleMatch         RuleType = "MATCH"
)

var RuleTypes = []RuleType{
	RuleDomain, RuleDomainSuffix, RuleDomainKeyword, RuleDomainRegex, RuleGeosite,
	RuleIPCIDR, RuleIPCIDR6, RuleGeoIP, RuleSrcIPCIDR, RuleDstPort, RuleProcessName,
	RuleRuleSet, RuleMatch,
}

// IsIPRule 表示该类型支持 no-resolve。
func (t RuleType) IsIPRule() bool {
	return t == RuleIPCIDR || t == RuleIPCIDR6 || t == RuleGeoIP || t == RuleRuleSet
}

type Rule struct {
	ID        string   `json:"id"`
	Order     int      `json:"order"`
	Type      RuleType `json:"type"`
	Value     string   `json:"value"`
	Target    string   `json:"target"` // 分组 ID 或 DIRECT / REJECT
	NoResolve bool     `json:"noResolve"`
	Enabled   bool     `json:"enabled"`
	Note      string   `json:"note"`
}

type BaseSettings struct {
	MixedPort int    `json:"mixedPort"`
	AllowLAN  bool   `json:"allowLan"`
	LogLevel  string `json:"logLevel"`
	IPv6      bool   `json:"ipv6"`
	DNS       DNS    `json:"dns"`
	TUN       TUN    `json:"tun"`
	Sniff     bool   `json:"sniff"`
}

type DNS struct {
	Listen       string   `json:"listen"`
	Mode         string   `json:"mode"` // fake-ip | redir-host
	FakeIPRange  string   `json:"fakeIpRange"`
	FakeIPFilter []string `json:"fakeIpFilter"`
	PreventLeak  bool     `json:"preventLeak"`
	Nameservers  []string `json:"nameservers"`
	Domestic     Domestic `json:"domestic"`
	// 解析节点和 DoH 自身域名，必须是 IP
	BootstrapNameservers []string `json:"bootstrapNameservers"`
}

type Domestic struct {
	RuleSets    []string `json:"ruleSets"` // 规则集名称
	Nameservers []string `json:"nameservers"`
	RealIP      bool     `json:"realIp"`
}

type TUN struct {
	Enable       bool     `json:"enable"`
	Stack        string   `json:"stack"` // system | gvisor | mixed
	AutoRoute    bool     `json:"autoRoute"`
	AutoRedirect bool     `json:"autoRedirect"`
	DNSHijack    []string `json:"dnsHijack"`
	// 额外排除的 uid；管理服务自身 uid 由渲染时自动加入，不存这里
	ExcludeUID []int `json:"excludeUid"`
}

type RawOverrides struct {
	Mihomo  string `json:"mihomo"`
	Singbox string `json:"singbox"`
}

type NodeRegion struct {
	SubscriptionID string `json:"subscriptionId"`
	NodeName       string `json:"nodeName"`
	Country        string `json:"country"`
	ProbedAt       int64  `json:"probedAt"` // 毫秒时间戳
}

type InboundType string

const InboundShadowsocks InboundType = "shadowsocks"

// Shadowsocks 2022 的加密方式及其密钥字节数。
var SSCiphers = map[string]int{
	"2022-blake3-aes-128-gcm":       16,
	"2022-blake3-aes-256-gcm":       32,
	"2022-blake3-chacha20-poly1305": 32,
}

// Inbound 是让外部设备连进来的入站（决策 D51）。Password 等同账号凭据，返回页面时打码。
type Inbound struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Type    InboundType `json:"type"`
	Port    int         `json:"port"`
	Enabled bool        `json:"enabled"`
	// Exit 为空表示走主规则；DIRECT 表示全部直连；否则是分组 ID
	Exit     string `json:"exit"`
	Cipher   string `json:"cipher"`
	Password string `json:"password"` // base64，长度按加密方式
	UDP      bool   `json:"udp"`
}
