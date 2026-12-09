// Package httpapi 提供管理端口上的 /api：登录会话、工作副本编辑（If-Match）、应用（SSE）。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/autoupdate"
	"github.com/jinglu99/junction/internal/check"
	"github.com/jinglu99/junction/internal/controller"
	"github.com/jinglu99/junction/internal/dialer"
	"github.com/jinglu99/junction/internal/export"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/mask"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/publicsrv"
	"github.com/jinglu99/junction/internal/release"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/watchdog"
)

type Server struct {
	Store   *store.Store
	Applier *apply.Applier
	Log     *slog.Logger
	Now     func() time.Time
	// KernelVersion 读取运行中内核的版本；读不到说明内核没在运行或 API 不通。
	KernelVersion func(ctx context.Context) (string, error)
	// MixedPort 读取内核实际监听的代理端口（规则命中测试经它发起连接）。
	MixedPort func(ctx context.Context) (int, error)
	// Dialer 是订阅预检等直连请求使用的拨号器（绕开 TUN）。
	Dialer dialer.DirectDialer
	// ProbeURL 是出口地区探测地址（空则不能探测）。
	ProbeURL string
	// Watchdog 记录内核是否还在响应（定时探测内核 API 的结果）；为 nil 时按“没有响应、没有原因”返回。
	Watchdog *watchdog.Watchdog
	// Controller 经监管内核的服务控制内核（内核不响应时用它重启）。为 nil 说明这个环境没有监管者，不能从网页重启。
	Controller controller.KernelController
	// Kernels 是已安装内核版本的目录，Releases 给出各内核的官方发布源（取可用版本用；为 nil 时取不到）。
	Kernels  kernels.Dir
	Releases func(k kernel.Name) *release.Source
	// ReportDir 是更新服务写报告的目录；HealthTimeout 是更新后等内核恢复的时间（默认 30 秒）。
	ReportDir     string
	HealthTimeout time.Duration
	// Connections 是内核当前的活动连接数（自动更新判断空闲用）。
	Connections func(ctx context.Context) (int, error)

	probes  probeCache
	probing sync.Map // 正在探测的订阅 ID（同一个订阅同一时间只跑一个探测）

	// Public 按公网访问设置启停订阅端口；为 nil 时这个环境没有订阅端口。
	// PublicReserved 是订阅端口不能用的端口（管理端口、内核 API）及说明。
	Public         *publicsrv.Service
	PublicReserved map[string]string

	// Desktop 是桌面版的本机控制（系统代理、退出时停内核）；为 nil 时这个环境没有。
	Desktop DesktopControl
	// DesktopToken 非空表示桌面版：App 用它换会话或直接带在请求头里，代替密码登录；页面隐藏旁路由专属功能。
	DesktopToken string

	exportsOnce sync.Once
	exportsMgr  *export.Manager

	sessions    sessions
	updating    sync.Mutex            // 同一时间只跑一次内核更新（手动和自动共用）
	autoUpdate  *autoupdate.Scheduler // StartAutoUpdate 之后才有
	autoRestart *watchdog.AutoRestart // StartAutoRestart 之后才有
	daily       dailyProbe            // 每天的定时探测今天做过没有
	traffic     *groupTraffic         // StartGroupTraffic 之后才有
}

