package check

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/jinglu99/junction/internal/model"
)

func subscriptionFindings(s model.Snapshot) []finding {
	groups := map[string]bool{}
	for _, g := range s.Groups {
		groups[g.ID] = true
	}
	names := map[string]int{}
	for _, x := range s.Subscriptions {
		names[x.Name]++
	}
	var out []finding
	for _, x := range s.Subscriptions {
		add := func(code, msg string) {
			out = append(out, finding{key: "subscription|" + x.ID + "|" + code,
				err: model.ValidationError{Entity: model.ValidateSubscription, ID: x.ID, Message: fmt.Sprintf("订阅「%s」：%s", x.Name, msg)}})
		}
		switch {
		case strings.TrimSpace(x.Name) == "":
			add("name-empty", "名称不能为空")
		case names[x.Name] > 1:
			add("name-dup", "名称重复")
		}
		if u, err := url.Parse(x.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			add("url", "地址必须是 http(s) 地址")
		}
		if x.Interval < 0 {
			add("interval", "更新间隔不能是负数")
		}
		if x.Filter != "" {
			if err := validFilter(x.Filter); err != nil {
				add("filter", "节点筛选不是合法的正则："+err.Error())
			}
		}
		if x.ViaGroup != "" && !groups[x.ViaGroup] {
			add("via-group|"+x.ViaGroup, "拉取分组不存在")
		}
	}
	return out
}
