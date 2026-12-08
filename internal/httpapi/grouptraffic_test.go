package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

type fakeTrafficKernel struct {
	fakeKernel
	mu    sync.Mutex
	conns []kernel.ConnTraffic
	err   error
}

func (k *fakeTrafficKernel) ConnectionTraffic(context.Context) ([]kernel.ConnTraffic, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.conns, k.err
}

func (k *fakeTrafficKernel) fail(err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.err = err
}

func (k *fakeTrafficKernel) set(conns ...kernel.ConnTraffic) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.conns = conns
}

func trafficSnap() model.Snapshot {
	s := snap()
	s.Groups = append(s.Groups, model.Group{ID: "g2", Name: "香港", Type: model.GroupSelect, Members: []string{"DIRECT"}})
	return s
}

func getTraffic(t *testing.T, e *env, rg string) (int, groupTrafficResp) {
	t.Helper()
	code, b := e.do("GET", "/api/traffic/groups?range="+rg, nil)
	var resp groupTrafficResp
	json.Unmarshal(b, &resp)
	return code, resp
}

func TestGroupTraffic(t *testing.T) {
	k := &fakeTrafficKernel{fakeKernel: fakeKernel{cacheDir: t.TempDir(), loaded: []string{}}}
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)
	var s *Server
	r := newEnvFor(t, k, trafficSnap(), func(x *Server) { s = x; s.Now = func() time.Time { return now } })
	r.env.login()
	ctx := context.Background()

	// 管理服务启动前已有的连接只记起点
	k.set(kernel.ConnTraffic{ID: "a", Chains: []string{"HK 01", "香港", "代理"}, Upload: 100, Download: 1000})
	ctx2, cancel := context.WithCancel(ctx)
	s.StartGroupTraffic(ctx2, time.Hour, time.Hour)
	k.set(kernel.ConnTraffic{ID: "a", Chains: []string{"HK 01", "香港", "代理"}, Upload: 110, Download: 1100},
		kernel.ConnTraffic{ID: "b", Chains: []string{"DIRECT"}, Upload: 1, Download: 2})
	s.pollTraffic(ctx)
	k.fail(errors.New("内核不通"))
	s.pollTraffic(ctx)

	// 还没写库时也能查到
	code, resp := getTraffic(t, r.env, "today")
	if code != 200 || !resp.Supported || resp.Since != "2026-12-05" || resp.Total.Upload != 11 || resp.Total.Download != 102 ||
		resp.Ungrouped.Download != 2 || len(resp.Groups) != 2 || resp.Groups[0].Download != 100 {
		t.Fatalf("today = %d %+v", code, resp)
	}

	s.flushTraffic(ctx)
	// 历史数据：8 天前的不在近 7 天里；已删除的分组标出来
	if err := r.env.st.AddGroupTraffic(ctx, []store.GroupTraffic{
		{Day: "2026-11-30", Key: "g1", Name: "代理", Download: 5},
		{Day: "2026-11-27", Key: "g1", Name: "代理", Download: 7},
		{Day: "2026-12-01", Key: "gone", Name: "旧分组", Download: 1},
	}); err != nil {
		t.Fatal(err)
	}
	_, resp = getTraffic(t, r.env, "7d")
	if resp.Since != "2026-11-29" || len(resp.Groups) != 3 || resp.Groups[0].Key != "g1" || resp.Groups[0].Download != 105 || !resp.Groups[2].Removed {
		t.Errorf("7d = %+v", resp)
	}
	_, resp = getTraffic(t, r.env, "30d")
	if resp.Groups[0].Download != 112 {
		t.Errorf("30d = %+v", resp)
	}
	if code, _ := r.env.do("GET", "/api/traffic/groups?range=1y", nil); code != 400 {
		t.Errorf("不认识的范围 = %d", code)
	}
	if code, resp := getTraffic(t, r.env, ""); code != 200 || resp.Range != "today" {
		t.Errorf("默认范围 = %d %+v", code, resp)
	}

	// 结束时把最后一批写进数据库，并清理 90 天以前的
	r.env.st.AddGroupTraffic(ctx, []store.GroupTraffic{{Day: "2026-09-06", Key: "g1", Name: "代理", Download: 1}})
	k.fail(nil)
	k.set(kernel.ConnTraffic{ID: "c", Chains: []string{"x", "香港"}, Download: 9})
	s.pollTraffic(ctx)
	cancel()
	s.WaitGroupTraffic()
	rows, _ := r.env.st.GroupTrafficSince(ctx, "2000-01-01")
	var hk int64
	for _, row := range rows {
		if row.Day < "2026-09-07" {
			t.Errorf("90 天以前的应已清理：%+v", row)
		}
		if row.Key == "g2" {
			hk += row.Download
		}
	}
	if hk != 109 {
		t.Errorf("香港累计 = %d，期望 109：%+v", hk, rows)
	}
}

func TestGroupTrafficUnsupported(t *testing.T) {
	var s *Server
	r := newEnvFor(t, &fakeKernel{cacheDir: t.TempDir(), loaded: []string{}}, snap(), func(x *Server) { s = x })
	r.env.login()
	s.StartGroupTraffic(context.Background(), time.Hour, time.Hour)
	s.WaitGroupTraffic()
	code, resp := getTraffic(t, r.env, "today")
	if code != 200 || resp.Supported || resp.Reason == "" || resp.Groups == nil {
		t.Errorf("不支持时 = %d %+v", code, resp)
	}
}

func TestGroupTrafficFlushFails(t *testing.T) {
	k := &fakeTrafficKernel{fakeKernel: fakeKernel{cacheDir: t.TempDir(), loaded: []string{}}}
	var s *Server
	r := newEnvFor(t, k, trafficSnap(), func(x *Server) { s = x })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.StartGroupTraffic(ctx, time.Hour, time.Hour)
	s.pollTraffic(ctx)
	k.set(kernel.ConnTraffic{ID: "a", Chains: []string{"x", "香港"}, Download: 3})
	s.pollTraffic(ctx)
	r.env.st.Close()
	s.flushTraffic(ctx)
	if p := s.traffic.counter.Pending(); len(p) != 2 {
		t.Errorf("写库失败后增量应留着：%+v", p)
	}
	s.pollTraffic(ctx) // 读不到已应用配置时跳过，不应崩溃
}