func (s *Server) Handler() http.Handler {
	s.sessions.now = s.now
	auth := http.NewServeMux()
	auth.HandleFunc("POST /api/logout", s.logout)
	auth.HandleFunc("GET /api/state", s.state)
	auth.HandleFunc("PUT /api/state/auto-apply", s.setAutoApply)
	auth.HandleFunc("GET /api/working", s.working)
	auth.HandleFunc("GET /api/applied", s.applied)
	auth.HandleFunc("GET /api/diff", s.diff)
	auth.HandleFunc("PUT /api/rules", s.putRules)
	auth.HandleFunc("POST /api/rules/test", s.testRule)
	auth.HandleFunc("POST /api/probe-regions", s.probeRegions)
	auth.HandleFunc("GET /api/probe-policy", s.getProbePolicy)
	auth.HandleFunc("PUT /api/probe-policy", s.putProbePolicy)
	auth.HandleFunc("PUT /api/base-settings", s.putBaseSettings)
	auth.HandleFunc("PUT /api/raw-overrides/{kernel}", s.putRawOverride)
	auth.HandleFunc("POST /api/preview", s.previewDraft)
	auth.HandleFunc("POST /api/groups", s.createGroup)
	auth.HandleFunc("PUT /api/groups/order", s.reorderGroups)
	auth.HandleFunc("PUT /api/groups/{id}", s.updateGroup)
	auth.HandleFunc("DELETE /api/groups/{id}", s.deleteGroup)
	auth.HandleFunc("POST /api/groups/preview", s.previewGroup)
	auth.HandleFunc("POST /api/rulesets", s.createRuleSet)
	auth.HandleFunc("GET /api/rulesets/status", s.ruleSetStatus)
	auth.HandleFunc("PUT /api/rulesets/{id}", s.updateRuleSet)
	auth.HandleFunc("DELETE /api/rulesets/{id}", s.deleteRuleSet)
	auth.HandleFunc("POST /api/rulesets/{id}/refresh", s.refreshRuleSet)
	auth.HandleFunc("POST /api/subscriptions/test", s.testSubscription)
	auth.HandleFunc("GET /api/subscriptions/status", s.subscriptionStatus)
	auth.HandleFunc("POST /api/subscriptions", s.createSubscription)
	auth.HandleFunc("PUT /api/subscriptions/{id}", s.updateSubscription)
	auth.HandleFunc("DELETE /api/subscriptions/{id}", s.deleteSubscription)
	auth.HandleFunc("GET /api/subscriptions/{id}/url", s.revealURL)
	auth.HandleFunc("POST /api/subscriptions/{id}/refresh", s.refreshSubscription)
	auth.HandleFunc("POST /api/discard", s.discard)
	auth.HandleFunc("GET /api/backup", s.exportBackup)
	auth.HandleFunc("POST /api/backup/restore", s.restoreBackup)
	auth.HandleFunc("POST /api/validate", s.validate)
	auth.HandleFunc("POST /api/apply", s.apply)
	auth.HandleFunc("GET /api/preview", s.preview)
	auth.HandleFunc("GET /api/kernel", s.kernel)
	auth.HandleFunc("POST /api/kernel/check", s.checkKernel)
	auth.HandleFunc("POST /api/kernel/restart", s.restartKernel)
	auth.HandleFunc("GET /api/kernel/versions", s.kernelVersions)
	auth.HandleFunc("POST /api/kernel/update", s.kernelUpdate)
	auth.HandleFunc("POST /api/kernel/rollback", s.kernelRollback)
	auth.HandleFunc("GET /api/kernel/update-history", s.kernelUpdates)
	auth.HandleFunc("GET /api/kernel/update-policy", s.getUpdatePolicy)
	auth.HandleFunc("PUT /api/kernel/update-policy", s.putUpdatePolicy)
	auth.HandleFunc("GET /api/kernel/watchdog-policy", s.getWatchdogPolicy)
	auth.HandleFunc("PUT /api/kernel/watchdog-policy", s.putWatchdogPolicy)
	auth.HandleFunc("GET /api/revisions", s.listRevisions)
	auth.HandleFunc("GET /api/revisions/{id}", s.revisionDetail)
	auth.HandleFunc("GET /api/revisions/{id}/diff", s.revisionDiff)
	auth.HandleFunc("POST /api/revisions/{id}/restore", s.restoreRevision)
	auth.HandleFunc("GET /api/exports", s.listExports)
	auth.HandleFunc("POST /api/exports", s.createExport)
	auth.HandleFunc("GET /api/exports/main-rules", s.copyMainRules)
	auth.HandleFunc("PUT /api/exports/{id}", s.updateExport)
	auth.HandleFunc("POST /api/exports/{id}/reset-token", s.resetExportToken)
	auth.HandleFunc("DELETE /api/exports/{id}", s.deleteExport)
	auth.HandleFunc("GET /api/exports/{id}/preview", s.previewExport)
	auth.HandleFunc("GET /api/exports/{id}/download", s.downloadExport)
	auth.HandleFunc("POST /api/inbounds", s.createInbound)
	auth.HandleFunc("PUT /api/inbounds/{id}", s.updateInbound)
	auth.HandleFunc("DELETE /api/inbounds/{id}", s.deleteInbound)
	auth.HandleFunc("POST /api/inbounds/{id}/reset-key", s.resetInboundKey)
	auth.HandleFunc("GET /api/inbounds/{id}/share", s.shareInbound)
	auth.HandleFunc("GET /api/inbound-settings", s.getInboundSettings)
	auth.HandleFunc("PUT /api/inbound-settings", s.putInboundSettings)
	auth.HandleFunc("GET /api/traffic/groups", s.getGroupTraffic)
	auth.HandleFunc("GET /api/public-access", s.getPublicAccess)
	auth.HandleFunc("PUT /api/public-access", s.putPublicAccess)
	auth.HandleFunc("POST /api/public-access/test", s.testPublicAccess)
	auth.HandleFunc("PUT /api/tun", s.switchTUN("概览"))
	s.desktopRoutes(auth)
	auth.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "接口不存在", nil)
	})

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", s.login)
	if s.DesktopToken != "" {
		mux.HandleFunc("GET /api/desktop/session", s.desktopSession)
	}
	mux.Handle("/api/", s.RequireLogin(auth))
	mux.HandleFunc("/sub/", s.ServeLANSubscription)
	return mux
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type apiError struct {
	Code    string                  `json:"code"`
	Message string                  `json:"message"`
	Errors  []model.ValidationError `json:"errors,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string, errs []model.ValidationError) {
	writeJSON(w, status, apiError{Code: code, Message: msg, Errors: errs})
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	if s.Log != nil {
		s.Log.Error("接口出错", "err", err)
	}
	writeError(w, http.StatusInternalServerError, "internal", "服务内部错误："+err.Error(), nil)
}

// storeError 把存储层的常见错误翻译成接口错误；其余按内部错误处理。
func (s *Server) storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", store.ErrConflict.Error(), nil)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusServiceUnavailable, "not_initialized", "配置尚未初始化：请先运行 junction init", nil)
	default:
		s.internal(w, err)
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "请求内容不是合法的 JSON："+err.Error(), nil)
		return false
	}
	return true
}

func ifMatch(w http.ResponseWriter, r *http.Request) (int64, bool) {
	v, err := strconv.ParseInt(r.Header.Get("If-Match"), 10, 64)
	if err != nil || v <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "缺少 If-Match 版本号", nil)
		return 0, false
	}
	return v, true
}

// maskSnapshot 返回给页面的快照：订阅地址和手动订阅的内容等同账号凭据，一律打码。
func maskSnapshot(s model.Snapshot) model.Snapshot {
	s.Subscriptions = slices.Clone(s.Subscriptions)
	for i := range s.Subscriptions {
		s.Subscriptions[i].URL = mask.URL(s.Subscriptions[i].URL)
		if s.Subscriptions[i].Content != "" {
			s.Subscriptions[i].Content = mask.Hidden
		}
	}
	s.Inbounds = slices.Clone(s.Inbounds)
	for i := range s.Inbounds {
		s.Inbounds[i].Password = mask.Secret(s.Inbounds[i].Password)
	}
	return model.Normalize(s)
}

// appliedSnapshot 返回已应用的快照；还没有已应用版本时 ok 为 false。
func (s *Server) appliedSnapshot(ctx context.Context) (model.Snapshot, int64, bool, error) {
	st, err := s.Store.State(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return model.Snapshot{}, 0, false, nil
	}
	if err != nil {
		return model.Snapshot{}, 0, false, err
	}
	rev, err := s.Store.Revision(ctx, st.AppliedRevisionID)
	if err != nil {
		return model.Snapshot{}, 0, false, err
	}
	return rev.Snapshot, rev.ID, true, nil
}

func pending(applied model.Snapshot, hasApplied bool, working model.Snapshot) []model.DiffItem {
	if hasApplied && model.Hash(applied) == model.Hash(working) {
		return []model.DiffItem{}
	}
	d := model.Diff(applied, working)
	if d == nil {
		d = []model.DiffItem{}
	}
	return d
}

type stateResp struct {
	WorkingVersion    int64            `json:"workingVersion"`
	AppliedRevisionID int64            `json:"appliedRevisionId"`
	AutoApply         bool             `json:"autoApply"`
	Kernel            string           `json:"kernel"`
	Pending           []model.DiffItem `json:"pending"`
	TUNSupported      bool             `json:"tunSupported"` // 部署方式能否建 TUN（docker 不能，决策 D43）
	Desktop           bool             `json:"desktop"`      // 桌面版：隐藏导出、公网访问、内核在线更新和退出登录
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wk, err := s.Store.Working(ctx)
	if err != nil {
		s.storeError(w, err)
		return
	}
	resp := stateResp{WorkingVersion: wk.Version, Kernel: string(s.Applier.Kernel.Name()), TUNSupported: !s.Applier.NoTUN, Desktop: s.DesktopToken != ""}
	st, err := s.Store.State(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internal(w, err)
		return
	}
	resp.AutoApply = st.AutoApply
	applied, id, ok, err := s.appliedSnapshot(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}
	resp.AppliedRevisionID = id
	resp.Pending = pending(applied, ok, wk.Snapshot)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) setAutoApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On bool `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.Store.SetAutoApply(r.Context(), body.On); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "还没有应用过配置，请先应用一次", nil)
			return
		}
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) working(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": wk.Version, "snapshot": maskSnapshot(wk.Snapshot)})
}

