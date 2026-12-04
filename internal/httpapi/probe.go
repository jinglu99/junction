package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jinglu99/junction/internal/check"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/probe"
	"github.com/jinglu99/junction/internal/store"
)

type probeResult struct {
	OK      bool                    `json:"ok"`
	Version int64                   `json:"version,omitempty"`
	Report  *probe.Report           `json:"report,omitempty"`
	Code    string                  `json:"code,omitempty"` // conflict：探测期间配置被改了；nothing：一个节点都没探测到
	Message string                  `json:"message,omitempty"`
	Errors  []model.ValidationError `json:"errors,omitempty"`
}

// probeRegions 出口地区探测：经订阅里的每个节点请求探测地址，读出出口所在的国家，
// 把结果和生成的地区分组写进工作副本（一处未应用的修改）。以 text/event-stream 推送进度：
// 先发一条 start（节点总数），每探测完一个节点发一条 node，最后一条是 result。页面断开时停止探测，不写入。
func (s *Server) probeRegions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SubscriptionID string `json:"subscriptionId"`
	}
	if !decode(w, r, &body) {
		return
	}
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
	nodes, e := s.probeNodes(r.Context(), wk.Snapshot, body.SubscriptionID)
	if e != nil {
		status := http.StatusUnprocessableEntity
		if e.Code == "not_found" {
			status = http.StatusNotFound
		}
		writeError(w, status, e.Code, e.Message, nil)
		return
	}
	if _, busy := s.probing.LoadOrStore(body.SubscriptionID, struct{}{}); busy {
		writeError(w, http.StatusLocked, "locked", "这个订阅正在探测中，请等它结束", nil)
		return
	}
	defer s.probing.Delete(body.SubscriptionID)

	stream := newEventStream(w)
	stream.send("start", map[string]int{"total": len(nodes)})
	p := probe.New(s.ProbeURL)
	p.OnResult = func(x probe.NodeResult) { stream.send("node", x) }
	results := p.Probe(r.Context(), nodes) // 页面断开就不再探测，也不写入
	if r.Context().Err() != nil {
		return
	}
	stream.send("result", s.saveProbe(r.Context(), ver, body.SubscriptionID, results, false))
}

// probeNodes 给出一个订阅里每个节点的拨号方式（按节点名排序）。订阅不存在、内核不支持、读不到节点时返回错误。
func (s *Server) probeNodes(ctx context.Context, snap model.Snapshot, subID string) ([]probe.Node, *apiError) {
	if findSub(snap, subID) < 0 {
		return nil, &apiError{Code: "not_found", Message: "订阅不存在（可能已在其他页面删除），请刷新"}
	}
	d, supported := s.Applier.Kernel.(kernel.NodeDialer)
	if !supported || s.ProbeURL == "" {
		return nil, &apiError{Code: "unsupported", Message: "当前内核不支持出口地区探测"}
	}
	dials, err := d.NodeDialers(ctx, snap, subID)
	if err != nil {
		return nil, &apiError{Code: "invalid", Message: err.Error()}
	}
	names := make([]string, 0, len(dials))
	for name := range dials {
		names = append(names, name)
	}
	slices.Sort(names)
	nodes := make([]probe.Node, 0, len(names))
	for _, name := range names {
		nodes = append(nodes, probe.Node{Name: name, Dial: dials[name]})
	}
	return nodes, nil
}

// saveProbe 把探测结果和生成的地区分组写进工作副本；工作副本已不是 ver 版本时不写。
// skipUnchanged 为 true 时，结果与上次相同（只差探测时间）就不写，返回 code=unchanged。
func (s *Server) saveProbe(ctx context.Context, ver int64, subID string, results []probe.NodeResult, skipUnchanged bool) probeResult {
	okCount := 0
	for _, x := range results {
		if x.Country != "" {
			okCount++
		}
	}
	if okCount == 0 {
		return probeResult{Code: "nothing", Message: "没有一个节点探测成功，配置没有改动。检查节点是否能用，或者换个探测地址（PROBE_URL）"}
	}
	// 探测期间页面可能改过配置：按 If-Match 的规则拒绝写入，让用户刷新后重新探测
	wk, err := s.Store.Working(ctx)
	if err != nil || wk.Version != ver {
		return probeResult{Code: "conflict", Message: "探测期间配置已在其他页面被修改，请刷新后重新探测"}
	}
	after := model.Clone(wk.Snapshot)
	rep := probe.ApplyRegions(&after, subID, results, s.now(), func() string { return newID("g") })
	if skipUnchanged && sameIgnoringProbeTime(wk.Snapshot, after) {
		return probeResult{OK: true, Code: "unchanged", Version: ver, Report: &rep}
	}
	if errs := check.Introduced(wk.Snapshot, after); len(errs) > 0 {
		return probeResult{Code: "invalid", Message: "生成的分组没有通过检查：" + errs[0].Message, Errors: errs}
	}
	nv, err := s.Store.SaveWorking(ctx, after, ver)
	switch {
	case errors.Is(err, store.ErrConflict):
		return probeResult{Code: "conflict", Message: store.ErrConflict.Error()}
	case err != nil:
		if s.Log != nil {
			s.Log.Error("保存探测结果出错", "err", err)
		}
		return probeResult{Message: "保存探测结果失败：" + err.Error()}
	}
	return probeResult{OK: true, Version: nv, Report: &rep}
}

// sameIgnoringProbeTime 判断两份快照除了探测时间之外是否相同。
func sameIgnoringProbeTime(a, b model.Snapshot) bool {
	strip := func(s model.Snapshot) model.Snapshot {
		s = model.Clone(s)
		for i := range s.NodeRegions {
			s.NodeRegions[i].ProbedAt = 0
		}
		return s
	}
	return model.Hash(strip(a)) == model.Hash(strip(b))
}
