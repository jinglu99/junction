package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/traffic"
)

// 分组流量保留的天数（决策 D50）。
const trafficKeepDays = 90

var trafficRanges = map[string]int{"today": 1, "7d": 7, "30d": 30}

// groupTraffic 是后台统计分组流量的状态；StartGroupTraffic 之后才有。
type groupTraffic struct {
	src     kernel.TrafficSource
	counter traffic.Counter
	rev     int64 // 下面的 resolve 对应的已应用版本
	resolve traffic.Resolve
	done    chan struct{}
}

func (s *Server) day(t time.Time) string { return t.Format("2006-01-02") }

// StartGroupTraffic 每隔 poll 读一次内核的连接，按分组累计流量，每隔 flush 写一次数据库；
// ctx 结束时再写一次。内核不支持时不启动。
func (s *Server) StartGroupTraffic(ctx context.Context, poll, flush time.Duration) {
	src, ok := s.Applier.Kernel.(kernel.TrafficSource)
	if !ok {
		return
	}
	g := &groupTraffic{src: src, done: make(chan struct{})}
	s.traffic = g
	// 启动时先读一次作为起点：之后新建的连接从头计入
	s.pollTraffic(ctx)
	go func() {
		defer close(g.done)
		pt, ft := time.NewTicker(poll), time.NewTicker(flush)
		defer pt.Stop()
		defer ft.Stop()
		for {
			select {
			case <-ctx.Done():
				fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				s.flushTraffic(fctx)
				cancel()
				return
			case <-pt.C:
				s.pollTraffic(ctx)
			case <-ft.C:
				s.flushTraffic(ctx)
			}
		}
	}()
}

// WaitGroupTraffic 等后台统计在 ctx 结束后把最后一批写进数据库（关数据库之前调用）。
func (s *Server) WaitGroupTraffic() {
	if s.traffic != nil {
		<-s.traffic.done
	}
}

func (s *Server) pollTraffic(ctx context.Context) {
	g := s.traffic
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conns, err := g.src.ConnectionTraffic(pctx)
	if err != nil {
		// 内核暂时不通时跳过这一次，看门狗会报告内核状态
		return
	}
	resolve, err := s.trafficResolver(ctx)
	if err != nil {
		s.logError("读取已应用配置失败，这次的分组流量没有记", err)
		return
	}
	g.counter.Observe(s.day(s.now()), conns, resolve)
}

// trafficResolver 按已应用配置把分组名换成 ID；配置版本不变时复用上次的。
func (s *Server) trafficResolver(ctx context.Context) (traffic.Resolve, error) {
	g := s.traffic
	st, err := s.Store.State(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return traffic.Resolver(nil), nil
	}
	if err != nil {
		return nil, err
	}
	if g.resolve != nil && g.rev == st.AppliedRevisionID {
		return g.resolve, nil
	}
	rev, err := s.Store.Revision(ctx, st.AppliedRevisionID)
	if err != nil {
		return nil, err
	}
	g.rev, g.resolve = rev.ID, traffic.Resolver(rev.Snapshot.Groups)
	return g.resolve, nil
}

func (s *Server) flushTraffic(ctx context.Context) {
	g := s.traffic
	rows := g.counter.Take()
	if err := s.Store.AddGroupTraffic(ctx, rows); err != nil {
		g.counter.Restore(rows)
		s.logError("分组流量写入数据库失败，下次再写", err)
		return
	}
	keep := s.day(s.now().AddDate(0, 0, -(trafficKeepDays - 1)))
	if err := s.Store.PruneGroupTraffic(ctx, keep); err != nil {
		s.logError("清理过期的分组流量失败", err)
	}
}

func (s *Server) logError(msg string, err error) {
	if s.Log != nil {
		s.Log.Error(msg, "err", err)
	}
}

type groupTrafficResp struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"` // 不支持的原因
	Range     string `json:"range"`
	Since     string `json:"since"` // 统计起始日（服务器时区）
	traffic.Summary
}

func (s *Server) getGroupTraffic(w http.ResponseWriter, r *http.Request) {
	rg := r.URL.Query().Get("range")
	if rg == "" {
		rg = "today"
	}
	days, ok := trafficRanges[rg]
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "range 只能是 today、7d 或 30d", nil)
		return
	}
	since := s.day(s.now().AddDate(0, 0, -(days - 1)))
	resp := groupTrafficResp{Range: rg, Since: since, Summary: traffic.Summarize(nil, nil)}
	if s.traffic == nil {
		resp.Reason = fmt.Sprintf("当前内核 %s 不支持分组流量统计", s.Applier.Kernel.Name())
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.Supported = true
	ctx := r.Context()
	rows, err := s.Store.GroupTrafficSince(ctx, since)
	if err != nil {
		s.internal(w, err)
		return
	}
	for _, p := range s.traffic.counter.Pending() {
		if p.Day >= since {
			rows = append(rows, p)
		}
	}
	applied, _, _, err := s.appliedSnapshot(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}
	resp.Summary = traffic.Summarize(rows, groupNamesByID(applied.Groups))
	writeJSON(w, http.StatusOK, resp)
}

func groupNamesByID(groups []model.Group) map[string]string {
	m := make(map[string]string, len(groups))
	for _, g := range groups {
		m[g.ID] = g.Name
	}
	return m
}