func (s *Server) applied(w http.ResponseWriter, r *http.Request) {
	snap, id, ok, err := s.appliedSnapshot(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "还没有应用过配置", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisionId": id, "snapshot": maskSnapshot(snap)})
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	applied, _, ok, err := s.appliedSnapshot(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pending(applied, ok, wk.Snapshot))
}

// edit 读出当前工作副本交给 fn 修改，只拒绝本次修改新引入的结构错误，再按 If-Match 写回。
func (s *Server) edit(w http.ResponseWriter, r *http.Request, fn func(*model.Snapshot) *apiError) {
	s.editReturning(w, r, nil, fn)
}

// editReturning 与 edit 相同，成功时在响应里附带 extra（如新建条目的 ID）。
func (s *Server) editReturning(w http.ResponseWriter, r *http.Request, extra map[string]any, fn func(*model.Snapshot) *apiError) {
	ver, ok := ifMatch(w, r)
	if !ok {
		return
	}
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	if wk.Version != ver {
		s.storeError(w, store.ErrConflict)
		return
	}
	// 深拷贝：fn 原地修改切片元素时不能影响修改前的快照，否则检查不出新引入的错误。
	after := model.Clone(wk.Snapshot)
	if e := fn(&after); e != nil {
		status := http.StatusUnprocessableEntity
		if e.Code == "not_found" {
			status = http.StatusNotFound
		}
		writeError(w, status, e.Code, e.Message, e.Errors)
		return
	}
	if errs := check.Introduced(wk.Snapshot, after); len(errs) > 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", errs[0].Message, errs)
		return
	}
	nv, err := s.Store.SaveWorking(r.Context(), after, ver)
	if err != nil {
		s.storeError(w, err)
		return
	}
	resp := map[string]any{"version": nv}
	for k, v := range extra {
		resp[k] = v
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) putRules(w http.ResponseWriter, r *http.Request) {
	var rules []model.Rule
	if !decode(w, r, &rules) {
		return
	}
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		seen := map[string]bool{}
		for _, x := range rules {
			if x.ID == "" || seen[x.ID] {
				return &apiError{Code: "invalid", Message: fmt.Sprintf("规则 ID 为空或重复：%q", x.ID)}
			}
			seen[x.ID] = true
		}
		slices.SortStableFunc(rules, func(a, b model.Rule) int { return a.Order - b.Order })
		for i := range rules {
			rules[i].Order = i + 1
		}
		snap.Rules = rules
		return nil
	})
}

