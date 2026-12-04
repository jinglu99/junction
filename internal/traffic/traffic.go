// Package traffic 按分组累计流量：定时读内核的连接列表，按每条连接两次读数之差记到它路径上的每个分组（决策 D50）。
package traffic

import (
	"sort"
	"sync"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/store"
)

// 两个特殊的键：Ungrouped 是没经过任何分组的连接（规则直接指向 DIRECT / REJECT），
// Total 是全部连接的合计（每条连接只算一次；分组之间有嵌套，各分组相加会超过它）。
const (
	Ungrouped = "_none"
	Total     = "_total"
)

// Resolve 把内核里的分组名换成统计用的键（分组 ID）和显示名称。
type Resolve func(name string) (key, display string)

// Counter 记着每条连接上次的读数和还没写进数据库的增量；并发安全。
type Counter struct {
	mu      sync.Mutex
	last    map[string][2]int64
	started bool
	pending map[[2]string]*store.GroupTraffic
}

// Observe 记下一次读数，增量算在 day 这天。第一次只记读数不计流量：
// 管理服务启动前就有的连接，之前的流量可能已经记过，宁可少记也不重复记。
func (c *Counter) Observe(day string, conns []kernel.ConnTraffic, resolve Resolve) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := make(map[string][2]int64, len(conns))
	for _, conn := range conns {
		cur := [2]int64{conn.Upload, conn.Download}
		last[conn.ID] = cur
		if !c.started {
			continue
		}
		prev := c.last[conn.ID]
		up, down := max(cur[0]-prev[0], 0), max(cur[1]-prev[1], 0)
		if up == 0 && down == 0 {
			continue
		}
		c.add(day, Total, "", up, down)
		if len(conn.Chains) < 2 {
			c.add(day, Ungrouped, "", up, down)
			continue
		}
		seen := map[string]bool{}
		for _, name := range conn.Chains[1:] {
			key, display := resolve(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			c.add(day, key, display, up, down)
		}
	}
	c.last, c.started = last, true
}

func (c *Counter) add(day, key, name string, up, down int64) {
	if c.pending == nil {
		c.pending = map[[2]string]*store.GroupTraffic{}
	}
	k := [2]string{day, key}
	r := c.pending[k]
	if r == nil {
		r = &store.GroupTraffic{Day: day, Key: key}
		c.pending[k] = r
	}
	r.Name = name
	r.Upload += up
	r.Download += down
}

// Pending 返回还没写进数据库的增量（副本，按天和键排序）。
func (c *Counter) Pending() []store.GroupTraffic {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sorted()
}

// Take 取走还没写进数据库的增量；写入失败时用 Restore 放回去。
func (c *Counter) Take() []store.GroupTraffic {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.sorted()
	c.pending = nil
	return out
}

// Restore 把没写进去的增量放回去，下次一起写。
func (c *Counter) Restore(rows []store.GroupTraffic) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range rows {
		k := [2]string{r.Day, r.Key}
		if p := c.pending[k]; p != nil {
			p.Upload += r.Upload
			p.Download += r.Download
			continue
		}
		c.add(r.Day, r.Key, r.Name, r.Upload, r.Download)
	}
}

func (c *Counter) sorted() []store.GroupTraffic {
	out := make([]store.GroupTraffic, 0, len(c.pending))
	for _, r := range c.pending {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Day != out[j].Day {
			return out[i].Day < out[j].Day
		}
		return out[i].Key < out[j].Key
	})
	return out
}
