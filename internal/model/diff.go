package model

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

type DiffKind string

const (
	DiffAdded    DiffKind = "added"
	DiffRemoved  DiffKind = "removed"
	DiffModified DiffKind = "modified"
	DiffMoved    DiffKind = "moved"
)

type DiffEntity string

const (
	EntitySubscription DiffEntity = "subscription"
	EntityGroup        DiffEntity = "group"
	EntityRuleSet      DiffEntity = "ruleset"
	EntityRule         DiffEntity = "rule"
	EntityBase         DiffEntity = "base"
	EntityRegion       DiffEntity = "region"
	EntityInbound      DiffEntity = "inbound"
)

// DiffItem 只含名称和改动的字段名，不含订阅地址等内容，可以直接返回给页面。
type DiffItem struct {
	Kind   DiffKind   `json:"kind"`
	Entity DiffEntity `json:"entity"`
	Label  string     `json:"label"`
	Detail string     `json:"detail,omitempty"`
}

type field[T any] struct {
	label string
	get   func(T) any
}

var subscriptionFields = []field[Subscription]{
	{"名称", func(x Subscription) any { return x.Name }},
	{"地址", func(x Subscription) any { return x.URL }},
	{"更新间隔", func(x Subscription) any { return x.Interval }},
	{"filter", func(x Subscription) any { return x.Filter }},
	{"启用状态", func(x Subscription) any { return x.Enabled }},
	{"拉取分组", func(x Subscription) any { return x.ViaGroup }},
	{"前置代理", func(x Subscription) any { return x.DialerGroup }},
	{"来源", func(x Subscription) any { return x.Kind }},
	{"内容", func(x Subscription) any { return x.Content }},
}

var groupFields = []field[Group]{
	{"名称", func(x Group) any { return x.Name }},
	{"类型", func(x Group) any { return x.Type }},
	{"成员", func(x Group) any { return x.Members }},
	{"订阅", func(x Group) any { return x.Providers }},
	{"filter", func(x Group) any { return x.Filter }},
	{"exclude-filter", func(x Group) any { return x.ExcludeFilter }},
	{"测速地址", func(x Group) any { return x.TestURL }},
	{"测速间隔", func(x Group) any { return x.TestInterval }},
	{"容差", func(x Group) any { return x.Tolerance }},
}

var ruleSetFields = []field[RuleSet]{
	{"名称", func(x RuleSet) any { return x.Name }},
	{"来源", func(x RuleSet) any { return x.Kind }},
	{"地址", func(x RuleSet) any { return x.Sources }},
	{"内容", func(x RuleSet) any { return x.Entries }},
	{"behavior", func(x RuleSet) any { return x.Behavior }},
	{"更新间隔", func(x RuleSet) any { return x.Interval }},
	{"拉取分组", func(x RuleSet) any { return x.ViaGroup }},
}

var ruleFields = []field[Rule]{
	{"类型", func(x Rule) any { return x.Type }},
	{"值", func(x Rule) any { return x.Value }},
	{"目标", func(x Rule) any { return x.Target }},
	{"no-resolve", func(x Rule) any { return x.NoResolve }},
	{"启用状态", func(x Rule) any { return x.Enabled }},
	{"备注", func(x Rule) any { return x.Note }},
}

var inboundFields = []field[Inbound]{
	{"名称", func(x Inbound) any { return x.Name }},
	{"协议", func(x Inbound) any { return x.Type }},
	{"端口", func(x Inbound) any { return x.Port }},
	{"启用状态", func(x Inbound) any { return x.Enabled }},
	{"出口", func(x Inbound) any { return x.Exit }},
	{"加密方式", func(x Inbound) any { return x.Cipher }},
	{"密钥", func(x Inbound) any { return x.Password }},
	{"UDP", func(x Inbound) any { return x.UDP }},
}

