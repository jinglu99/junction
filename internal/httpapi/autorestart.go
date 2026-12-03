package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/watchdog"
)

// WatchdogPolicyKey 是“无响应时自动重启内核”的策略在 settings 表里的键（JSON）。
const WatchdogPolicyKey = "watchdog_policy"

func (s *Server) restartPolicy(ctx context.Context) (watchdog.RestartPolicy, error) {
	p := watchdog.DefaultRestartPolicy()
	raw, err := s.Store.Setting(ctx, WatchdogPolicyKey)
	if errors.Is(err, store.ErrNotFound) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return p, fmt.Errorf("自动重启策略格式不对：%w", err)
	}
	return p, nil
}

type watchdogPolicyResp struct {
	Policy watchdog.RestartPolicy  `json:"policy"`
	Last   *watchdog.RestartRecord `json:"last,omitempty"` // 最近一次自动重启
}

func (s *Server) lastAutoRestart() *watchdog.RestartRecord {
	if s.autoRestart == nil {
		return nil
	}
	return s.autoRestart.Last()
}

func (s *Server) getWatchdogPolicy(w http.ResponseWriter, r *http.Request) {
	p, err := s.restartPolicy(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, watchdogPolicyResp{Policy: p, Last: s.lastAutoRestart()})
}

func (s *Server) putWatchdogPolicy(w http.ResponseWriter, r *http.Request) {
	p := watchdog.DefaultRestartPolicy()
	if !decode(w, r, &p) {
		return
	}
	if err := p.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
		return
	}
	if p.Enabled && s.Controller == nil {
		writeError(w, http.StatusUnprocessableEntity, "unsupported", "当前环境没有监管内核的服务，不能自动重启内核", nil)
		return
	}
	b, _ := json.Marshal(p)
	if err := s.Store.SetSetting(r.Context(), WatchdogPolicyKey, string(b)); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, watchdogPolicyResp{Policy: p, Last: s.lastAutoRestart()})
}

// StartAutoRestart 每隔 every 看一次看门狗的结论，按策略自动重启内核（决策 D42）。没有监管者或看门狗时不启动。
func (s *Server) StartAutoRestart(ctx context.Context, every time.Duration) {
	if s.Controller == nil || s.Watchdog == nil {
		return
	}
	s.autoRestart = &watchdog.AutoRestart{
		Policy:  s.restartPolicy,
		Restart: s.Controller.Restart,
		// 与内核更新互斥：更新时的重启也会让内核短暂不响应
		Acquire: func() (func(), bool) {
			if !s.updating.TryLock() {
				return nil, false
			}
			return s.updating.Unlock, true
		},
		Now: s.now,
		OnRestart: func(st watchdog.State, rec watchdog.RestartRecord) {
			if s.Log == nil {
				return
			}
			down := time.Duration(rec.DownMS) * time.Millisecond
			if rec.OK {
				s.Log.Warn("内核无响应，已自动重启", "downFor", down, "err", st.LastErr)
			} else {
				s.Log.Error("内核无响应，自动重启失败", "downFor", down, "err", st.LastErr, "restart", rec.Message)
			}
		},
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if s.autoRestart.Consider(ctx, s.Watchdog.State()) {
					s.Watchdog.Check(ctx)
				}
			}
		}
	}()
}
