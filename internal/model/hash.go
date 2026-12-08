package model

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// Normalize 返回规范化后的副本，不修改入参：
// 订阅、规则集、入站按 ID 排序；分组、规则按 order（相同再按 ID）排序并把 order 重排为 0..n-1；
// 出口地区按订阅 ID + 节点名排序；nil 列表统一为空列表。
func Normalize(s Snapshot) Snapshot {
	n := Clone(s)

	slices.SortStableFunc(n.Subscriptions, func(a, b Subscription) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortStableFunc(n.RuleSets, func(a, b RuleSet) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortStableFunc(n.Inbounds, func(a, b Inbound) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortStableFunc(n.Groups, func(a, b Group) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(n.Rules, func(a, b Rule) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(n.NodeRegions, func(a, b NodeRegion) int {
		return cmp.Or(cmp.Compare(a.SubscriptionID, b.SubscriptionID), cmp.Compare(a.NodeName, b.NodeName))
	})
	for i := range n.Groups {
		n.Groups[i].Order = i
		nonNil(&n.Groups[i].Members)
		nonNil(&n.Groups[i].Providers)
	}
	for i := range n.Rules {
		n.Rules[i].Order = i
	}
	for i := range n.RuleSets {
		if len(n.RuleSets[i].Entries) == 0 {
			n.RuleSets[i].Entries = nil
		}
	}

	nonNil(&n.Subscriptions)
	nonNil(&n.Groups)
	nonNil(&n.RuleSets)
	nonNil(&n.Rules)
	nonNil(&n.NodeRegions)
	nonNil(&n.Inbounds)
	d := &n.BaseSettings.DNS
	nonNil(&d.FakeIPFilter)
	nonNil(&d.Nameservers)
	nonNil(&d.BootstrapNameservers)
	nonNil(&d.Domestic.RuleSets)
	nonNil(&d.Domestic.Nameservers)
	nonNil(&n.BaseSettings.TUN.DNSHijack)
	nonNil(&n.BaseSettings.TUN.ExcludeUID)
	return n
}

// Hash 是规范化快照的 sha256（十六进制）；出口探测时间不参与，只看结果。
// 用于判断工作副本与已应用版本是否一致：改回原样哈希不变。
func Hash(s Snapshot) string {
	n := Normalize(s)
	for i := range n.NodeRegions {
		n.NodeRegions[i].ProbedAt = 0
	}
	b, err := json.Marshal(n)
	if err != nil {
		// Snapshot 只含基本类型，Marshal 不会失败。
		panic(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Clone 深拷贝快照，修改副本不会影响原快照。
func Clone(s Snapshot) Snapshot {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	var c Snapshot
	if err := json.Unmarshal(b, &c); err != nil {
		panic(err)
	}
	return c
}

func nonNil[T any](p *[]T) {
	if *p == nil {
		*p = []T{}
	}
}
