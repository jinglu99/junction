package check

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/subscription"
)

// ManualContent 按内核的方式解析手动订阅的内容，返回不能使用的原因；可以使用时返回空串。
func ManualContent(x model.Subscription) string {
	if strings.TrimSpace(x.Content) == "" {
		return "节点内容不能为空"
	}
	p, err := subscription.Parse([]byte(x.Content), x.Filter)
	if err != nil {
		return err.Error()
	}
	if len(p.Filtered) == 0 {
		return fmt.Sprintf("有 %d 个节点，但应用 filter 后剩 0 个", len(p.Nodes))
	}
	return ""
}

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
		switch x.Kind {
		case "":
			if u, err := url.Parse(x.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				add("url", "地址必须是 http(s) 地址")
			}
		case model.SubManual:
			// filter 本身不合法时下面单独报，这里不重复
			if msg := ManualContent(x); msg != "" && (x.Filter == "" || validFilter(x.Filter) == nil) {
				add("content", msg)
			}
		default:
			add("kind", "未知的订阅来源 "+string(x.Kind))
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
		switch {
		case x.DialerGroup == "":
		case !groups[x.DialerGroup]:
			add("dialer-group|"+x.DialerGroup, "前置分组已被删除，请重新选择或清空前置代理")
		case model.GroupUsesSub(s, x.DialerGroup, x.ID):
			add("dialer-loop|"+x.DialerGroup, fmt.Sprintf("前置分组「%s」包含本订阅的节点，会形成循环", model.GroupName(s, x.DialerGroup)))
		}
	}
	return out
}