func (s *Server) putBaseSettings(w http.ResponseWriter, r *http.Request) {
	var b model.BaseSettings
	if !decode(w, r, &b) {
		return
	}
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		snap.BaseSettings = b
		return nil
	})
}

func (s *Server) discard(w http.ResponseWriter, r *http.Request) {
	ver, ok := ifMatch(w, r)
	if !ok {
		return
	}
	applied, _, has, err := s.appliedSnapshot(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	if !has {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "还没有应用过配置，无法丢弃", nil)
		return
	}
	nv, err := s.Store.SaveWorking(r.Context(), applied, ver)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if err := s.Store.Unstage(r.Context()); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"version": nv})
}

func (s *Server) validate(w http.ResponseWriter, r *http.Request) {
	errs, err := s.Applier.Validate(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	if errs == nil {
		errs = []model.ValidationError{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"errors": errs})
}

type revisionResp struct {
	ID           int64  `json:"id"`
	CreatedAt    int64  `json:"createdAt"`
	Message      string `json:"message"`
	SnapshotHash string `json:"snapshotHash"`
}

type applyResult struct {
	OK        bool                    `json:"ok"`
	Unchanged bool                    `json:"unchanged,omitempty"`
	Errors    []model.ValidationError `json:"errors"`
	Revision  *revisionResp           `json:"revision,omitempty"`
	Notices   []apply.Notice          `json:"notices"`
}

// apply 以 text/event-stream 推送步骤事件（event: step），最后一条是结果（event: result）。
// 正在应用中时直接返回 423，不开始事件流。
func (s *Server) apply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Message string `json:"message"`
	}
	if r.ContentLength != 0 && !decode(w, r, &body) {
		return
	}
	s.streamApply(w, r, body.Message, nil)
}

