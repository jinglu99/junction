package httpapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/check"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/mask"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/subscription"
)

// probeTTL 内预检通过的内容可以直接用于保存，不用再拉一次。
const probeTTL = 30 * time.Minute

type probeCache struct {
	mu sync.Mutex
	m  map[string]probed
}

type probed struct {
	content []byte
	at      time.Time
}

func (c *probeCache) put(url string, content []byte, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]probed{}
	}
	for k, v := range c.m {
		if now.Sub(v.at) > probeTTL {
			delete(c.m, k)
		}
	}
	c.m[url] = probed{content, now}
}

func (c *probeCache) get(url string, now time.Time) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.m[url]
	if !ok || now.Sub(p.at) > probeTTL {
		return nil, false
	}
	return p.content, true
}

// ua 与运行中的内核一致：原始覆盖设置了 global-ua 时用它，否则是 mihomo 默认的 clash.meta/<版本>。
func (s *Server) ua(ctx context.Context) string {
	if applied, _, ok, err := s.appliedSnapshot(ctx); err == nil && ok {
		if root, err := check.ParseMihomoOverride(applied.RawOverrides.Mihomo); err == nil && root != nil {
			for i := 0; i+1 < len(root.Content); i += 2 {
				if root.Content[i].Value == "global-ua" && root.Content[i+1].Value != "" {
					return root.Content[i+1].Value
				}
			}
		}
	}
	if s.KernelVersion != nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if v, err := s.KernelVersion(ctx); err == nil {
			return "clash.meta/" + v
		}
	}
	return "clash.meta"
}

// proxyAddr 是经分组拉取时使用的内核代理端口（按正在运行的配置）。
func (s *Server) proxyAddr(ctx context.Context, working model.Snapshot) string {
	port := working.BaseSettings.MixedPort
	if applied, _, ok, err := s.appliedSnapshot(ctx); err == nil && ok {
		port = applied.BaseSettings.MixedPort
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

type subscriptionBody struct {
	model.Subscription
	ID string `json:"id"`
}

func findSub(s model.Snapshot, id string) int {
	return slices.IndexFunc(s.Subscriptions, func(x model.Subscription) bool { return x.ID == id })
}

func (s *Server) testSubscription(w http.ResponseWriter, r *http.Request) {
	var body subscriptionBody
	if !decode(w, r, &body) {
		return
	}
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	u := body.URL
	if i := findSub(wk.Snapshot, body.ID); i >= 0 && (u == "" || u == mask.URL(wk.Snapshot.Subscriptions[i].URL)) {
		u = wk.Snapshot.Subscriptions[i].URL
	}
	if body.ViaGroup != "" && !slices.ContainsFunc(wk.Snapshot.Groups, func(g model.Group) bool { return g.ID == body.ViaGroup }) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "拉取分组不存在", nil)
		return
	}
	f := &subscription.Fetcher{Dialer: s.Dialer, ProxyAddr: s.proxyAddr(r.Context(), wk.Snapshot)}
	res := f.Probe(r.Context(), u, body.Filter, s.ua(r.Context()), body.ViaGroup != "")
	if res.OK {
		s.probes.put(u, res.Content, s.now())
	}
	writeJSON(w, http.StatusOK, res)
}

// stageFor 取地址最近一次预检通过的内容，按当前 filter 统计节点数后暂存到订阅 ID 下。
func (s *Server) stageFor(ctx context.Context, sub model.Subscription) *apiError {
	content, ok := s.probes.get(sub.URL, s.now())
	if !ok {
		return &apiError{Code: "invalid", Message: "新地址还没有通过预检（或预检已过期），请先点「测试」"}
	}
	p, err := subscription.Parse(content, sub.Filter)
	if err != nil {
		return &apiError{Code: "invalid", Message: err.Error()}
	}
	if len(p.Filtered) == 0 {
		return &apiError{Code: "invalid", Message: fmt.Sprintf("订阅有 %d 个节点，但应用 filter 后剩 0 个", len(p.Nodes))}
	}
	if err := s.Store.Stage(ctx, store.Staged{SubscriptionID: sub.ID, URL: sub.URL, Content: content,
		FilteredCount: len(p.Filtered), FetchedAt: s.now().UnixMilli()}); err != nil {
		return &apiError{Code: "internal", Message: err.Error()}
	}
	return nil
}

func (s *Server) createSubscription(w http.ResponseWriter, r *http.Request) {
	var body subscriptionBody
	if !decode(w, r, &body) {
		return
	}
	sub := body.Subscription
	sub.ID = newID("s")
	s.editReturning(w, r, map[string]any{"id": sub.ID}, func(snap *model.Snapshot) *apiError {
		if e := s.stageFor(r.Context(), sub); e != nil {
			return e
		}
		snap.Subscriptions = append(snap.Subscriptions, sub)
		return nil
	})
}

