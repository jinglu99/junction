package check

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/jinglu99/junction/internal/inline"
	"github.com/jinglu99/junction/internal/model"
)

var (
	behaviors     = []model.RuleSetBehavior{model.BehaviorDomain, model.BehaviorIPCIDR, model.BehaviorClassical}
	mihomoFormats = []string{"mrs", "yaml", "text"}
)

func ruleSetFindings(s model.Snapshot) []finding {
	groups := map[string]bool{}
	for _, g := range s.Groups {
		groups[g.ID] = true
	}
	names := map[string]int{}
	for _, r := range s.RuleSets {
		names[r.Name]++
	}
	var out []finding
	for _, r := range s.RuleSets {
		add := func(code, msg string, line int) {
			out = append(out, finding{key: "ruleset|" + r.ID + "|" + code,
				err: model.ValidationError{Entity: model.ValidateRuleSet, ID: r.ID, Line: line, Message: fmt.Sprintf("规则集「%s」：%s", r.Name, msg)}})
		}
		switch {
		case strings.TrimSpace(r.Name) == "":
			add("name-empty", "名称不能为空", 0)
		case strings.ContainsAny(r.Name, ","):
			add("name-comma", "名称不能包含逗号（规则里按名称引用）", 0)
		case names[r.Name] > 1:
			add("name-dup", "名称重复", 0)
		}
		if !slices.Contains(behaviors, r.Behavior) {
			add("behavior|"+string(r.Behavior), fmt.Sprintf("类型「%s」不支持", r.Behavior), 0)
			continue
		}
		switch r.Kind {
		case model.KindInline:
			for _, is := range inline.Validate(r.Behavior, r.Entries) {
				// 按条目内容区分，插入或删除行不会让已有错误变成“新错误”
				add("entry|"+entryAt(r.Entries, is.Line), is.Message, is.Line)
			}
		case model.KindRemote:
			src := r.Sources.Mihomo
			if src == nil {
				add("no-mihomo", "没有填写 mihomo 的规则集地址", 0)
				break
			}
			if u, err := url.Parse(src.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				add("url", "mihomo 规则集地址必须是 http(s) 地址", 0)
			}
			switch {
			case !slices.Contains(mihomoFormats, src.Format):
				add("format|"+src.Format, fmt.Sprintf("格式「%s」不支持，只能是 mrs、yaml 或 text", src.Format), 0)
			case src.Format == "mrs" && r.Behavior == model.BehaviorClassical:
				// mihomo -t 能通过，但运行时无法加载
				add("mrs-classical", "mrs 格式只支持 domain 和 ipcidr 类型，classical 请用 yaml 或 text", 0)
			}
			if r.Interval < 0 {
				add("interval", "更新间隔不能是负数", 0)
			}
			if r.ViaGroup != "" && !groups[r.ViaGroup] {
				add("via-group|"+r.ViaGroup, "拉取分组不存在", 0)
			}
		default:
			add("kind|"+string(r.Kind), fmt.Sprintf("来源「%s」不支持", r.Kind), 0)
		}
	}
	return out
}

func entryAt(entries []string, line int) string {
	if line < 1 || line > len(entries) {
		return ""
	}
	return strings.TrimSpace(entries[line-1])
}