// streamApply 执行应用并以事件流推送进度；正在应用中时直接返回 423。
// done 在得到结果、发送 result 之前调用（ok 表示应用成功），回滚用它在失败时恢复草稿。
func (s *Server) streamApply(w http.ResponseWriter, r *http.Request, message string, done func(ok bool)) {
	stream := newEventStream(w)
	prev, _, hasPrev, _ := s.appliedSnapshot(r.Context())
	// 页面断开也要把这次应用做完，避免停在半路。
	res, err := s.Applier.Apply(context.WithoutCancel(r.Context()), message, func(e apply.Event) { stream.send("step", e) })
	if err == nil && res.Revision != nil {
		s.afterApply(r.Context(), prev, hasPrev, res.Revision.Snapshot)
	}
	if done != nil {
		done(err == nil)
	}
	if errors.Is(err, apply.ErrBusy) && !stream.started {
		writeError(w, http.StatusLocked, "locked", apply.ErrBusy.Error(), nil)
		return
	}
	out := applyResult{OK: err == nil, Unchanged: res.Unchanged, Errors: []model.ValidationError{}, Notices: res.Notices}
	if out.Notices == nil {
		out.Notices = []apply.Notice{}
	}
	var inv *apply.InvalidError
	switch {
	case errors.As(err, &inv):
		out.Errors = inv.Errors
	case errors.Is(err, store.ErrNotFound):
		out.Errors = []model.ValidationError{{Entity: model.ValidateBase, Message: "配置尚未初始化：请先运行 junction init"}}
	case err != nil:
		if s.Log != nil {
			s.Log.Error("应用失败", "err", err)
		}
		out.Errors = []model.ValidationError{{Entity: model.ValidateBase, Message: err.Error()}}
	}
	if res.Revision != nil {
		out.Revision = &revisionResp{ID: res.Revision.ID, CreatedAt: res.Revision.CreatedAt,
			Message: res.Revision.Message, SnapshotHash: res.Revision.SnapshotHash}
	}
	stream.send("result", out)
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	wk, err := s.Store.Working(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	opt := s.Applier.Render
	opt.Mask = true
	res, err := s.Applier.Kernel.Render(wk.Snapshot, opt)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"kernel": string(s.Applier.Kernel.Name()), "config": string(res.Config)})
}

