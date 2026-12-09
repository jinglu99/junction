// Package kernel 定义内核适配器共用的类型；业务代码只面向这里，不写死某个内核的格式。
package kernel

import (
	"context"
	"net"

	"github.com/jinglu99/junction/internal/model"
)

// Dial 与 net.Dialer.DialContext 的签名相同。
type Dial = func(ctx context.Context, network, addr string) (net.Conn, error)

type Name string

const (
	Mihomo  Name = "mihomo"
	Singbox Name = "singbox"
)

// LineRef 把配置文件的行号映射回条目，内核校验报错时据此定位。
type LineRef struct {
	Line   int
	Entity model.ValidationEntity
	ID     string
}

// ClientProfile 表示渲染给外部设备客户端使用的配置（不带旁路由控制接口和本机专属项）。
type ClientProfile struct {
	IncludeTUN bool
	Revision   int64
	// Nodes 是服务端已拉到的节点（按订阅 ID），导出时以 inline provider 写入，不下发原始订阅地址。
	Nodes map[string][]map[string]any
	// Home 非空时客户端经家里的入站上网（决策 D58、D60、D61）。Nodes 为空时只带家里节点、不导出分组，
	// 对分组的引用换成家里；Nodes 非空时两者都带，手动选择的分组把家里排在最前，自动类分组只放订阅节点。
	Home map[string]any
	// ExtraRules 排在主规则前面，MatchTarget 非空时替换兜底 MATCH 的目标（决策 D59）。
	// OwnRules 为真时不带主规则，只有 ExtraRules 和以 MatchTarget 为目标的兜底，规则集只带用到的（决策 D61）。
	// 目标是分组 ID、DIRECT、REJECT 或 HomeTarget，由渲染换成名称。
	ExtraRules  []ClientRule
	MatchTarget string
	OwnRules    bool
}

// HomeTarget 是导出规则里指向“家里”节点的目标。
const HomeTarget = "HOME"

// ClientRule 是导出链接的一条规则；RULE-SET 的 Value 已换成规则集名称。
type ClientRule struct {
	Type      model.RuleType
	Value     string
	Target    string
	NoResolve bool
	Note      string
}

type RenderOptions struct {
	Mask       bool           // 打码订阅地址和 secret（预览 / 历史）
	Controller string         // 内核 API 监听地址 host:port
	Secret     string         // 内核 API 密钥
	ManagerUID int            // 管理服务自身 uid，自动加入 TUN 的 exclude-uid
	Desktop    bool           // 桌面版（macOS）：TUN 不写 Linux 专属的 exclude-uid、auto-redirect（管理服务改为绑定物理网卡绕开）
	Client     *ClientProfile // 非空表示按客户端模式导出（只对 mihomo 有效）
}

type RenderResult struct {
	Config []byte
	Lines  []LineRef
}

// Adapter 是业务代码看到的内核：渲染、校验、应用。其余能力随用到的迭代加入。
type Adapter interface {
	Name() Name
	Render(s model.Snapshot, opt RenderOptions) (RenderResult, error)
	// Validate 返回 nil 表示通过。
	Validate(ctx context.Context, path string, lines []LineRef) []model.ValidationError
	// Apply 让运行中的内核加载 path 处的配置。
	Apply(ctx context.Context, path string) error

	// SubscriptionCache 是订阅的缓存文件路径（按订阅 ID 固定，决策 D10）。
	SubscriptionCache(id string) string
	// RefreshSubscription 让内核立即重新拉取订阅（name 为渲染时的名称）。
	RefreshSubscription(ctx context.Context, name string) error
	// Subscriptions 返回内核里各订阅的状态，按名称索引。
	Subscriptions(ctx context.Context) (map[string]SubscriptionInfo, error)

	// GroupDialer 返回经分组当前选中的出口拨号的函数（与内核里这个分组实际走的节点一致）和链路说明，
	// 如「节点选择 → 香港 01」。出口是 DIRECT 时 dial 为 nil，表示直连。
	GroupDialer(ctx context.Context, s model.Snapshot, groupID string) (dial Dial, chain string, err error)

	// RuleSetCache 返回远程规则集在该内核下的缓存文件路径和下载地址；手动规则集（或该内核没有来源）返回空。
	RuleSetCache(r model.RuleSet) (path, url string)
	// RefreshRuleSet 让内核立即重新拉取远程规则集。
	RefreshRuleSet(ctx context.Context, name string) error
	// RuleSets 返回内核里各规则集的条目数和更新时间，按名称索引。
	RuleSets(ctx context.Context) (map[string]RuleSetInfo, error)
}

// Matcher 是支持规则命中测试的内核适配器；业务代码按需做类型断言，不支持时页面置灰。
type Matcher interface {
	// RuleMatch 经内核的代理端口对 target（host:port）发起一次连接，返回内核给它匹配的规则和出口链路，然后断开。
	RuleMatch(ctx context.Context, target string, proxyPort int, dial Dial) (RuleMatch, error)
	// MatchesRule 判断一次命中测试的结果对应的是不是这条规则。
	MatchesRule(m RuleMatch, r model.Rule) bool
}

// NodeDialer 是支持出口地区探测的内核适配器；业务代码按需做类型断言，不支持时页面置灰。
type NodeDialer interface {
	// NodeDialers 返回订阅里每个节点（应用 filter 后的）的拨号函数：经节点自己的出站拨号，不经过内核。
	NodeDialers(ctx context.Context, s model.Snapshot, subID string) (map[string]Dial, error)
}

// TrafficSource 是能读出每条连接累计流量的内核适配器（分组流量统计用）；业务代码按需做类型断言，不支持时页面置灰。
type TrafficSource interface {
	ConnectionTraffic(ctx context.Context) ([]ConnTraffic, error)
}

// ConnTraffic 是内核里一条活动连接到目前为止的累计流量。
type ConnTraffic struct {
	ID       string
	Chains   []string // 出口在前，最外层分组在后
	Upload   int64
	Download int64
}

// 规则命中测试的连接结果。
const (
	MatchConnected = "connected" // 连接建立
	MatchRejected  = "rejected"  // 被规则拒绝
	MatchFailed    = "failed"    // 连接失败（出口节点不通、域名解析不了等）
)

// RuleMatch 是一次规则命中测试的结果。
type RuleMatch struct {
	State   string   `json:"state"`
	Rule    string   `json:"rule"`    // 内核的规则类型名，如 DomainSuffix；没有经过规则（全局、直连模式）时为空
	Payload string   `json:"payload"` // 规则的内容；MATCH 等没有内容的规则为空
	Chains  []string `json:"chains"`  // 出口在前，最外层分组在后
	Error   string   `json:"error,omitempty"`
}

type RuleSetInfo struct {
	Rules     int   `json:"rules"`
	UpdatedAt int64 `json:"updatedAt"` // 毫秒时间戳；0 表示还没拉取过
}

type SubscriptionInfo struct {
	Nodes     int   `json:"nodes"`
	UpdatedAt int64 `json:"updatedAt"` // 毫秒时间戳；0 表示还没拉取过
	Upload    int64 `json:"upload"`
	Download  int64 `json:"download"`
	Total     int64 `json:"total"`
	Expire    int64 `json:"expire"` // 秒时间戳；0 表示不限期
}
