package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/jinglu99/junction/internal/model"
)

func findRuleSet(s model.Snapshot, id string) int {
	return slices.IndexFunc(s.RuleSets, func(x model.RuleSet) bool { return x.ID == id })
}

func (s *Server) createRuleSet(w http.ResponseWriter, r *http.Request) {
	var rs model.RuleSet
	if !decode(w, r, &rs) {
		return
	}
	rs.ID = newID("r")
	s.editReturning(w, r, map[string]any{"id": rs.ID}, func(snap *model.Snapshot) *apiError {
		snap.RuleSets = append(snap.RuleSets, rs)
		return nil
	})
}

// updateRuleSet 修改规则集；改名时同步更新规则和 DNS 国内判定里按名称的引用。
func (s *Server) updateRuleSet(w http.ResponseWriter, r *http.Request) {
	var rs model.RuleSet
	if !decode(w, r, &rs) {
		return
	}
	rs.ID = r.PathValue("id")
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := findRuleSet(*snap, rs.ID)
		if i < 0 {
			return &apiError{Code: "not_found", Message: "规则集不存在（可能已在其他页面删除），请刷新"}
		}
		if old := snap.RuleSets[i].Name; old != rs.Name {
			for j := range snap.Rules {
				if snap.Rules[j].Type == model.RuleRuleSet && snap.Rules[j].Value == old {
					snap.Rules[j].Value = rs.Name
				}
			}
			d := &snap.BaseSettings.DNS.Domestic
			for j, n := range d.RuleSets {
				if n == old {
					d.RuleSets[j] = rs.Name
				}
			}
		}
		snap.RuleSets[i] = rs
		return nil
	})
}

func (s *Server) deleteRuleSet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := findRuleSet(*snap, id)
		if i < 0 {
			return &apiError{Code: "not_found", Message: "规则集不存在（可能已在其他页面删除），请刷新"}
		}
		name := snap.RuleSets[i].Name
		n := 0
		for _, x := range snap.Rules {
			if x.Type == model.RuleRuleSet && x.Value == name {
				n++
			}
		}
		if n > 0 {
			return &apiError{Code: "invalid", Message: fmt.Sprintf("该规则集仍被 %d 条规则引用，请先删除或修改这些规则", n)}
		}
		if slices.Contains(snap.BaseSettings.DNS.Domestic.RuleSets, name) {
			return &apiError{Code: "invalid", Message: "该规则集被「高级 › DNS › 国内域名判定」引用，请先在那里移除"}
		}
		snap.RuleSets = slices.Delete(snap.RuleSets, i, i+1)
		return nil
	})
}

// ruleSetStatus 按规则集 ID 返回内核里的条目数和更新时间（只有已应用的规则集）。
func (s *Server) ruleSetStatus(w http.ResponseWriter, r *http.Request) {
	applied, _, ok, err := s.appliedSnapshot(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	out := map[string]any{}
	appliedIDs := []string{}
	for _, x := range applied.RuleSets {
		appliedIDs = append(appliedIDs, x.ID)
	}
	kernelErr := ""
	if ok && len(applied.RuleSets) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		info, err := s.Applier.Kernel.RuleSets(ctx)
		cancel()
		if err != nil {
			kernelErr = "无法读取内核里的规则集状态：" + err.Error()
		}
		for _, x := range applied.RuleSets {
			if i, ok := info[x.Name]; ok {
				out[x.ID] = i
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ruleSets": out, "applied": appliedIDs, "kernelError": kernelErr})
}

func (s *Server) refreshRuleSet(w http.ResponseWriter, r *http.Request) {
	applied, _, ok, err := s.appliedSnapshot(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	i := -1
	if ok {
		i = findRuleSet(applied, r.PathValue("id"))
	}
	if i < 0 || applied.RuleSets[i].Kind != model.KindRemote {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "只有已应用的远程规则集可以立即更新", nil)
		return
	}
	name := applied.RuleSets[i].Name
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.Applier.Kernel.RefreshRuleSet(ctx, name); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "拉取失败，内核继续使用本地缓存：" + err.Error()})
		return
	}
	msg := "已更新"
	if info, err := s.Applier.Kernel.RuleSets(ctx); err == nil {
		msg = fmt.Sprintf("已更新，%d 条", info[name].Rules)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}
