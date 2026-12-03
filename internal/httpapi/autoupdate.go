package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jinglu99/junction/internal/autoupdate"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/store"
)

// UpdatePolicyKey 是更新策略在 settings 表里的键（JSON）。
const UpdatePolicyKey = "kernel_update_policy"

// updatePolicy 读更新策略；没保存过时是默认策略。
func (s *Server) updatePolicy(ctx context.Context) (autoupdate.Policy, error) {
	raw, err := s.Store.Setting(ctx, UpdatePolicyKey)
	if errors.Is(err, store.ErrNotFound) {
		return autoupdate.DefaultPolicy(), nil
	}
	if err != nil {
		return autoupdate.Policy{}, err
	}
	p := autoupdate.DefaultPolicy()
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return autoupdate.Policy{}, fmt.Errorf("更新策略格式不对：%w", err)
	}
	return p, nil
}

type updatePolicyResp struct {
	Policy   autoupdate.Policy `json:"policy"`
	Status   autoupdate.Status `json:"status"`
	Timezone string            `json:"timezone"` // 空闲时段按服务器的时区算
}

func (s *Server) policyResp(ctx context.Context) (updatePolicyResp, error) {
	p, err := s.updatePolicy(ctx)
	if err != nil {
		return updatePolicyResp{}, err
	}
	resp := updatePolicyResp{Policy: p, Timezone: s.now().Format("MST（UTC-07:00）")}
	if s.autoUpdate != nil {
		resp.Status = s.autoUpdate.Status()
	}
	return resp, nil
}

func (s *Server) getUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	resp, err := s.policyResp(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// putUpdatePolicy 保存更新策略，然后立即按新策略跑一轮（不等它结束）。
func (s *Server) putUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	p := autoupdate.DefaultPolicy()
	if !decode(w, r, &p) {
		return
	}
	if err := p.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
		return
	}
	b, _ := json.Marshal(p)
	if err := s.Store.SetSetting(r.Context(), UpdatePolicyKey, string(b)); err != nil {
		s.internal(w, err)
		return
	}
	if s.autoUpdate != nil {
		s.autoUpdate.Kick(r.Context())
	}
	resp, err := s.policyResp(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// newVersion 是要提醒的新版本：开了提醒、检查到比正在用的新的稳定版时才有。
func (s *Server) newVersion(ctx context.Context) string {
	if s.autoUpdate == nil {
		return ""
	}
	if p, err := s.updatePolicy(ctx); err != nil || !p.Notify {
		return ""
	}
	return s.autoUpdate.Status().Latest
}

// StartAutoUpdate 启动自动更新的调度：立即检查一次，之后每 every 看一次要不要检查和更新。
// 只管当前内核；没有监管内核的服务时不能更新，但仍然检查和提醒。
func (s *Server) StartAutoUpdate(ctx context.Context, every time.Duration) {
	s.autoUpdate = &autoupdate.Scheduler{
		Policy:      s.updatePolicy,
		Latest:      s.latestStable,
		Connections: s.Connections,
		Failed: func(ctx context.Context, tag string) (bool, error) {
			k := s.Applier.Kernel.Name()
			return s.Store.AutoUpdateFailed(ctx, string(k), kernels.DirVersion(k, tag))
		},
		Update: s.autoUpdateKernel,
		Now:    s.now,
	}
	if s.autoUpdate.Connections == nil {
		s.autoUpdate.Connections = func(context.Context) (int, error) { return 0, errors.New("这个环境读不到内核的连接") }
	}
	s.autoUpdate.Start(ctx, every)
}

// latestStable 是当前内核最新的、比正在用的新的、能装到这台机器上的稳定版；没有时为空。
func (s *Server) latestStable(ctx context.Context) (string, error) {
	if s.Releases == nil {
		return "", errors.New("没有配置官方发布源")
	}
	k := s.Applier.Kernel.Name()
	base := s.Kernels.Current(k)
	if s.Watchdog != nil {
		base = cmp.Or(s.Watchdog.State().Version, base)
	}
	if base == "" {
		return "", errors.New("不知道正在用的版本，无法判断有没有新版本")
	}
	list, err := s.Releases(k).List(ctx, listVersions, false, true)
	if err != nil {
		return "", err
	}
	for _, rel := range list {
		if !rel.Prerelease && rel.Asset != nil && rel.Asset.Digest != "" && kernels.Compare(rel.Tag, base) < 0 {
			return rel.Tag, nil
		}
	}
	return "", nil
}

// autoUpdateKernel 执行一次自动更新；已经有一次更新在跑时返回错误，交给下一轮。
func (s *Server) autoUpdateKernel(ctx context.Context, tag string, viaProxy bool) error {
	if s.Controller == nil {
		return errors.New("这个环境没有监管内核的服务，不能自动更新")
	}
	if !s.updating.TryLock() {
		return errors.New("正有一次更新在进行")
	}
	defer s.updating.Unlock()
	k := s.Applier.Kernel.Name()
	out := s.updater(store.SourceAuto).Update(ctx, k, tag, viaProxy, true, nil)
	if s.Watchdog != nil {
		s.Watchdog.Check(ctx)
	}
	if s.Log != nil {
		s.Log.Info("内核自动更新", "kernel", k, "from", out.From, "to", out.To, "result", out.Result, "message", out.Message)
	}
	return nil
}
