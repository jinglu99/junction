package httpapi

import (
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
	i := findSub(wk.Snapshot, body.SubscriptionID)
	if i < 0 {
		writeError(w, http.StatusNotFound, "not_found", "订阅不存在（可能已在其他页面删除），请刷新", nil)
		return
	}
	d, supported := s.Applier.Kernel.(kernel.NodeDialer)
	if !supported || s.ProbeURL == "" {
		writeError(w, http.StatusUnprocessableEntity, "unsupported", "当前内核不支持出口地区探测", nil)
		return
	}
	dials, err := d.NodeDialers(r.Context(), wk.Snapshot, body.SubscriptionID)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
		return
	}
	if _, busy := s.probing.LoadOrStore(body.SubscriptionID, struct{}{}); busy {
		writeError(w, http.StatusLocked, "locked", "这个订阅正在探测中，请等它结束", nil)
		return
	}
	defer s.probing.Delete(body.SubscriptionID)

	sub := wk.Snapshot.Subscriptions[i]
	names := make([]string, 0, len(dials))
	for name := range dials {
		names = append(names, name)
	}
	slices.Sort(names)
	nodes := make([]probe.Node, 0, len(names))
	for _, name := range names {
		nodes = append(nodes, probe.Node{Name: name, Dial: dials[name]})
	}

	stream := newEventStream(w)
	stream.send("start", map[string]int{"total": len(nodes)})
	p := probe.New(s.ProbeURL)
	p.OnResult = func(x probe.NodeResult) { stream.send("node", x) }
	results := p.Probe(r.Context(), nodes) // 页面断开就不再探测，也不写入
	if r.Context().Err() != nil {
		return
	}
	okCount := 0
	for _, x := range results {
		if x.Country != "" {
			okCount++
		}
	}
	if okCount == 0 {
		stream.send("result", probeResult{Code: "nothing", Message: "没有一个节点探测成功，配置没有改动。检查节点是否能用，或者换个探测地址（PROBE_URL）"})
		return
	}
	// 探测期间页面可能改过配置：按 If-Match 的规则拒绝写入，让用户刷新后重新探测
	wk, err = s.Store.Working(r.Context())
	if err != nil || wk.Version != ver {
		stream.send("result", probeResult{Code: "conflict", Message: "探测期间配置已在其他页面被修改，请刷新后重新探测"})
		return
	}
	after := model.Clone(wk.Snapshot)
	rep := probe.ApplyRegions(&after, sub.ID, results, s.now(), func() string { return newID("g") })
	if errs := check.Introduced(wk.Snapshot, after); len(errs) > 0 {
		stream.send("result", probeResult{Code: "invalid", Message: "生成的分组没有通过检查：" + errs[0].Message, Errors: errs})
		return
	}
	nv, err := s.Store.SaveWorking(r.Context(), after, ver)
	switch {
	case errors.Is(err, store.ErrConflict):
		stream.send("result", probeResult{Code: "conflict", Message: store.ErrConflict.Error()})
	case err != nil:
		s.Log.Error("保存探测结果出错", "err", err)
		stream.send("result", probeResult{Message: "保存探测结果失败：" + err.Error()})
	default:
		stream.send("result", probeResult{OK: true, Version: nv, Report: &rep})
	}
}
