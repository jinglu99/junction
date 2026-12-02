package check

import (
	"reflect"
	"testing"

	"github.com/jinglu99/junction/internal/model"
)

func rule(id string, t model.RuleType, value, target string) model.Rule {
	return model.Rule{ID: id, Type: t, Value: value, Target: target, Enabled: true}
}

func snap(rules ...model.Rule) model.Snapshot {
	for i := range rules {
		rules[i].Order = i
	}
	return model.Snapshot{
		Groups:   []model.Group{{ID: "g", Name: "代理"}},
		RuleSets: []model.RuleSet{{ID: "rs", Name: "cn"}},
		Rules:    rules,
	}
}

func ruleErr(id, msg string) model.ValidationError {
	return model.ValidationError{Entity: model.ValidateRule, ID: id, Message: msg}
}

var finalNotMatch = model.ValidationError{Entity: model.ValidateRule, Message: "最后一条启用的规则必须是 MATCH"}

func TestCheck(t *testing.T) {
	tests := []struct {
		name string
		s    model.Snapshot
		want []model.ValidationError
	}{
		{"合法", snap(
			rule("r1", model.RuleDomainSuffix, "a.com", "g"),
			rule("r2", model.RuleRuleSet, "cn", "DIRECT"),
			rule("r3", model.RuleMatch, "", "REJECT"),
		), nil},
		{"没有规则", snap(), nil},
		{"不支持的类型", snap(
			rule("r1", "AND", "x", "g"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则的类型「AND」不支持")}},
		{"目标分组不存在", snap(
			rule("r1", model.RuleDomain, "a.com", "g-gone"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则的目标分组不存在")}},
		{"值为空或只有空白", snap(
			rule("r1", model.RuleDomain, "  ", "g"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则的值不能为空")}},
		{"规则集不存在", snap(
			rule("r1", model.RuleRuleSet, "gfw", "g"),
			rule("r2", model.RuleMatch, "", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则引用的规则集「gfw」不存在")}},
		{"MATCH 不在最后", snap(
			rule("r1", model.RuleMatch, "", "g"),
			rule("r2", model.RuleDomain, "a.com", "g"),
			rule("r3", model.RuleDomain, "b.com", "g"),
		), []model.ValidationError{ruleErr("r1", "第 1 条规则：MATCH 必须是最后一条启用的规则"), finalNotMatch}},
		{"最后不是 MATCH", snap(
			rule("r1", model.RuleDomain, "a.com", "g"),
		), []model.ValidationError{finalNotMatch}},
		{"停用的规则不检查，序号仍按页面位置", func() model.Snapshot {
			s := snap(
				rule("r1", model.RuleDomain, "", "g-gone"),
				rule("r2", model.RuleDomain, "", "g"),
				rule("r3", model.RuleMatch, "", "g"),
				rule("r4", model.RuleDomain, "a.com", "g"),
			)
			s.Rules[0].Enabled = false
			s.Rules[3].Enabled = false
			return s
		}(), []model.ValidationError{ruleErr("r2", "第 2 条规则的值不能为空")}},
		{"按 order 而不是数组顺序", func() model.Snapshot {
			s := snap(
				rule("r1", model.RuleMatch, "", "g"),
				rule("r2", model.RuleDomain, "a.com", "g"),
			)
			s.Rules[0].Order, s.Rules[1].Order = 9, 1
			return s
		}(), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Check(tt.s); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Check() =\n%+v\n期望\n%+v", got, tt.want)
			}
		})
	}
}

func TestIntroduced(t *testing.T) {
	// 已有一个错误：r1 的目标分组不存在
	before := snap(
		rule("r1", model.RuleDomain, "a.com", "g-gone"),
		rule("r2", model.RuleMatch, "", "g"),
	)
	tests := []struct {
		name   string
		mutate func(s *model.Snapshot)
		want   []model.ValidationError
	}{
		{"不相关的修改不受已有错误影响", func(s *model.Snapshot) {
			s.Rules = append([]model.Rule{rule("r0", model.RuleDomain, "b.com", "g")}, s.Rules...)
			for i := range s.Rules {
				s.Rules[i].Order = i
			}
		}, nil},
		{"修改出错条目的其他字段也放行", func(s *model.Snapshot) { s.Rules[0].Value = "c.com" }, nil},
		{"修好已有错误", func(s *model.Snapshot) { s.Rules[0].Target = "g" }, nil},
		{"目标换成另一个不存在的分组算新错误", func(s *model.Snapshot) { s.Rules[0].Target = "g-other" },
			[]model.ValidationError{ruleErr("r1", "第 1 条规则的目标分组不存在")}},
		{"新增空值规则", func(s *model.Snapshot) {
			s.Rules = append([]model.Rule{rule("r0", model.RuleDomain, "", "g")}, s.Rules...)
			for i := range s.Rules {
				s.Rules[i].Order = i
			}
		}, []model.ValidationError{ruleErr("r0", "第 1 条规则的值不能为空")}},
		{"在 MATCH 后面追加规则", func(s *model.Snapshot) {
			s.Rules = append(s.Rules, model.Rule{ID: "r3", Order: 2, Type: model.RuleDomain, Value: "x.com", Target: "g", Enabled: true})
		}, []model.ValidationError{ruleErr("r2", "第 2 条规则：MATCH 必须是最后一条启用的规则"), finalNotMatch}},
		{"删除规则集导致引用失效", func(s *model.Snapshot) {
			s.Rules[0] = model.Rule{ID: "r1", Order: 0, Type: model.RuleRuleSet, Value: "cn", Target: "g-gone", Enabled: true}
			s.RuleSets = nil
		}, []model.ValidationError{ruleErr("r1", "第 1 条规则引用的规则集「cn」不存在")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after := snap(before.Rules...)
			after.Rules = append([]model.Rule(nil), before.Rules...)
			tt.mutate(&after)
			if got := Introduced(before, after); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Introduced() =\n%+v\n期望\n%+v", got, tt.want)
			}
		})
	}
}
