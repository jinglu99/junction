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
const HomeTarget = "HOME"

const (
	maxRules     = 200
	maxNoteRunes = 100
)

// ErrRules 表示导出链接的额外规则或兜底目标不可用。
var ErrRules = errors.New("导出分流设置有误")

// Rule 是导出链接的一条额外规则（决策 D59），排在主规则前面。
// Target 存分组 ID、DIRECT、REJECT 或 HOME；RULE-SET 的 Value 存规则集 ID。
type Rule struct {
	Type      model.RuleType `json:"type"`
	Value     string         `json:"value"`
	Target    string         `json:"target"`
	NoResolve bool           `json:"noResolve"`
	Note      string         `json:"note"`
}

// CheckRules 按快照检查额外规则和兜底目标；viaHome 表示链接经家里的入站上网（才能选 HOME）。
func CheckRules(snap model.Snapshot, rules []Rule, matchTarget string, viaHome bool) error {
	if len(rules) > maxRules {
		return fmt.Errorf("%w：额外规则最多 %d 条", ErrRules, maxRules)
	}
	for i, r := range rules {
		n := i + 1
		if r.Type == model.RuleMatch || !slices.Contains(model.RuleTypes, r.Type) {
			return fmt.Errorf("%w：第 %d 条额外规则的类型「%s」不支持（兜底请用下方的兜底设置）", ErrRules, n, r.Type)
		}
		if strings.TrimSpace(r.Value) == "" {
			return fmt.Errorf("%w：第 %d 条额外规则的值不能为空", ErrRules, n)
		}
		if strings.ContainsAny(r.Value, ",\n") {
			return fmt.Errorf("%w：第 %d 条额外规则的值不能包含逗号或换行", ErrRules, n)
		}
		if r.Type == model.RuleRuleSet && ruleSetName(snap, r.Value) == "" {
			return fmt.Errorf("%w：第 %d 条额外规则引用的规则集不存在（可能已删除），请改选", ErrRules, n)
		}
		if utf8.RuneCountInString(r.Note) > maxNoteRunes || strings.ContainsAny(r.Note, "\n") {
			return fmt.Errorf("%w：第 %d 条额外规则的备注不超过 %d 个字符且不能换行", ErrRules, n, maxNoteRunes)
		}
		if err := checkTarget(snap, r.Target, viaHome); err != nil {
			return fmt.Errorf("%w：第 %d 条额外规则%s", ErrRules, n, err)
		}
	}
	if matchTarget != "" {
		if err := checkTarget(snap, matchTarget, viaHome); err != nil {
			return fmt.Errorf("%w：兜底%s", ErrRules, err)
		}
	}
	return nil
}

func checkTarget(snap model.Snapshot, target string, viaHome bool) error {
	switch {
	case model.IsBuiltin(target):
		return nil
	case target == HomeTarget:
		if !viaHome {
			return errors.New("的目标是“家里”，但这个链接没有选经家里上网，请改选目标")
		}
		return nil
	case slices.ContainsFunc(snap.Groups, func(g model.Group) bool { return g.ID == target }):
		return nil
	}
	return errors.New("的目标分组不存在（可能已删除），请改选")
}

func ruleSetName(snap model.Snapshot, id string) string {
	for _, r := range snap.RuleSets {
		if r.ID == id {
			return r.Name
		}
	}
	return ""
}

// clientRules 把额外规则换成名称后交给渲染；homeName 是“家里”节点名（不经家里时为空）。
func clientRules(snap model.Snapshot, rules []Rule, matchTarget, homeName string) ([]kernel.ClientRule, string) {
	name := func(target string) string {
		if target == HomeTarget {
			return homeName
		}
		return model.GroupName(snap, target)
	}
	out := make([]kernel.ClientRule, 0, len(rules))
	for _, r := range rules {
		value := strings.TrimSpace(r.Value)
		if r.Type == model.RuleRuleSet {
			value = ruleSetName(snap, value)
		}
		parts := []string{string(r.Type), value, name(r.Target)}
		if r.NoResolve && r.Type.IsIPRule() {
			parts = append(parts, "no-resolve")
		}
		out = append(out, kernel.ClientRule{Text: strings.Join(parts, ","), Note: r.Note})
	}
	if matchTarget != "" {
		matchTarget = name(matchTarget)
	}
	return out, matchTarget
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
