// Package check 做保存时的结构检查：明显错误当场拒绝，完整校验留给内核。
package check

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jinglu99/junction/internal/model"
)

type finding struct {
	// key 标识“哪个条目的哪类错误”，用于判断是否新引入；不含序号，插入或移动规则不会改变它。
	key string
	err model.ValidationError
}

// Check 返回快照中的全部结构错误。
func Check(s model.Snapshot) []model.ValidationError {
	return errs(findings(s))
}

// Introduced 返回 after 中有、before 中没有的错误。已有错误不阻塞新的修改。
func Introduced(before, after model.Snapshot) []model.ValidationError {
	old := map[string]bool{}
	for _, f := range findings(before) {
		old[f.key] = true
	}
	var out []finding
	for _, f := range findings(after) {
		if !old[f.key] {
			out = append(out, f)
		}
	}
	return errs(out)
}

func errs(fs []finding) []model.ValidationError {
	var out []model.ValidationError
	for _, f := range fs {
		out = append(out, f.err)
	}
	return out
}

func findings(s model.Snapshot) []finding {
	n := model.Normalize(s)
	return slices.Concat(ruleFindings(n), groupFindings(n), subscriptionFindings(n), ruleSetFindings(n), baseFindings(n), rawFindings(n), inboundFindings(n))
}

// 只检查启用的规则：停用的规则不会渲染进配置。序号是规则在页面上的位置（含停用的）。
func ruleFindings(s model.Snapshot) []finding {
	groups := map[string]bool{}
	for _, g := range s.Groups {
		groups[g.ID] = true
	}
	ruleSets := map[string]bool{}
	for _, r := range s.RuleSets {
		ruleSets[r.Name] = true
	}

	var out []finding
	add := func(r model.Rule, code, msg string) {
		out = append(out, finding{
			key: "rule|" + r.ID + "|" + code,
			err: model.ValidationError{Entity: model.ValidateRule, ID: r.ID, Message: msg},
		})
	}

	var last *model.Rule
	for i, r := range s.Rules {
		if !r.Enabled {
			continue
		}
		n := i + 1
		if !slices.Contains(model.RuleTypes, r.Type) {
			add(r, "type|"+string(r.Type), fmt.Sprintf("第 %d 条规则的类型「%s」不支持", n, r.Type))
			continue
		}
		if !model.IsBuiltin(r.Target) && !groups[r.Target] {
			add(r, "target|"+r.Target, fmt.Sprintf("第 %d 条规则的目标分组不存在", n))
		}
		if r.Type != model.RuleMatch && strings.TrimSpace(r.Value) == "" {
			add(r, "empty-value", fmt.Sprintf("第 %d 条规则的值不能为空", n))
		}
		if r.Type == model.RuleRuleSet && strings.TrimSpace(r.Value) != "" && !ruleSets[r.Value] {
			add(r, "ruleset|"+r.Value, fmt.Sprintf("第 %d 条规则引用的规则集「%s」不存在", n, r.Value))
		}
		if last != nil && last.Type == model.RuleMatch {
			add(*last, "match-not-last", fmt.Sprintf("第 %d 条规则：MATCH 必须是最后一条启用的规则", indexOf(s, last.ID)))
		}
		last = &s.Rules[i]
	}
	if last != nil && last.Type != model.RuleMatch {
		out = append(out, finding{
			key: "rule||final-not-match",
			err: model.ValidationError{Entity: model.ValidateRule, Message: "最后一条启用的规则必须是 MATCH"},
		})
	}
	return out
}

func indexOf(s model.Snapshot, id string) int {
	return slices.IndexFunc(s.Rules, func(r model.Rule) bool { return r.ID == id }) + 1
}
