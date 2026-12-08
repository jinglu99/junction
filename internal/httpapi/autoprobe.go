package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/probe"
	"github.com/jinglu99/junction/internal/store"
)

// ProbePolicyKey 是出口地区自动探测的策略在 settings 表里的键（JSON，决策 D41）。
const ProbePolicyKey = "probe_policy"

type ProbePolicy struct {
	OnURLChange bool   `json:"onUrlChange"` // 订阅地址变了、应用成功后自动探测这个订阅
	Daily       bool   `json:"daily"`       // 每天定时探测所有探测过的订阅
	DailyTime   string `json:"dailyTime"`   // 每天几点（服务器时间 HH:MM）
}

func defaultProbePolicy() ProbePolicy {
	return ProbePolicy{OnURLChange: true, DailyTime: "04:00"}
}

func (p ProbePolicy) dailyAt(day time.Time) (time.Time, error) {
	t, err := time.Parse("15:04", p.DailyTime)
	if err != nil {
		return time.Time{}, errors.New("每天探测的时间格式应为 HH:MM，例如 04:00")
	}
	y, m, d := day.Date()
	return time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, day.Location()), nil
}

func (s *Server) probePolicy(ctx context.Context) (ProbePolicy, error) {
	p := defaultProbePolicy()
	raw, err := s.Store.Setting(ctx, ProbePolicyKey)
	if errors.Is(err, store.ErrNotFound) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return p, fmt.Errorf("自动探测策略格式不对：%w", err)
	}
	return p, nil
}

func (s *Server) getProbePolicy(w http.ResponseWriter, r *http.Request) {
	p, err := s.probePolicy(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) putProbePolicy(w http.ResponseWriter, r *http.Request) {
	p := defaultProbePolicy()
	if !decode(w, r, &p) {
		return
	}
	if _, err := p.dailyAt(s.now()); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
		return
	}
	b, _ := json.Marshal(p)
	if err := s.Store.SetSetting(r.Context(), ProbePolicyKey, string(b)); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// probedSubscriptions 是探测过的订阅（已有自动生成的地区分组），按订阅的顺序。
func probedSubscriptions(snap model.Snapshot) []string {
	var out []string
	for _, sub := range snap.Subscriptions {
		if slices.ContainsFunc(snap.Groups, func(g model.Group) bool {
			return g.Auto != "" && slices.Equal(g.Providers, []string{sub.ID})
		}) {
			out = append(out, sub.ID)
		}
	}
	return out
}

// urlChanged 是应用前后地址变了的、探测过的订阅。
func urlChanged(prev, cur model.Snapshot) []string {
	var out []string
	for _, id := range probedSubscriptions(cur) {
		i, j := findSub(prev, id), findSub(cur, id)
		if i >= 0 && prev.Subscriptions[i].URL != cur.Subscriptions[j].URL {
			out = append(out, id)
		}
	}
	return out
}

// afterApply 在一次应用成功后调用：开了“订阅地址变化后自动探测”时，在后台探测地址变了的订阅。
func (s *Server) afterApply(ctx context.Context, prev model.Snapshot, hasPrev bool, cur model.Snapshot) {
	s.followMixedPort(ctx, prev, hasPrev, cur)
	if !hasPrev {
		return
	}
	ids := urlChanged(prev, cur)
	if len(ids) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		p, err := s.probePolicy(ctx)
		if err != nil || !p.OnURLChange {
			return
		}
		for _, id := range ids {
			s.autoProbe(ctx, id, "订阅地址变了")
		}
	}()
}

// autoProbe 在后台探测一个订阅：结果写进工作副本，开着“保存即应用”时接着应用。返回结果的说明（也写进日志）。
func (s *Server) autoProbe(ctx context.Context, subID, reason string) string {
	outcome, name := s.runAutoProbe(ctx, subID)
	if s.Log != nil {
		s.Log.Info("自动探测出口地区", "reason", reason, "subscription", name, "result", outcome)
	}
	return outcome
}

func (s *Server) runAutoProbe(ctx context.Context, subID string) (outcome, name string) {
	wk, err := s.Store.Working(ctx)
	if err != nil {
		return "失败：" + err.Error(), subID
	}
	name = subID
	if i := findSub(wk.Snapshot, subID); i >= 0 {
		name = wk.Snapshot.Subscriptions[i].Name
	}
	nodes, e := s.probeNodes(ctx, wk.Snapshot, subID)
	if e != nil {
		return "失败：" + e.Message, name
	}
	if _, busy := s.probing.LoadOrStore(subID, struct{}{}); busy {
		return "已放弃：这个订阅正在探测中", name
	}
	defer s.probing.Delete(subID)
	res := s.saveProbe(ctx, wk.Version, subID, probe.New(s.ProbeURL).Probe(ctx, nodes), true)
	switch {
	case res.Code == "unchanged":
		return "无变化", name
	case res.Code == "conflict":
		return "已放弃：探测期间配置被改了", name
	case !res.OK:
		return "失败：" + res.Message, name
	}
	outcome = "更新了分组：" + strings.Join(res.Report.Groups, "、")
	st, err := s.Store.State(ctx)
	if err != nil || !st.AutoApply {
		return outcome + "（未应用）", name
	}
	r, err := s.Applier.Apply(ctx, "自动探测出口地区："+name, nil)
	switch {
	case err != nil:
		return outcome + "，应用失败：" + err.Error(), name
	case r.Revision != nil:
		return fmt.Sprintf("%s，已应用为版本 #%d", outcome, r.Revision.ID), name
	}
	return outcome, name
}

// dailyProbe 记着今天有没有做过每天的定时探测。
type dailyProbe struct {
	mu   sync.Mutex
	last string // 上次执行的日期
}

// StartAutoProbe 每隔 every 看一次要不要做每天的定时探测：开着、到了设定时间之后的一小时内、今天还没做过。
func (s *Server) StartAutoProbe(ctx context.Context, every time.Duration) {
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.dailyProbeTick(ctx)
			}
		}
	}()
}

func (s *Server) dailyProbeTick(ctx context.Context) {
	p, err := s.probePolicy(ctx)
	if err != nil || !p.Daily {
		return
	}
	now := s.now()
	at, err := p.dailyAt(now)
	if err != nil || now.Before(at) || !now.Before(at.Add(time.Hour)) {
		return
	}
	today := now.Format("2006-01-02")
	s.daily.mu.Lock()
	done := s.daily.last == today
	s.daily.last = today
	s.daily.mu.Unlock()
	if done {
		return
	}
	wk, err := s.Store.Working(ctx)
	if err != nil {
		return
	}
	for _, id := range probedSubscriptions(wk.Snapshot) {
		s.autoProbe(ctx, id, "每天定时探测")
	}
}
