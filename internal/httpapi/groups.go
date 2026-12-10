package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/dlclark/regexp2"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/subscription"
)

func newID(prefix string) string {
	b := make([]byte, 6)
	rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

// groupRefs 列出引用了该分组的地方；被引用的分组不能删除。
func groupRefs(s model.Snapshot, id string) []string {
	var refs []string
	for _, g := range s.Groups {
		if slices.Contains(g.Members, id) {
			refs = append(refs, fmt.Sprintf("分组「%s」", g.Name))
		}
	}
	for _, r := range s.Rules {
		if r.Target == id {
			refs = append(refs, "规则 "+model.RuleText(s, r))
		}
	}
	for _, x := range s.Subscriptions {
		if x.ViaGroup == id {
			refs = append(refs, fmt.Sprintf("订阅「%s」的拉取分组", x.Name))
		}
		if x.DialerGroup == id {
			refs = append(refs, fmt.Sprintf("订阅「%s」的前置代理", x.Name))
		}
	}
	for _, x := range s.RuleSets {
		if x.ViaGroup == id {
			refs = append(refs, fmt.Sprintf("规则集「%s」的拉取分组", x.Name))
		}
	}
	for _, x := range s.Inbounds {
		if x.Exit == id {
			refs = append(refs, fmt.Sprintf("入站「%s」的出口", x.Name))
		}
	}
	return refs
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	var g model.Group
	if !decode(w, r, &g) {
		return
	}
	g.ID = newID("g")
	s.editReturning(w, r, map[string]any{"id": g.ID}, func(snap *model.Snapshot) *apiError {
		g.Order = len(snap.Groups)
		snap.Groups = append(snap.Groups, g)
		return nil
	})
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request) {
	var g model.Group
	if !decode(w, r, &g) {
		return
	}
	g.ID = r.PathValue("id")
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := slices.IndexFunc(snap.Groups, func(x model.Group) bool { return x.ID == g.ID })
		if i < 0 {
			return &apiError{Code: "not_found", Message: "分组不存在（可能已在其他页面删除），请刷新"}
		}
		g.Order = snap.Groups[i].Order
		snap.Groups[i] = g
		return nil
	})
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := slices.IndexFunc(snap.Groups, func(x model.Group) bool { return x.ID == id })
		if i < 0 {
			return &apiError{Code: "not_found", Message: "分组不存在（可能已在其他页面删除），请刷新"}
		}
		if refs := groupRefs(*snap, id); len(refs) > 0 {
			more := ""
			if len(refs) > 3 {
				more = fmt.Sprintf(" 等 %d 处", len(refs))
				refs = refs[:3]
			}
			return &apiError{Code: "invalid", Message: "该分组仍被引用：" + strings.Join(refs, "、") + more + "，请先移除引用"}
		}
		snap.Groups = slices.Delete(snap.Groups, i, i+1)
		return nil
	})
}

func (s *Server) reorderGroups(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !decode(w, r, &ids) {
		return
	}
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		if len(ids) != len(snap.Groups) {
			return &apiError{Code: "invalid", Message: "分组列表已变化，请刷新后再调整顺序"}
		}
		for i := range snap.Groups {
			n := slices.Index(ids, snap.Groups[i].ID)
			if n < 0 {
				return &apiError{Code: "invalid", Message: "分组列表已变化，请刷新后再调整顺序"}
			}
			snap.Groups[i].Order = n
		}
		return nil
	})
}

type previewNode struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Subscription string `json:"subscription"`
}

// subscriptionContent 取订阅内容：手动订阅取快照里的内容；远程订阅待应用的预检内容优先，否则读内核的缓存文件。
func (s *Server) subscriptionContent(ctx context.Context, sub model.Subscription) ([]byte, bool) {
	if sub.Manual() {
		return []byte(sub.Content), true
	}
	if staged, err := s.Store.StagedAll(ctx); err == nil {
		if st, ok := staged[sub.ID]; ok && st.URL == sub.URL {
			return st.Content, true
		}
	}
	b, err := os.ReadFile(s.Applier.Kernel.SubscriptionCache(sub.ID))
	return b, err == nil
}

// previewGroup 按订阅内容和分组的 filter / exclude-filter 计算分组里的节点（与内核同样的正则语法）。
func (s *Server) previewGroup(w http.ResponseWriter, r *http.Request) {
	var g model.Group
	if !decode(w, r, &g) {
		return
	}
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	match := func(pattern, name string) bool {
		for _, part := range strings.Split(pattern, "`") {
			re, err := regexp2.Compile(part, regexp2.None)
			if err == nil {
				if ok, _ := re.MatchString(name); ok {
					return true
				}
			}
		}
		return false
	}
	nodes := []previewNode{}
	missing := []string{}
	for _, id := range g.Providers {
		i := findSub(wk.Snapshot, id)
		if i < 0 {
			continue
		}
		sub := wk.Snapshot.Subscriptions[i]
		content, ok := s.subscriptionContent(r.Context(), sub)
		if !ok {
			missing = append(missing, sub.Name)
			continue
		}
		p, err := subscription.Parse(content, sub.Filter)
		if err != nil {
			missing = append(missing, sub.Name)
			continue
		}
		for _, n := range p.Filtered {
			if g.Filter != "" && !match(g.Filter, n.Name) {
				continue
			}
			if g.ExcludeFilter != "" && match(g.ExcludeFilter, n.Name) {
				continue
			}
			nodes = append(nodes, previewNode{n.Name, n.Type, sub.Name})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes, "missing": missing})
}