// kernelResp 是 /api/kernel 的响应：当前内核和它的运行状态（看门狗的结论）。
type kernelResp struct {
	Active     string            `json:"active"`
	Controlled bool              `json:"controlled"` // 有没有监管内核的服务（能不能从网页重启内核）
	Running    bool              `json:"running"`
	Version    string            `json:"version"`
	Since      int64             `json:"since"`
	Failures   int               `json:"failures"`
	LastError  string            `json:"lastError,omitempty"`
	Service    *watchdog.Service `json:"service,omitempty"`
	NewVersion string            `json:"newVersion,omitempty"` // 要提醒的新稳定版（开了提醒才有）
	// AutoRestart 是最近一次自动重启（决策 D42）
	AutoRestart *watchdog.RestartRecord `json:"autoRestart,omitempty"`
}

func kernelState(active string, st watchdog.State, controlled bool) kernelResp {
	return kernelResp{
		Active: active, Controlled: controlled, Running: st.Running, Version: st.Version, Since: st.Since, Failures: st.Failures,
		LastError: st.LastErr, Service: st.Service,
	}
}

func (s *Server) kernel(w http.ResponseWriter, r *http.Request) {
	var st watchdog.State
	if s.Watchdog != nil {
		st = s.Watchdog.State()
	}
	resp := kernelState(string(s.Applier.Kernel.Name()), st, s.Controller != nil)
	resp.NewVersion = s.newVersion(r.Context())
	resp.AutoRestart = s.lastAutoRestart()
	writeJSON(w, http.StatusOK, resp)
}

// checkKernel 立即探测一次内核再返回状态（页面上的“重试”）。
func (s *Server) checkKernel(w http.ResponseWriter, r *http.Request) {
	var st watchdog.State
	if s.Watchdog != nil {
		st = s.Watchdog.Check(r.Context())
	}
	resp := kernelState(string(s.Applier.Kernel.Name()), st, s.Controller != nil)
	resp.NewVersion = s.newVersion(r.Context())
	resp.AutoRestart = s.lastAutoRestart()
	writeJSON(w, http.StatusOK, resp)
}

// restartKernel 经监管内核的服务重启内核。内核不响应时用它：内核自带的 /restart 要靠它的 API，那时调不通。
func (s *Server) restartKernel(w http.ResponseWriter, r *http.Request) {
	if s.Controller == nil {
		writeError(w, http.StatusUnprocessableEntity, "unsupported", "当前环境没有监管内核的服务，不能从网页重启：请在服务器上重启内核", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := s.Controller.Restart(ctx); err != nil {
		writeError(w, http.StatusBadGateway, "restart_failed", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// eventStream 往一个 text/event-stream 响应里逐条写事件；第一条事件发出时才开始响应。
type eventStream struct {
	w       http.ResponseWriter
	flusher http.Flusher
	started bool
}

func newEventStream(w http.ResponseWriter) *eventStream {
	flusher, _ := w.(http.Flusher)
	return &eventStream{w: w, flusher: flusher}
}

func (e *eventStream) send(event string, v any) {
	if !e.started {
		e.started = true
		e.w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		e.w.Header().Set("Cache-Control", "no-store")
		e.w.Header().Set("X-Accel-Buffering", "no")
		e.w.WriteHeader(http.StatusOK)
	}
	b, _ := json.Marshal(v)
	fmt.Fprintf(e.w, "event: %s\ndata: %s\n\n", event, b)
	if e.flusher != nil {
		e.flusher.Flush()
	}
}
