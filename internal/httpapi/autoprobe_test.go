package httpapi

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

// countingProbeKernel 记下读了几次节点（每次探测读一次），节点的拨号可以随时换。
type countingProbeKernel struct {
	fakeProbeKernel
	mu    sync.Mutex
	calls atomic.Int32
}

func (k *countingProbeKernel) NodeDialers(context.Context, model.Snapshot, string) (map[string]kernel.Dial, error) {
	k.calls.Add(1)
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.dials, k.err
}

func (k *countingProbeKernel) setDials(d map[string]kernel.Dial) {
	k.mu.Lock()
	k.dials = d
	k.mu.Unlock()
}

// autoProbeEnv：订阅 s1「机场」已经探测过（有地区分组）并应用。
func autoProbeEnv(t *testing.T) (*ruleEnv, *Server, *countingProbeKernel) {
	t.Helper()
	k := &countingProbeKernel{}
	k.dials = map[string]kernel.Dial{"a": countryDial(t, "HK"), "b": countryDial(t, "JP")}
	var srv *Server
	r := newEnvFor(t, k, snap(), func(s *Server) { s.ProbeURL = "http://ipinfo.test/json"; srv = s })
	r.login()
	if _, evs, _ := r.probeSSE("s1", "1"); !resultOf(t, evs).OK {
		t.Fatal("首次探测失败")
	}
	if _, _, evs := r.applySSE(`{"message":"探测"}`); !lastResult(t, evs).OK {
		t.Fatal("应用失败")
	}
	k.calls.Store(0)
	return r, srv, k
}

func groupNames(t *testing.T, r *ruleEnv) []string {
	t.Helper()
	wk, _ := r.st.Working(context.Background())
	var names []string
	for _, g := range wk.Snapshot.Groups {
		names = append(names, g.Name)
	}
	return names
}

// changeURL 改订阅地址（直接改工作副本）后经接口应用。
func changeURL(t *testing.T, r *ruleEnv, url string) {
	t.Helper()
	wk, _ := r.st.Working(context.Background())
	snap := model.Clone(wk.Snapshot)
	snap.Subscriptions[0].URL = url
	if _, err := r.st.SaveWorking(context.Background(), snap, wk.Version); err != nil {
		t.Fatal(err)
	}
	if _, _, evs := r.applySSE(`{"message":"换订阅地址"}`); !lastResult(t, evs).OK {
		t.Fatal("应用失败")
	}
}

func TestProbePolicyAPI(t *testing.T) {
	r, _, _ := autoProbeEnv(t)
	if code, b := r.do("GET", "/api/probe-policy", nil); code != 200 || string(b) != `{"onUrlChange":true,"daily":false,"dailyTime":"04:00"}`+"\n" {
		t.Errorf("默认：%d %s", code, b)
	}
	if code, b := r.do("PUT", "/api/probe-policy", map[string]any{"daily": true, "dailyTime": "4点"}); code != 422 || !strings.Contains(string(b), "HH:MM") {
		t.Errorf("时间不对：%d %s", code, b)
	}
	if code, b := r.do("PUT", "/api/probe-policy", "x"); code != 400 {
		t.Errorf("不是 JSON：%d %s", code, b)
	}
	if code, b := r.do("PUT", "/api/probe-policy", map[string]any{"onUrlChange": false, "daily": true, "dailyTime": "05:30"}); code != 200 {
		t.Errorf("保存：%d %s", code, b)
	}
	if _, b := r.do("GET", "/api/probe-policy", nil); string(b) != `{"onUrlChange":false,"daily":true,"dailyTime":"05:30"}`+"\n" {
		t.Errorf("读回：%s", b)
	}
	r.st.SetSetting(context.Background(), ProbePolicyKey, "{")
	if code, b := r.do("GET", "/api/probe-policy", nil); code != 500 || !strings.Contains(string(b), "自动探测策略格式不对") {
		t.Errorf("坏策略：%d %s", code, b)
	}
}

func TestProbedAndURLChanged(t *testing.T) {
	prev := model.Snapshot{
		Subscriptions: []model.Subscription{{ID: "s1", URL: "https://a/1"}, {ID: "s2", URL: "https://a/2"}, {ID: "s3", URL: "https://a/3"}},
		Groups: []model.Group{
			{ID: "g1", Providers: []string{"s1"}, Auto: "region"},
			{ID: "g2", Providers: []string{"s2"}},                       // 手动建的分组不算
			{ID: "g3", Providers: []string{"s1", "s3"}, Auto: "region"}, // 不是单个订阅的不算
		},
	}
	if got := probedSubscriptions(prev); !reflect.DeepEqual(got, []string{"s1"}) {
		t.Errorf("探测过的 = %v", got)
	}
	cur := model.Clone(prev)
	cur.Subscriptions[0].URL = "https://b/1"
	cur.Subscriptions[1].URL = "https://b/2"
	if got := urlChanged(prev, cur); !reflect.DeepEqual(got, []string{"s1"}) {
		t.Errorf("地址变了的 = %v", got)
	}
	// 新加的订阅（应用前没有）不算
	cur.Subscriptions = append(cur.Subscriptions, model.Subscription{ID: "s4", URL: "https://b/4"})
	cur.Groups = append(cur.Groups, model.Group{ID: "g4", Providers: []string{"s4"}, Auto: "fallback"})
	if got := urlChanged(prev, cur); !reflect.DeepEqual(got, []string{"s1"}) {
		t.Errorf("新订阅不应算：%v", got)
	}
	if got := urlChanged(prev, prev); got != nil {
		t.Errorf("没变：%v", got)
	}
}