// Diff 按条目对比两个快照（通常 from 为已应用版本、to 为工作副本）。
// 分组和规则的顺序变化各合并为一条 moved，不逐条报告 order 变化。
func Diff(from, to Snapshot) []DiffItem {
	from, to = Normalize(from), Normalize(to)
	var items []DiffItem

	items = append(items, diffEntities(EntitySubscription, from.Subscriptions, to.Subscriptions,
		func(x Subscription) string { return x.ID }, subscriptionFields,
		func(x Subscription, _ Snapshot) string { return fmt.Sprintf("订阅「%s」", x.Name) }, from, to)...)

	items = append(items, diffEntities(EntityGroup, from.Groups, to.Groups,
		func(x Group) string { return x.ID }, groupFields,
		func(x Group, _ Snapshot) string { return fmt.Sprintf("分组「%s」", x.Name) }, from, to)...)
	if orderChanged(from.Groups, to.Groups, func(x Group) string { return x.ID }) {
		items = append(items, DiffItem{Kind: DiffMoved, Entity: EntityGroup, Label: "分组顺序", Detail: "调整了分组顺序"})
	}

	items = append(items, diffEntities(EntityRuleSet, from.RuleSets, to.RuleSets,
		func(x RuleSet) string { return x.ID }, ruleSetFields, ruleSetLabel, from, to)...)

	items = append(items, diffEntities(EntityRule, from.Rules, to.Rules,
		func(x Rule) string { return x.ID }, ruleFields,
		func(x Rule, s Snapshot) string { return "规则 " + RuleText(s, x) }, from, to)...)
	if orderChanged(from.Rules, to.Rules, func(x Rule) string { return x.ID }) {
		items = append(items, DiffItem{Kind: DiffMoved, Entity: EntityRule, Label: "规则顺序", Detail: "调整了规则顺序"})
	}

	items = append(items, diffEntities(EntityInbound, from.Inbounds, to.Inbounds,
		func(x Inbound) string { return x.ID }, inboundFields,
		func(x Inbound, _ Snapshot) string { return fmt.Sprintf("入站「%s」", x.Name) }, from, to)...)

	if !reflect.DeepEqual(from.BaseSettings, to.BaseSettings) {
		items = append(items, DiffItem{Kind: DiffModified, Entity: EntityBase, Label: "通用设置", Detail: "修改了端口 / DNS / TUN 等设置"})
	}
	if from.RawOverrides.Mihomo != to.RawOverrides.Mihomo {
		items = append(items, DiffItem{Kind: DiffModified, Entity: EntityBase, Label: "mihomo 原始覆盖", Detail: "修改了原始覆盖"})
	}
	if from.RawOverrides.Singbox != to.RawOverrides.Singbox {
		items = append(items, DiffItem{Kind: DiffModified, Entity: EntityBase, Label: "sing-box 原始覆盖", Detail: "修改了原始覆盖"})
	}
	if !regionsEqual(from.NodeRegions, to.NodeRegions) {
		items = append(items, DiffItem{Kind: DiffModified, Entity: EntityRegion, Label: "节点出口地区映射", Detail: "出口地区探测结果变化"})
	}
	return items
}

// 新增和修改按 to 的顺序，删除按 from 的顺序。
func diffEntities[T any](entity DiffEntity, a, b []T, id func(T) string, fields []field[T],
	label func(T, Snapshot) string, from, to Snapshot) []DiffItem {
	old := make(map[string]T, len(a))
	for _, x := range a {
		old[id(x)] = x
	}
	cur := make(map[string]bool, len(b))
	var items []DiffItem
	for _, x := range b {
		cur[id(x)] = true
		o, ok := old[id(x)]
		if !ok {
			items = append(items, DiffItem{Kind: DiffAdded, Entity: entity, Label: label(x, to)})
			continue
		}
		var changed []string
		for _, f := range fields {
			if !reflect.DeepEqual(f.get(o), f.get(x)) {
				changed = append(changed, f.label)
			}
		}
		if len(changed) > 0 {
			items = append(items, DiffItem{Kind: DiffModified, Entity: entity, Label: label(x, to), Detail: "修改了 " + strings.Join(changed, "、")})
		}
	}
	for _, x := range a {
		if !cur[id(x)] {
			items = append(items, DiffItem{Kind: DiffRemoved, Entity: entity, Label: label(x, from)})
		}
	}
	return items
}

// 只比较两边都存在的条目的相对顺序；入参已按 order 排好。
func orderChanged[T any](a, b []T, id func(T) string) bool {
	inA := make(map[string]bool, len(a))
	for _, x := range a {
		inA[id(x)] = true
	}
	inB := make(map[string]bool, len(b))
	for _, x := range b {
		inB[id(x)] = true
	}
	var seqA, seqB []string
	for _, x := range a {
		if inB[id(x)] {
			seqA = append(seqA, id(x))
		}
	}
	for _, x := range b {
		if inA[id(x)] {
			seqB = append(seqB, id(x))
		}
	}
	return !slices.Equal(seqA, seqB)
}

func regionsEqual(a, b []NodeRegion) bool {
	return slices.EqualFunc(a, b, func(x, y NodeRegion) bool {
		return x.SubscriptionID == y.SubscriptionID && x.NodeName == y.NodeName && x.Country == y.Country
	})
}

func ruleSetLabel(x RuleSet, _ Snapshot) string {
	if x.Kind == KindInline {
		return fmt.Sprintf("规则集「%s」（手动，%d 条）", x.Name, InlineCount(x.Entries))
	}
	return fmt.Sprintf("规则集「%s」", x.Name)
}

// InlineCount 是手动规则集的有效条目数（忽略空行和 # 注释）。
func InlineCount(entries []string) int {
	n := 0
	for _, e := range entries {
		t := strings.TrimSpace(e)
		if t != "" && !strings.HasPrefix(t, "#") {
			n++
		}
	}
	return n
}

// GroupName 把分组 ID 换成名称；内置目标原样返回，找不到时返回带标记的 ID。
func GroupName(s Snapshot, id string) string {
	if IsBuiltin(id) {
		return id
	}
	for _, g := range s.Groups {
		if g.ID == id {
			return g.Name
		}
	}
	return "<缺失:" + id + ">"
}

// RuleText 是规则在页面和差异里的显示形式，与 mihomo 规则写法一致。
func RuleText(s Snapshot, r Rule) string {
	target := GroupName(s, r.Target)
	if r.Type == RuleMatch {
		return "MATCH," + target
	}
	parts := []string{string(r.Type), r.Value, target}
	if r.NoResolve && r.Type.IsIPRule() {
		parts = append(parts, "no-resolve")
	}
	return strings.Join(parts, ",")
}
