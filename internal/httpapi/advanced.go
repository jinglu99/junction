package httpapi

import (
	"net/http"

	"github.com/jinglu99/junction/internal/check"
	"github.com/jinglu99/junction/internal/model"
)

func (s *Server) putRawOverride(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	kernel := r.PathValue("kernel")
	if kernel != "mihomo" && kernel != "singbox" {
		writeError(w, http.StatusNotFound, "not_found", "内核只能是 mihomo 或 singbox", nil)
		return
	}
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		if kernel == "mihomo" {
			snap.RawOverrides.Mihomo = body.Text
		} else {
			snap.RawOverrides.Singbox = body.Text
		}
		return nil
	})
}

// previewDraft 用页面上尚未保存的通用设置 / 原始覆盖替换工作副本里的对应部分，渲染打码后的完整配置，
// 并返回这两部分的结构检查结果，页面据此实时提示。
func (s *Server) previewDraft(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseSettings *model.BaseSettings `json:"baseSettings"`
		RawOverrides *model.RawOverrides `json:"rawOverrides"`
	}
	if !decode(w, r, &body) {
		return
	}
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	snap := wk.Snapshot
	if body.BaseSettings != nil {
		snap.BaseSettings = *body.BaseSettings
	}
	if body.RawOverrides != nil {
		snap.RawOverrides = *body.RawOverrides
	}
	errs := []model.ValidationError{}
	for _, e := range check.Check(snap) {
		if e.Entity == model.ValidateBase || e.Entity == model.ValidateRawMihomo || e.Entity == model.ValidateRawSingbox {
			errs = append(errs, e)
		}
	}
	opt := s.Applier.Render
	opt.Mask = true
	config := ""
	if res, err := s.Applier.Kernel.Render(snap, opt); err != nil {
		config = "# 渲染失败：" + err.Error()
	} else {
		config = string(res.Config)
	}
	writeJSON(w, http.StatusOK, map[string]any{"kernel": string(s.Applier.Kernel.Name()), "config": config, "errors": errs})
}