func TestAutoProbeAfterURLChange(t *testing.T) {
	r, _, k := autoProbeEnv(t)
	// 换了机场：原来日本的节点现在也在香港
	k.setDials(map[string]kernel.Dial{"a": countryDial(t, "HK"), "b": countryDial(t, "HK")})
	changeURL(t, r, "https://new.example/sub")
	eventually(t, "日本分组被删掉", func() bool { return !slices.Contains(groupNames(t, r), "机场-日本") })
	if k.calls.Load() != 1 {
		t.Errorf("探测了 %d 次", k.calls.Load())
	}
	// 没开“保存即应用”：留作未应用的修改
	_, b := r.do("GET", "/api/state", nil)
	if !strings.Contains(string(b), `"pending":[{`) {
		t.Errorf("应有未应用的修改：%s", b)
	}
}

func TestAutoProbeAutoApply(t *testing.T) {
	r, _, k := autoProbeEnv(t)
	r.st.SetAutoApply(context.Background(), true)
	k.setDials(map[string]kernel.Dial{"a": countryDial(t, "HK"), "b": countryDial(t, "HK")})
	changeURL(t, r, "https://new.example/sub")
	eventually(t, "自动应用", func() bool {
		_, b := r.do("GET", "/api/revisions", nil)
		return strings.Contains(string(b), "自动探测出口地区：机场")
	})
	if _, b := r.do("GET", "/api/state", nil); !strings.Contains(string(b), `"pending":[]`) {
		t.Errorf("应已应用：%s", b)
	}
}

func TestAutoProbeSkipped(t *testing.T) {
	t.Run("关着“地址变化后探测”", func(t *testing.T) {
		r, _, k := autoProbeEnv(t)
		r.do("PUT", "/api/probe-policy", map[string]any{"onUrlChange": false, "dailyTime": "04:00"})
		changeURL(t, r, "https://new.example/sub")
		time.Sleep(200 * time.Millisecond)
		if n := k.calls.Load(); n != 0 {
			t.Errorf("不应探测：%d 次", n)
		}
	})
	t.Run("地址没变", func(t *testing.T) {
		r, _, k := autoProbeEnv(t)
		wk, _ := r.st.Working(context.Background())
		s := model.Clone(wk.Snapshot)
		s.Rules[0].Note = "改个备注"
		r.st.SaveWorking(context.Background(), s, wk.Version)
		r.applySSE(`{"message":"改备注"}`)
		time.Sleep(200 * time.Millisecond)
		if n := k.calls.Load(); n != 0 {
			t.Errorf("不应探测：%d 次", n)
		}
	})
}

func TestAutoProbeOutcomes(t *testing.T) {
	ctx := context.Background()
	r, s, k := autoProbeEnv(t)
	ver := func() int64 { wk, _ := r.st.Working(ctx); return wk.Version }
	v := ver()
	if got := s.autoProbe(ctx, "s1", "测试"); got != "无变化" || ver() != v {
		t.Errorf("结果相同：%q，版本 %d → %d", got, v, ver())
	}
	s.probing.Store("s1", struct{}{})
	if got := s.autoProbe(ctx, "s1", "测试"); got != "已放弃：这个订阅正在探测中" {
		t.Errorf("正在探测：%q", got)
	}
	s.probing.Delete("s1")
	k.setDials(map[string]kernel.Dial{"a": deadDial})
	if got := s.autoProbe(ctx, "s1", "测试"); !strings.HasPrefix(got, "失败：没有一个节点探测成功") {
		t.Errorf("都没探测到：%q", got)
	}
	if got := s.autoProbe(ctx, "s9", "测试"); !strings.HasPrefix(got, "失败：订阅不存在") {
		t.Errorf("订阅不存在：%q", got)
	}
	k.setDials(map[string]kernel.Dial{"a": countryDial(t, "JP"), "b": countryDial(t, "JP")})
	if got := s.autoProbe(ctx, "s1", "测试"); !strings.HasPrefix(got, "更新了分组：机场-日本、机场-未分类（未应用）") {
		t.Errorf("更新：%q", got)
	}
	s.ProbeURL = ""
	if got := s.autoProbe(ctx, "s1", "测试"); got != "失败：当前内核不支持出口地区探测" {
		t.Errorf("不支持：%q", got)
	}
}

func TestDailyProbe(t *testing.T) {
	r, s, k := autoProbeEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 4, 30, 0, 0, time.Local)
	s.Now = func() time.Time { return now }
	// 关着：不探测
	s.dailyProbeTick(ctx)
	if k.calls.Load() != 0 {
		t.Fatal("关着时不应探测")
	}
	r.do("PUT", "/api/probe-policy", map[string]any{"onUrlChange": true, "daily": true, "dailyTime": "04:00"})
	for _, c := range []struct {
		at   string
		want int32
	}{
		{"03:59", 0}, // 还没到
		{"04:30", 1}, // 到点后一小时内：探测一次
		{"04:40", 1}, // 今天做过了
		{"05:00", 1}, // 过了那一小时
	} {
		t0, _ := time.ParseInLocation("15:04", c.at, time.Local)
		now = time.Date(2026, 12, 3, t0.Hour(), t0.Minute(), 0, 0, time.Local)
		s.dailyProbeTick(ctx)
		if n := k.calls.Load(); n != c.want {
			t.Errorf("%s：探测了 %d 次，期望 %d", c.at, n, c.want)
		}
	}
	// 第二天再来一次
	now = time.Date(2026, 12, 4, 4, 5, 0, 0, time.Local)
	s.dailyProbeTick(ctx)
	if n := k.calls.Load(); n != 2 {
		t.Errorf("第二天：%d 次", n)
	}
	// 定时器跑起来不出错
	cctx, cancel := context.WithCancel(ctx)
	s.StartAutoProbe(cctx, time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	cancel()
}
