package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// SystemProxyKey 记录用户想不想开系统代理（本机运行时状态，不进快照、历史；导入备份时保留本机的值）。
const SystemProxyKey = "desktop_system_proxy"

// DesktopControl 是桌面版独有的本机控制（由 root helper 提供）；为 nil 时不是桌面版，接口不存在。
type DesktopControl interface {
	// SystemProxy 返回系统代理当前指向的端口，0 表示没开。
	SystemProxy(ctx context.Context) (int, error)
	// SetSystemProxy 把系统代理指向 port；0 表示关闭并恢复开启前的设置。
	SetSystemProxy(ctx context.Context, port int) error
	Stop(ctx context.Context) error
}

type desktopStatus struct {
	TUN             bool `json:"tun"`             // 已应用的配置开着 TUN
	Pending         bool `json:"pending"`         // 有未应用的修改（托盘不能切换 TUN）
	SystemProxy     bool `json:"systemProxy"`     // 用户想开系统代理
	SystemProxyPort int  `json:"systemProxyPort"` // 系统代理实际指向的端口，0 表示没开
}

func (s *Server) desktopRoutes(mux *http.ServeMux) {
	if s.Desktop == nil {
		return
	}
	mux.HandleFunc("GET /api/desktop", s.desktopStatus)
	mux.HandleFunc("PUT /api/desktop/tun", s.switchTUN("托盘"))
	mux.HandleFunc("PUT /api/desktop/system-proxy", s.putSystemProxy)
	mux.HandleFunc("POST /api/desktop/quit", s.desktopQuit)
}

func (s *Server) desktopStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wk, err := s.Store.Working(ctx)
	if err != nil {
		s.storeError(w, err)
		return
	}
	applied, _, ok, err := s.appliedSnapshot(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}
	wanted, err := s.wantSystemProxy(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}
	resp := desktopStatus{TUN: ok && applied.BaseSettings.TUN.Enable, Pending: len(pending(applied, ok, wk.Snapshot)) > 0, SystemProxy: wanted}
	if resp.SystemProxyPort, err = s.Desktop.SystemProxy(ctx); err != nil {
		writeError(w, http.StatusBadGateway, "helper", "读取系统代理状态失败："+err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// switchTUN 是托盘和概览页的 TUN 开关：生成只改 TUN 的版本并立即应用。有未应用的修改时拒绝，不连带应用草稿；
// 应用失败时把工作副本退回原样，不留下草稿。from 写进历史说明，例如“托盘”。
func (s *Server) switchTUN(from string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { s.putTUN(w, r, from) }
}

func (s *Server) putTUN(w http.ResponseWriter, r *http.Request, from string) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Enabled && s.Applier.NoTUN {
		writeError(w, http.StatusConflict, "unsupported", "docker 部署不支持 TUN（透明代理），需要透明代理请改用 native 部署", nil)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	wk, err := s.Store.Working(ctx)
	if err != nil {
		s.storeError(w, err)
		return
	}
	applied, _, ok, err := s.appliedSnapshot(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}
	if len(pending(applied, ok, wk.Snapshot)) > 0 {
		writeError(w, http.StatusConflict, "pending", "有未应用的修改：请先应用或放弃，再切换 TUN", nil)
		return
	}
	if wk.Snapshot.BaseSettings.TUN.Enable == body.Enabled {
		writeJSON(w, http.StatusOK, map[string]any{"unchanged": true})
		return
	}
	after := model.Clone(wk.Snapshot)
	after.BaseSettings.TUN.Enable = body.Enabled
	nv, err := s.Store.SaveWorking(ctx, after, wk.Version)
	if err != nil {
		s.storeError(w, err)
		return
	}
	msg := from + "：关闭 TUN"
	if body.Enabled {
		msg = from + "：开启 TUN"
	}
	res, err := s.Applier.Apply(ctx, msg, nil)
	if err != nil {
		if _, rerr := s.Store.SaveWorking(ctx, wk.Snapshot, nv); rerr != nil && s.Log != nil {
			s.Log.Error("TUN 应用失败后退回工作副本失败", "err", rerr)
		}
		var inv *apply.InvalidError
		switch {
		case errors.Is(err, apply.ErrBusy):
			writeError(w, http.StatusLocked, "locked", err.Error(), nil)
		case errors.As(err, &inv):
			writeError(w, http.StatusUnprocessableEntity, "invalid", "切换 TUN 失败："+inv.Errors[0].Message, inv.Errors)
		default:
			writeError(w, http.StatusUnprocessableEntity, "apply_failed", "切换 TUN 失败："+err.Error(), nil)
		}
		return
	}
	s.afterApply(ctx, applied, ok, after)
	writeJSON(w, http.StatusOK, map[string]any{"revisionId": res.Revision.ID})
}

func (s *Server) putSystemProxy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &body) {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	port := 0
	if body.Enabled {
		p, err := s.MixedPort(ctx)
		if err != nil {
			writeError(w, http.StatusConflict, "kernel_down", "内核没有运行，开不了系统代理："+err.Error(), nil)
			return
		}
		port = p
	}
	if err := s.Desktop.SetSystemProxy(ctx, port); err != nil {
		writeError(w, http.StatusBadGateway, "helper", "设置系统代理失败："+err.Error(), nil)
		return
	}
	if err := s.Store.SetSetting(ctx, SystemProxyKey, boolSetting(body.Enabled)); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"systemProxyPort": port})
}

// desktopQuit 在退出 App 时调用：关闭系统代理、停掉内核，但记住用户想要的状态，下次打开时恢复。
func (s *Server) desktopQuit(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithoutCancel(r.Context())
	errProxy := s.Desktop.SetSystemProxy(ctx, 0)
	errStop := s.Desktop.Stop(ctx)
	if err := errors.Join(errProxy, errStop); err != nil {
		writeError(w, http.StatusBadGateway, "helper", "关闭代理失败："+err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) wantSystemProxy(ctx context.Context) (bool, error) {
	v, err := s.Store.Setting(ctx, SystemProxyKey)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return v == "true", err
}

func boolSetting(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// RestoreSystemProxy 在桌面版启动、内核拉起后调用：用户上次开着系统代理就重新打开。
// 内核刚启动时代理端口可能还没就绪，在 wait 内重试。
func (s *Server) RestoreSystemProxy(ctx context.Context, wait time.Duration) error {
	if s.Desktop == nil {
		return nil
	}
	on, err := s.wantSystemProxy(ctx)
	if err != nil || !on {
		return err
	}
	deadline := time.Now().Add(wait)
	for {
		port, err := s.MixedPort(ctx)
		if err == nil {
			return s.Desktop.SetSystemProxy(ctx, port)
		}
		if time.Now().After(deadline) {
			return errors.New("内核没有就绪，没有恢复系统代理：" + err.Error())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// followMixedPort：开着系统代理时代理端口改了，系统代理跟着改，不留下指向旧端口的系统代理。
func (s *Server) followMixedPort(ctx context.Context, prev model.Snapshot, hasPrev bool, cur model.Snapshot) {
	if s.Desktop == nil || (hasPrev && prev.BaseSettings.MixedPort == cur.BaseSettings.MixedPort) {
		return
	}
	if on, err := s.wantSystemProxy(ctx); err != nil || !on {
		return
	}
	if err := s.Desktop.SetSystemProxy(ctx, cur.BaseSettings.MixedPort); err != nil && s.Log != nil {
		s.Log.Error("代理端口改了，更新系统代理失败", "err", err)
	}
}
