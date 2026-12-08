package apply

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jinglu99/junction/internal/atomicfile"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// cacheBackup 记录被覆盖前的订阅缓存，应用失败时恢复。
type cacheBackup []struct {
	path string
	old  []byte // nil 表示原来没有这个文件
}

func (b cacheBackup) restore() {
	for _, x := range b {
		if x.old == nil {
			os.Remove(x.path)
		} else {
			atomicfile.WriteFile(x.path, x.old, 0o600)
		}
	}
}

// writeCache 把通过预检的订阅内容和启用的手动订阅内容写进内核的订阅缓存，热加载后立即有节点、不用等内核联网拉取。
// 远程订阅只写地址与暂存时一致的；返回本次用到的暂存。
// 来源（地址，或改成了手动）相对已应用版本变了却没有新内容（例如回滚）时删掉旧缓存，否则内核会继续用旧来源的节点。
func writeCache(k kernel.Adapter, snap, prev model.Snapshot, all map[string]store.Staged) (map[string]store.Staged, cacheBackup, error) {
	used := map[string]store.Staged{}
	var backup cacheBackup
	source := func(x model.Subscription) string {
		if x.Manual() {
			return "\x00manual"
		}
		return x.URL
	}
	prevSrc := map[string]string{}
	for _, x := range prev.Subscriptions {
		prevSrc[x.ID] = source(x)
	}
	for _, sub := range snap.Subscriptions {
		st, ok := all[sub.ID]
		staged := !sub.Manual() && ok && sub.Enabled && st.URL == sub.URL
		manual := sub.Manual() && sub.Enabled
		stale := !staged && !manual && prevSrc[sub.ID] != "" && prevSrc[sub.ID] != source(sub)
		if !staged && !manual && !stale {
			continue
		}
		path := k.SubscriptionCache(sub.ID)
		old, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			backup.restore()
			return nil, nil, fmt.Errorf("读取订阅缓存 %s：%w", path, err)
		}
		if stale {
			if old != nil {
				if err := os.Remove(path); err != nil {
					backup.restore()
					return nil, nil, fmt.Errorf("删除订阅「%s」的旧缓存：%w", sub.Name, err)
				}
				backup = append(backup, struct {
					path string
					old  []byte
				}{path, old})
			}
			continue
		}
		content := st.Content
		if manual {
			content = []byte(sub.Content)
			if old != nil && bytes.Equal(old, content) {
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			backup.restore()
			return nil, nil, fmt.Errorf("创建订阅缓存目录：%w", err)
		}
		if err := atomicfile.WriteFile(path, content, 0o600); err != nil {
			backup.restore()
			return nil, nil, fmt.Errorf("写入订阅「%s」的缓存：%w", sub.Name, err)
		}
		backup = append(backup, struct {
			path string
			old  []byte
		}{path, old})
		if staged {
			used[sub.ID] = st
		}
	}
	return used, backup, nil
}

// cleanup 删除已用掉的暂存，以及已删除的订阅 / 规则集的缓存文件（失败不影响应用结果）。
func (a *Applier) cleanup(ctx context.Context, prev model.Snapshot, hasPrev bool, snap model.Snapshot, used map[string]store.Staged) {
	var ids []string
	for id := range used {
		ids = append(ids, id)
	}
	if len(ids) > 0 {
		a.Store.Unstage(ctx, ids...)
	}
	if !hasPrev {
		return
	}
	keep := map[string]bool{}
	for _, s := range snap.Subscriptions {
		keep[s.ID] = true
	}
	for _, s := range prev.Subscriptions {
		if !keep[s.ID] {
			os.Remove(a.Kernel.SubscriptionCache(s.ID))
		}
	}
	// 远程规则集：删除了，或换了格式（扩展名变化）时删掉旧缓存
	now := map[string]string{}
	for _, r := range snap.RuleSets {
		now[r.ID], _ = a.Kernel.RuleSetCache(r)
	}
	for _, r := range prev.RuleSets {
		if old, _ := a.Kernel.RuleSetCache(r); old != "" && now[r.ID] != old {
			os.Remove(old)
		}
	}
}

// checkSubscriptions 让内核重新拉取本次更换地址的订阅，并与预检的节点数核对（决策 D11：只提示，不自动回滚）。
func (a *Applier) checkSubscriptions(ctx context.Context, snap model.Snapshot, used map[string]store.Staged, prev model.Snapshot, prevID int64, hasPrev bool) []Notice {
	var out []Notice
	for _, sub := range snap.Subscriptions {
		st, ok := used[sub.ID]
		if !ok {
			continue
		}
		out = append(out, a.nodeCheck(ctx, sub, st, prevID, hasPrev))
		// 换了地址的订阅如果已经有出口地区探测生成的分组：节点名可能全变了，提示重新探测
		if hasPrev && hasRegionGroups(snap, sub.ID) {
			for _, x := range prev.Subscriptions {
				if x.ID == sub.ID && x.URL != sub.URL {
					out = append(out, Notice{Level: "info", Title: fmt.Sprintf("订阅「%s」：地址已更换，建议重新探测出口地区", sub.Name),
						Detail: "新地址的节点名可能全变了。到「配置 › 分组」点「探测出口地区」，地区分组才会跟上。"})
				}
			}
		}
	}
	return out
}

// hasRegionGroups 表示这个订阅有出口地区探测生成的分组。
func hasRegionGroups(s model.Snapshot, subID string) bool {
	return slices.ContainsFunc(s.Groups, func(g model.Group) bool { return g.Auto != "" && slices.Equal(g.Providers, []string{subID}) })
}

// nodeCheck 让内核重新拉取这个订阅，并返回节点数核对的提示（决策 D11：只提示，不自动回滚）。
func (a *Applier) nodeCheck(ctx context.Context, sub model.Subscription, st store.Staged, prevID int64, hasPrev bool) Notice {
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	err := a.Kernel.RefreshSubscription(rctx, sub.Name)
	cancel()
	if err != nil {
		return Notice{Level: "warning", Title: fmt.Sprintf("订阅「%s」：内核拉取失败，当前使用的是预检内容", sub.Name),
			Detail: "节点可以正常使用，但之后的自动更新还会失败，请检查「经分组拉取」或地址。（" + err.Error() + "）"}
	}
	info, err := a.Kernel.Subscriptions(ctx)
	if err != nil {
		return Notice{Level: "warning", Title: fmt.Sprintf("订阅「%s」：无法读取内核里的节点数", sub.Name), Detail: err.Error()}
	}
	got := info[sub.Name].Nodes
	switch {
	case got == 0:
		n := Notice{Level: "error", Title: fmt.Sprintf("订阅「%s」：内核拿到 0 个节点", sub.Name),
			Detail: "可能是 filter 写错了，或者内核拉取到的内容有问题。"}
		if hasPrev {
			n.RollbackTo = prevID
		}
		return n
	case got != st.FilteredCount:
		return Notice{Level: "warning", Title: fmt.Sprintf("订阅「%s」：预检 %d 个 / 内核 %d 个", sub.Name, st.FilteredCount, got),
			Detail: "两次拉取之间订阅内容可能有变化，一般不影响使用。"}
	default:
		return Notice{Level: "success", Title: fmt.Sprintf("订阅「%s」：%d 个节点，与预检一致", sub.Name, got)}
	}
}
