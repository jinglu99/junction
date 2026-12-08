package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

// HomeTarget 是额外规则和兜底的特殊目标：经家里的入站上网时指向“家里”节点。
const HomeTarget = kernel.HomeTarget

const (
	maxRules     = 200  // 沿用主规则时的额外规则
	maxOwnRules  = 1000 // 独立规则
	maxNoteRunes = 100
)

// ErrRules 表示导出链接的规则或兜底目标不可用。
var ErrRules = errors.New("导出分流设置有误")

// Rule 是导出链接的一条规则：沿用主规则时是排在主规则前面的额外规则（决策 D59），独立规则时是全部规则（决策 D61）。
// Target 存分组 ID、DIRECT、REJECT 或 HOME；RULE-SET 的 Value 存规则集 ID。
type Rule struct {
	Type      model.RuleType `json:"type"`
	Value     string         `json:"value"`
	Target    string         `json:"target"`
	NoResolve bool           `json:"noResolve"`
	Note      string         `json:"note"`
}

// Scope 是导出链接的上网方式决定的规则范围（决策 D61）。
type Scope struct {
	ViaHome bool // 经家里：可以选“家里”
	Groups  bool // 导出了分组：可以选分组（订阅节点，或经家里 + 订阅节点）
	Own     bool // 独立规则：不带主规则，兜底必填
}

// ScopeOf 按上网方式算规则范围；经家里时只能用独立规则。
func ScopeOf(via string, withNodes, ownRules bool) Scope {
	return Scope{ViaHome: via != "", Groups: via == "" || withNodes, Own: ownRules || via != ""}
}

// CheckRules 按快照检查规则和兜底目标是否在上网方式允许的范围内。
func CheckRules(snap model.Snapshot, rules []Rule, matchTarget string, sc Scope) error {
	label, limit := "额外规则", maxRules
	if sc.Own {
		label, limit = "分流规则", maxOwnRules
	}
	if len(rules) > limit {
		return fmt.Errorf("%w：%s最多 %d 条", ErrRules, label, limit)
	}
	for i, r := range rules {
		n := i + 1
		if r.Type == model.RuleMatch || !slices.Contains(model.RuleTypes, r.Type) {
			return fmt.Errorf("%w：第 %d 条%s的类型「%s」不支持（兜底请用下方的兜底设置）", ErrRules, n, label, r.Type)
		}
		if strings.TrimSpace(r.Value) == "" {
			return fmt.Errorf("%w：第 %d 条%s的值不能为空", ErrRules, n, label)
		}
		if strings.ContainsAny(r.Value, ",\n") {
			return fmt.Errorf("%w：第 %d 条%s的值不能包含逗号或换行", ErrRules, n, label)
		}
		if r.Type == model.RuleRuleSet && ruleSetName(snap, r.Value) == "" {
			return fmt.Errorf("%w：第 %d 条%s引用的规则集不存在（可能已删除），请改选", ErrRules, n, label)
		}
		if utf8.RuneCountInString(r.Note) > maxNoteRunes || strings.ContainsAny(r.Note, "\n") {
			return fmt.Errorf("%w：第 %d 条%s的备注不超过 %d 个字符且不能换行", ErrRules, n, label, maxNoteRunes)
		}
		if err := checkTarget(snap, r.Target, sc); err != nil {
			return fmt.Errorf("%w：第 %d 条%s%s", ErrRules, n, label, err)
		}
	}
	if matchTarget == "" {
		if sc.Own {
			return fmt.Errorf("%w：独立规则需要选兜底（其余流量走哪里）", ErrRules)
		}
		return nil
	}
	if err := checkTarget(snap, matchTarget, sc); err != nil {
		return fmt.Errorf("%w：兜底%s", ErrRules, err)
	}
	return nil
}

func checkTarget(snap model.Snapshot, target string, sc Scope) error {
	switch {
	case model.IsBuiltin(target):
		return nil
	case target == HomeTarget:
		if !sc.ViaHome {
			return errors.New("的目标是“家里”，但这个链接没有选经家里上网，请改选目标")
		}
		return nil
	case slices.ContainsFunc(snap.Groups, func(g model.Group) bool { return g.ID == target }):
		if !sc.Groups {
			return errors.New("的目标是分组，但只经家里时不导出分组，请改选家里、直连或拒绝")
		}
		return nil
	}
	return errors.New("的目标分组不存在（可能已删除），请改选")
}

// CopyMainRules 把快照里启用的主规则复制成独立规则（只复制一次，不同步），MATCH 的目标作为兜底。
// 不导出分组时，分组目标换成它默认的出口：见 defaultExit。
func CopyMainRules(snap model.Snapshot, sc Scope) ([]Rule, string) {
	out := []Rule{}
	match := ""
	for _, r := range snap.Rules {
		if !r.Enabled {
			continue
		}
		target := mapTarget(snap, r.Target, sc)
		if r.Type == model.RuleMatch {
			match = target
			continue
		}
		value := r.Value
		if r.Type == model.RuleRuleSet {
			if value = ruleSetID(snap, r.Value); value == "" {
				continue
			}
		}
		out = append(out, Rule{Type: r.Type, Value: value, Target: target, NoResolve: r.NoResolve, Note: r.Note})
	}
	if match == "" {
		match = model.Direct
	}
	return out, match
}

func mapTarget(snap model.Snapshot, target string, sc Scope) string {
	if sc.Groups || model.IsBuiltin(target) || target == HomeTarget {
		return target
	}
	return defaultExit(snap, target, map[string]bool{})
}

// defaultExit 是分组在只经家里时的出口：手动选择的分组取第一个成员（客户端默认选中的）逐层往下，
// 落到直连 / 拒绝就用它；订阅节点、自动类分组、空分组都换成家里。
func defaultExit(snap model.Snapshot, id string, seen map[string]bool) string {
	if model.IsBuiltin(id) {
		return id
	}
	i := slices.IndexFunc(snap.Groups, func(g model.Group) bool { return g.ID == id })
	if i < 0 || seen[id] {
		return HomeTarget
	}
	seen[id] = true
	g := snap.Groups[i]
	if g.Type != model.GroupSelect || len(g.Members) == 0 {
		return HomeTarget
	}
	return defaultExit(snap, g.Members[0], seen)
}

func ruleSetID(snap model.Snapshot, name string) string {
	for _, r := range snap.RuleSets {
		if r.Name == name {
			return r.ID
		}
	}
	return ""
}

func ruleSetName(snap model.Snapshot, id string) string {
	for _, r := range snap.RuleSets {
		if r.ID == id {
			return r.Name
		}
	}
	return ""
}

// clientRules 把额外规则交给渲染：规则集 ID 换成名称，目标原样交给渲染（家里和被去掉的分组由渲染换名）。
func clientRules(snap model.Snapshot, rules []Rule) []kernel.ClientRule {
	out := make([]kernel.ClientRule, 0, len(rules))
	for _, r := range rules {
		value := strings.TrimSpace(r.Value)
		if r.Type == model.RuleRuleSet {
			value = ruleSetName(snap, value)
		}
		out = append(out, kernel.ClientRule{Type: r.Type, Value: value, Target: r.Target, NoResolve: r.NoResolve, Note: r.Note})
	}
	return out
}

func decodeRules(s string) ([]Rule, error) {
	out := []Rule{}
	if s == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, fmt.Errorf("导出链接的额外规则格式损坏：%w", err)
	}
	return out, nil
}

func encodeRules(rules []Rule) string {
	if rules == nil {
		rules = []Rule{}
	}
	b, _ := json.Marshal(rules)
	return string(b)
}
