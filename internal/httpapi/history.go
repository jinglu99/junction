package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

func (s *Server) listRevisions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Revisions(r.Context(), 200)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// revision 读路径里的版本；不存在时写 404 并返回 false。
func (s *Server) revision(w http.ResponseWriter, ctx context.Context, raw string) (store.Revision, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err == nil {
		rev, err := s.Store.Revision(ctx, id)
		if err == nil {
			return rev, true
		}
		if !errors.Is(err, store.ErrNotFound) {
			s.internal(w, err)
			return store.Revision{}, false
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "版本不存在", nil)
	return store.Revision{}, false
}

// revisionDetail 返回版本信息和打码后的完整配置（按当前内核重新渲染，不返回含真实地址的原始配置）。
func (s *Server) revisionDetail(w http.ResponseWriter, r *http.Request) {
	rev, ok := s.revision(w, r.Context(), r.PathValue("id"))
	if !ok {
		return
	}
	opt := s.Applier.Render
	opt.Mask = true
	config := ""
	if res, err := s.Applier.Kernel.Render(rev.Snapshot, opt); err != nil {
		config = "# 渲染失败：" + err.Error()
	} else {
		config = string(res.Config)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": rev.ID, "createdAt": rev.CreatedAt, "message": rev.Message, "kernel": rev.Kernel,
		"counts": map[string]int{"rules": len(rev.Snapshot.Rules), "groups": len(rev.Snapshot.Groups), "subscriptions": len(rev.Snapshot.Subscriptions)},
		"config": config,
	})
}

// revisionDiff 返回从 base 版本到该版本的条目差异；没有 base 时与空配置比较。
func (s *Server) revisionDiff(w http.ResponseWriter, r *http.Request) {
	rev, ok := s.revision(w, r.Context(), r.PathValue("id"))
	if !ok {
		return
	}
	var from model.Snapshot
	if b := r.URL.Query().Get("base"); b != "" {
		base, ok := s.revision(w, r.Context(), b)
		if !ok {
			return
		}
		from = base.Snapshot
	}
	d := model.Diff(from, rev.Snapshot)
	if d == nil {
		d = []model.DiffItem{}
	}
	writeJSON(w, http.StatusOK, d)
}

// restoreRevision 回滚：把版本快照载入工作副本后应用，生成新版本（历史保持线性）；应用没成功时恢复原来的草稿。
func (s *Server) restoreRevision(w http.ResponseWriter, r *http.Request) {
	ver, ok := ifMatch(w, r)
	if !ok {
		return
	}
	rev, ok := s.revision(w, r.Context(), r.PathValue("id"))
	if !ok {
		return
	}
	before, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	if before.Version != ver {
		s.storeError(w, store.ErrConflict)
		return
	}
	nv, err := s.Store.SaveWorking(r.Context(), rev.Snapshot, ver)
	if err != nil {
		s.storeError(w, err)
		return
	}
	s.streamApply(w, r, fmt.Sprintf("回滚到 #%d", rev.ID), func(ok bool) {
		if !ok {
			// 只有在这期间没人改过草稿时才恢复，避免覆盖别的页面的修改
			s.Store.SaveWorking(context.WithoutCancel(r.Context()), before.Snapshot, nv)
		}
	})
}
