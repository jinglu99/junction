package check

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/dlclark/regexp2"

	"github.com/jinglu99/junction/internal/model"
)

var groupTypes = []model.GroupType{model.GroupSelect, model.GroupURLTest, model.GroupFallback, model.GroupLoadBalance}

// 分组名不能与内核内置的出站或特殊分组重名。
var reservedNames = map[string]bool{"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true, "COMPATIBLE": true, "GLOBAL": true}

// validFilter 按内核同款的 regexp2 语法校验（mihomo 用反引号分隔多条）；非法正则会让内核 panic，必须在保存时拦住。
func validFilter(f string) error {
	for _, part := range strings.Split(f, "`") {
		if _, err := regexp2.Compile(part, regexp2.None); err != nil {
			return err
		}
	}
	return nil
}

func groupFindings(s model.Snapshot) []finding {
	subs := map[string]bool{}
	for _, x := range s.Subscriptions {
		subs[x.ID] = true
	}
	groups := map[string]bool{}
	names := map[string]int{}
	for _, g := range s.Groups {
		groups[g.ID] = true
		names[g.Name]++
	}
	var out []finding
	for _, g := range s.Groups {
		add := func(code, msg string) {
			out = append(out, finding{key: "group|" + g.ID + "|" + code,
				err: model.ValidationError{Entity: model.ValidateGroup, ID: g.ID, Message: fmt.Sprintf("分组「%s」：%s", g.Name, msg)}})
		}
		switch {
		case strings.TrimSpace(g.Name) == "":
			add("name-empty", "名称不能为空")
		case reservedNames[strings.ToUpper(g.Name)]:
			add("name-reserved", "名称与内核内置的出站重名")
		case names[g.Name] > 1:
			add("name-dup", "名称重复")
		}
		if !slices.Contains(groupTypes, g.Type) {
			add("type|"+string(g.Type), fmt.Sprintf("类型「%s」不支持", g.Type))
		}
		for _, m := range g.Members {
			switch {
			case m == g.ID:
				add("member-self", "不能把自己作为成员")
			case !model.IsBuiltin(m) && !groups[m]:
				add("member|"+m, "成员中有已删除的分组")
			}
		}
		for _, p := range g.Providers {
			if !subs[p] {
				add("provider|"+p, "引用的订阅不存在")
			}
		}
		if len(g.Members) == 0 && len(g.Providers) == 0 {
			add("empty", "没有成员也没有订阅，至少选一个")
		}
		if err := validFilter(g.Filter); g.Filter != "" && err != nil {
			add("filter", "节点筛选不是合法的正则："+err.Error())
		}
		if err := validFilter(g.ExcludeFilter); g.ExcludeFilter != "" && err != nil {
			add("exclude-filter", "排除筛选不是合法的正则："+err.Error())
		}
		if g.Type != model.GroupSelect && g.TestURL != "" {
			if u, err := url.Parse(g.TestURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				add("test-url", "测速地址必须是 http(s) 地址")
			}
		}
		if g.TestInterval < 0 || g.Tolerance < 0 {
			add("test-params", "测速间隔和容差不能是负数")
		}
	}
	return out
}
