package probe

import (
	"slices"
	"strings"
	"time"

	"github.com/dlclark/regexp2"

	"github.com/jinglu99/junction/internal/model"
)

// countryNames 是常见出口地区的中文名（ISO 3166-1 两位代码）；表里没有的直接显示代码。
var countryNames = map[string]string{
	"AR": "阿根廷", "AU": "澳大利亚", "BR": "巴西", "CA": "加拿大", "CH": "瑞士", "DE": "德国", "ES": "西班牙",
	"FI": "芬兰", "FR": "法国", "GB": "英国", "HK": "香港", "ID": "印尼", "IE": "爱尔兰", "IN": "印度",
	"IT": "意大利", "JP": "日本", "KR": "韩国", "MO": "澳门", "MY": "马来西亚", "NL": "荷兰", "PH": "菲律宾",
	"PL": "波兰", "RU": "俄罗斯", "SE": "瑞典", "SG": "新加坡", "TH": "泰国", "TR": "土耳其", "TW": "台湾",
	"US": "美国", "VN": "越南",
}

// CountryName 返回地区的中文名。
func CountryName(code string) string {
	if name, ok := countryNames[strings.ToUpper(code)]; ok {
		return name
	}
	return code
}

// Report 是一次探测写入工作副本后的情况，给页面显示。
type Report struct {
	Groups  []string `json:"groups"`  // 本次新建或更新的地区分组和兜底分组的名称
	Unknown []string `json:"unknown"` // 没探测到地区的节点
	Issues  []string `json:"issues"`  // 需要用户处理的问题（比如分组名被别的分组占用）
}

// 默认的测速参数，与分组页新建时一致。
const (
	defaultTestURL      = "https://www.gstatic.com/generate_204"
	defaultTestInterval = 300
	defaultTolerance    = 50
)

// ApplyRegions 把探测结果写进工作副本，并为这个订阅生成地区分组：
//   - 每个国家一个「订阅名-地区」分组（自动测速），filter 是这个地区的节点名列表；
//   - 另有「订阅名-未分类」兜底分组，exclude-filter 排除已归入地区分组的节点，
//     新节点和探测失败的节点自动落在它里面。
//
// 这些分组带 auto 标记。重新探测时按名称更新它们；不再有节点的地区分组，没被引用就删掉。
// 名字被不是自动生成的分组占用时不动那个分组，在 Issues 里说明。newID 给新建的分组生成 ID。
func ApplyRegions(snap *model.Snapshot, subID string, results []NodeResult, now time.Time, newID func() string) Report {
	var rep Report
	i := slices.IndexFunc(snap.Subscriptions, func(x model.Subscription) bool { return x.ID == subID })
	if i < 0 {
		rep.Issues = append(rep.Issues, "订阅不存在（可能已在其他页面删除），请刷新")
		return rep
	}
	sub := snap.Subscriptions[i]

	// 这个订阅的探测记录整体替换成这次的结果；没探测到的不记录
	snap.NodeRegions = slices.DeleteFunc(snap.NodeRegions, func(r model.NodeRegion) bool { return r.SubscriptionID == subID })
	byCountry := map[string][]string{}
	for _, r := range results {
		if r.Country == "" {
			rep.Unknown = append(rep.Unknown, r.Name)
			continue
		}
		snap.NodeRegions = append(snap.NodeRegions, model.NodeRegion{SubscriptionID: subID, NodeName: r.Name, Country: r.Country, ProbedAt: now.UnixMilli()})
		byCountry[r.Country] = append(byCountry[r.Country], r.Name)
	}
	codes := make([]string, 0, len(byCountry))
	for code, names := range byCountry {
		codes = append(codes, code)
		slices.Sort(names)
	}
	slices.Sort(codes)

	// 这个订阅自动生成的分组按名称找（记下标：后面会往列表里追加，指针会失效）；不是自动生成的同名分组不能动
	auto := map[string]int{}
	taken := map[string]bool{}
	for j := range snap.Groups {
		if g := &snap.Groups[j]; g.Auto != "" && slices.Equal(g.Providers, []string{subID}) {
			auto[g.Name] = j
		}
		taken[snap.Groups[j].Name] = true
	}
	// ours 返回自动生成的同名分组；名字被别的分组占了时返回 false
	ours := func(name, kind string) (*model.Group, bool) {
		j, ok := auto[name]
		if !ok {
			return nil, false
		}
		g := &snap.Groups[j]
		return g, g.Auto == kind
	}
	fallback := sub.Name + "-未分类"
	add := func(name string, g model.Group) {
		g.ID, g.Name, g.Order = newID(), name, len(snap.Groups)+1
		// 兜底分组排在最后：新地区分组插在它前面
		if j, ok := auto[fallback]; ok && g.Auto == "region" && snap.Groups[j].Auto == "fallback" {
			g.Order = snap.Groups[j].Order
			snap.Groups[j].Order++
		}
		snap.Groups = append(snap.Groups, g)
		taken[name] = true
	}

	var classified []string
	for _, code := range codes {
		names := byCountry[code]
		classified = append(classified, names...)
		name := sub.Name + "-" + CountryName(code)
		g, mine := ours(name, "region")
		switch {
		case mine:
			g.Filter = nameList(names)
		case taken[name]:
			rep.Issues = append(rep.Issues, "分组「"+name+"」已经存在且不是自动生成的，没有改动它")
			continue
		default:
			add(name, model.Group{Type: model.GroupURLTest, Providers: []string{subID}, Filter: nameList(names),
				TestURL: defaultTestURL, TestInterval: defaultTestInterval, Tolerance: defaultTolerance, Auto: "region"})
		}
		rep.Groups = append(rep.Groups, name)
	}
	if g, mine := ours(fallback, "fallback"); mine {
		g.ExcludeFilter = nameList(classified)
		rep.Groups = append(rep.Groups, fallback)
	} else if taken[fallback] {
		rep.Issues = append(rep.Issues, "分组「"+fallback+"」已经存在且不是自动生成的，没有改动它")
	} else {
		add(fallback, model.Group{Type: model.GroupSelect, Providers: []string{subID}, ExcludeFilter: nameList(classified), Auto: "fallback"})
		rep.Groups = append(rep.Groups, fallback)
	}

	// 不再有节点的地区分组：没被引用就删掉
	kept := snap.Groups[:0]
	for _, g := range snap.Groups {
		if _, generated := auto[g.Name]; generated && g.Auto == "region" && !slices.Contains(rep.Groups, g.Name) && !referenced(*snap, g.ID) {
			continue
		}
		kept = append(kept, g)
	}
	snap.Groups = kept
	return rep
}

// nameList 把节点名列表写成精确匹配它们的正则（regexp2 语法，内核按它筛选节点）；列表为空时返回空串。
func nameList(names []string) string {
	if len(names) == 0 {
		return ""
	}
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = regexp2.Escape(n)
	}
	return "^(" + strings.Join(parts, "|") + ")$"
}

// referenced 表示分组被其他分组的成员、规则目标或订阅 / 规则集的拉取分组引用。
func referenced(s model.Snapshot, id string) bool {
	for _, g := range s.Groups {
		if slices.Contains(g.Members, id) {
			return true
		}
	}
	for _, r := range s.Rules {
		if r.Target == id {
			return true
		}
	}
	for _, x := range s.Subscriptions {
		if x.ViaGroup == id || x.DialerGroup == id {
			return true
		}
	}
	for _, x := range s.RuleSets {
		if x.ViaGroup == id {
			return true
		}
	}
	return false
}
