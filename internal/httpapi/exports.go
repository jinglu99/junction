package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/jinglu99/junction/internal/export"
	"github.com/jinglu99/junction/internal/mask"
	"github.com/jinglu99/junction/internal/store"
)

func (s *Server) exports() *export.Manager {
	s.exportsOnce.Do(func() {
		s.exportsMgr = &export.Manager{Store: s.Store, Now: s.now, SubscriptionCache: func(id string) string {
			return s.Applier.Kernel.SubscriptionCache(id)
		}}
	})
	return s.exportsMgr
}

// checkViaInbound 检查导出链接选的入站在工作副本里存在且是能导出的协议；空表示不经家里。
// 只在保存时检查一次，之后入站停用或改动时导出会报错，提示用户去处理。
// 返回 false 时已写好错误响应。
func (s *Server) checkViaInbound(ctx context.Context, w http.ResponseWriter, id string) bool {
	if id == "" {
		return true
	}
	wk, err := s.Store.Working(ctx)
	if err != nil {
		s.internal(w, err)
		return false
	}
	if findInbound(wk.Snapshot, id) < 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "选的入站不存在（可能已删除），请刷新后重选", nil)
		return false
	}
	return true
}

func (s *Server) listExports(w http.ResponseWriter, r *http.Request) {
	list, err := s.exports().List(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// copyMainRules 把主规则（工作副本）按上网方式换算成独立规则，供导出页“从主规则复制”；不保存。
func (s *Server) copyMainRules(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rules, match, err := s.exports().CopyMainRules(r.Context(), q.Get("viaInbound"), q.Get("withNodes") == "1")
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules, "matchTarget": match})
}

func (s *Server) createExport(w http.ResponseWriter, r *http.Request) {
	var body export.Options
	if !decode(w, r, &body) {
		return
	}
	if !s.checkViaInbound(r.Context(), w, body.ViaInbound) {
		return
	}
	link, err := s.exports().Create(r.Context(), body)
	if errors.Is(err, export.ErrInvalidName) || errors.Is(err, export.ErrRules) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) updateExport(w http.ResponseWriter, r *http.Request) {
	var patch export.Patch
	if !decode(w, r, &patch) {
		return
	}
	if patch.ViaInbound != nil && !s.checkViaInbound(r.Context(), w, *patch.ViaInbound) {
		return
	}
	link, err := s.exports().Update(r.Context(), r.PathValue("id"), patch)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "导出链接不存在", nil)
	case errors.Is(err, export.ErrInvalidName), errors.Is(err, export.ErrRules):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
	case err != nil:
		s.internal(w, err)
	default:
		writeJSON(w, http.StatusOK, link)
	}
}

func (s *Server) resetExportToken(w http.ResponseWriter, r *http.Request) {
	link, err := s.exports().ResetToken(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "导出链接不存在", nil)
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) deleteExport(w http.ResponseWriter, r *http.Request) {
	err := s.exports().Delete(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "导出链接不存在", nil)
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) previewExport(w http.ResponseWriter, r *http.Request) {
	reveal := r.URL.Query().Get("reveal") == "1"
	body, revID, err := s.exports().Preview(r.Context(), r.PathValue("id"), reveal)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "导出链接不存在", nil)
	case errors.Is(err, export.ErrNoApplied), errors.Is(err, export.ErrNoNodes), errors.Is(err, export.ErrHome), errors.Is(err, export.ErrRules):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
	case err != nil:
		s.internal(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"revisionId": revID, "config": string(body)})
	}
}

func (s *Server) downloadExport(w http.ResponseWriter, r *http.Request) {
	body, _, err := s.exports().Preview(r.Context(), r.PathValue("id"), true)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "导出链接不存在", nil)
	case errors.Is(err, export.ErrNoApplied), errors.Is(err, export.ErrNoNodes), errors.Is(err, export.ErrHome), errors.Is(err, export.ErrRules):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
	case err != nil:
		s.internal(w, err)
	default:
		export.WriteSubscriptionResponse(w, body)
	}
}

// ServeLANSubscription 处理管理端口上的 GET /sub/<token>（无需登录，局域网设备直接拉取）。
// 任何非法方法、路径或无效 token 统一返回纯 404，不回显细节。
func (s *Server) ServeLANSubscription(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/sub/")
	if token == "" || token == r.URL.Path || strings.Contains(token, "/") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ip := remoteIP(r.RemoteAddr)
	body, ok, err := s.exports().Fetch(r.Context(), token, ip, "lan", false)
	if err != nil {
		if s.Log != nil {
			s.Log.Error("局域网订阅拉取出错", "token", mask.Token(token), "ip", ip, "err", err)
		}
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	export.WriteSubscriptionResponse(w, body)
}

func remoteIP(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}