func (s *Server) updateSubscription(w http.ResponseWriter, r *http.Request) {
	var body subscriptionBody
	if !decode(w, r, &body) {
		return
	}
	sub := body.Subscription
	sub.ID = r.PathValue("id")
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := findSub(*snap, sub.ID)
		if i < 0 {
			return &apiError{Code: "not_found", Message: "订阅不存在（可能已在其他页面删除），请刷新"}
		}
		old := snap.Subscriptions[i]
		// 页面上的地址是打码的；没改地址时会原样提交打码后的值
		if sub.URL == "" || sub.URL == mask.URL(old.URL) {
			sub.URL = old.URL
		}
		if sub.URL != old.URL {
			if e := s.stageFor(r.Context(), sub); e != nil {
				return e
			}
		}
		snap.Subscriptions[i] = sub
		return nil
	})
}

func (s *Server) deleteSubscription(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := findSub(*snap, id)
		if i < 0 {
			return &apiError{Code: "not_found", Message: "订阅不存在（可能已在其他页面删除），请刷新"}
		}
		var refs []string
		for _, g := range snap.Groups {
			if slices.Contains(g.Providers, id) {
				refs = append(refs, fmt.Sprintf("分组「%s」", g.Name))
			}
		}
		if len(refs) > 0 {
			return &apiError{Code: "invalid", Message: "该订阅仍被 " + strings.Join(refs, "、") + " 引用，请先从分组中移除"}
		}
		snap.Subscriptions = slices.Delete(snap.Subscriptions, i, i+1)
		snap.NodeRegions = slices.DeleteFunc(snap.NodeRegions, func(n model.NodeRegion) bool { return n.SubscriptionID == id })
		s.Store.Unstage(r.Context(), id)
		return nil
	})
}

// revealURL 返回真实地址；页面上先二次确认再调用。
func (s *Server) revealURL(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	i := findSub(wk.Snapshot, r.PathValue("id"))
	if i < 0 {
		writeError(w, http.StatusNotFound, "not_found", "订阅不存在", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": wk.Snapshot.Subscriptions[i].URL})
}

type subStatus struct {
	Pending string                   `json:"pending,omitempty"` // new：新增待应用；url：地址已修改待应用
	Kernel  *kernel.SubscriptionInfo `json:"kernel,omitempty"`  // 已应用的订阅在内核里的状态
	Staged  *stagedInfo              `json:"staged,omitempty"`  // 待应用的预检内容
}

type stagedInfo struct {
	FilteredCount int   `json:"filteredCount"`
	FetchedAt     int64 `json:"fetchedAt"`
}

// subscriptionStatus 按订阅 ID 返回内核状态（节点数、流量、到期）和待应用的预检信息。
func (s *Server) subscriptionStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]*subStatus{}
	get := func(id string) *subStatus {
		if out[id] == nil {
			out[id] = &subStatus{}
		}
		return out[id]
	}
	staged, err := s.Store.StagedAll(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	for id, st := range staged {
		get(id).Staged = &stagedInfo{FilteredCount: st.FilteredCount, FetchedAt: st.FetchedAt}
	}
	kernelErr := ""
	applied, _, ok, err := s.appliedSnapshot(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	if wk, err := s.Store.Working(r.Context()); err == nil {
		for _, x := range wk.Snapshot.Subscriptions {
			switch i := findSub(applied, x.ID); {
			case i < 0:
				get(x.ID).Pending = "new"
			case applied.Subscriptions[i].URL != x.URL:
				get(x.ID).Pending = "url"
			}
		}
	}
	if ok && len(applied.Subscriptions) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		info, err := s.Applier.Kernel.Subscriptions(ctx)
		cancel()
		if err != nil {
			kernelErr = "无法读取内核里的订阅状态：" + err.Error()
		}
		for _, x := range applied.Subscriptions {
			if i, ok := info[x.Name]; ok {
				get(x.ID).Kernel = &i
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": out, "kernelError": kernelErr})
}

func (s *Server) refreshSubscription(w http.ResponseWriter, r *http.Request) {
	applied, _, ok, err := s.appliedSnapshot(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	i := -1
	if ok {
		i = findSub(applied, r.PathValue("id"))
	}
	if i < 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "该订阅尚未应用，请先应用后再更新", nil)
		return
	}
	name := applied.Subscriptions[i].Name
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.Applier.Kernel.RefreshSubscription(ctx, name); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "拉取失败，内核继续使用本地缓存的旧节点：" + err.Error()})
		return
	}
	info, err := s.Applier.Kernel.Subscriptions(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "已更新"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("已更新，%d 个节点", info[name].Nodes)})
}
