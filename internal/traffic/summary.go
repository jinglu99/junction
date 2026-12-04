package traffic

import (
	"sort"
	"strings"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// namePrefix 标记配置里找不到的分组（GLOBAL 等内核自带的分组），按名称记。
const namePrefix = "name:"

// Resolver 按已应用配置里的分组把名称换成 ID；找不到的按名称记。
func Resolver(groups []model.Group) Resolve {
	ids := make(map[string]string, len(groups))
	for _, g := range groups {
		ids[g.Name] = g.ID
	}
	return func(name string) (string, string) {
		if id, ok := ids[name]; ok {
			return id, name
		}
		return namePrefix + name, name
	}
}

type Usage struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
}

type GroupUsage struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Usage
	Removed bool `json:"removed,omitempty"` // 分组已经不在配置里了
}

type Summary struct {
	Total     Usage        `json:"total"`
	Ungrouped Usage        `json:"ungrouped"`
	Groups    []GroupUsage `json:"groups"`
}

// Summarize 把按天的记录汇总成每个分组一行，按总流量从多到少排。current 是当前配置里的分组（ID → 名称），
// 改过名的分组显示现在的名称；不在配置里的显示最后一次记下的名称。
func Summarize(rows []store.GroupTraffic, current map[string]string) Summary {
	sum := Summary{Groups: []GroupUsage{}}
	byKey := map[string]*GroupUsage{}
	latest := map[string]string{}
	for _, r := range rows {
		switch r.Key {
		case Total:
			sum.Total.Upload += r.Upload
			sum.Total.Download += r.Download
			continue
		case Ungrouped:
			sum.Ungrouped.Upload += r.Upload
			sum.Ungrouped.Download += r.Download
			continue
		}
		g := byKey[r.Key]
		if g == nil {
			g = &GroupUsage{Key: r.Key}
			byKey[r.Key] = g
		}
		g.Upload += r.Upload
		g.Download += r.Download
		if d, ok := latest[r.Key]; !ok || r.Day >= d {
			latest[r.Key] = r.Day
			g.Name = r.Name
		}
	}
	for key, g := range byKey {
		if name, ok := current[key]; ok {
			g.Name = name
		} else if !strings.HasPrefix(key, namePrefix) {
			g.Removed = true
		}
		sum.Groups = append(sum.Groups, *g)
	}
	sort.Slice(sum.Groups, func(i, j int) bool {
		a, b := sum.Groups[i], sum.Groups[j]
		if ta, tb := a.Upload+a.Download, b.Upload+b.Download; ta != tb {
			return ta > tb
		}
		return a.Name < b.Name
	})
	return sum
}
