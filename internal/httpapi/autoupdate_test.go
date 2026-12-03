package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/autoupdate"
	"github.com/jinglu99/junction/internal/store"
)

func mihomoReleases(path string) (int, string) {
	if strings.HasPrefix(path, "/repos/MetaCubeX/mihomo/releases") {
		return 200, ghReleases
	}
	return 404, "{}"
}

func (e *env) policy() updatePolicyResp {
	e.t.Helper()
	code, b := e.do("GET", "/api/kernel/update-policy", nil)
	var r updatePolicyResp
	if err := json.Unmarshal(b, &r); code != 200 || err != nil {
		e.t.Fatalf("读更新策略：%d %s", code, b)
	}
	return r
}

func (e *env) putPolicy(p autoupdate.Policy) (int, []byte) {
	e.t.Helper()
	return e.do("PUT", "/api/kernel/update-policy", p)
}

func (e *env) kernelNewVersion() string {
	e.t.Helper()
	_, b := e.do("GET", "/api/kernel", nil)
	var k kernelResp
	json.Unmarshal(b, &k)
	return k.NewVersion
}

func (e *env) history() []store.KernelUpdate {
	e.t.Helper()
	_, b := e.do("GET", "/api/kernel/update-history", nil)
	var list []store.KernelUpdate
	json.Unmarshal(b, &list)
	return list
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等不到：%s", what)
}

// windowAround 是包含（in 为 true）或不包含此刻的一个时间窗口。
func windowAround(in bool) (string, string) {
	now := time.Now()
	if in {
		return now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04")
	}
	return now.Add(2 * time.Hour).Format("15:04"), now.Add(3 * time.Hour).Format("15:04")
}

func TestUpdatePolicyAPI(t *testing.T) {
	e, _ := updateEnv(t)
	r := e.policy()
	if r.Policy != autoupdate.DefaultPolicy() || r.Status != (autoupdate.Status{}) || r.Timezone == "" {
		t.Errorf("默认 = %+v", r)
	}
	for _, c := range []struct {
		body any
		code int
		want string
	}{
		{map[string]any{"windowStart": "25:00"}, 422, "HH:MM"},
		{map[string]any{"maxConnections": 0}, 422, "1–100000"},
		{"不是对象", 400, "不是合法的 JSON"},
	} {
		code, b := e.do("PUT", "/api/kernel/update-policy", c.body)
		if code != c.code || !strings.Contains(string(b), c.want) {
			t.Errorf("%v：%d %s", c.body, code, b)
		}
	}
	// 只传部分字段时，其余按默认值
	code, b := e.do("PUT", "/api/kernel/update-policy", map[string]any{"auto": true, "notify": false})
	want := autoupdate.DefaultPolicy()
	want.Auto, want.Notify = true, false
	if code != 200 || e.policy().Policy != want {
		t.Errorf("保存：%d %s；读回 %+v", code, b, e.policy().Policy)
	}
	// 存坏了的策略报错而不是悄悄用默认值
	e.st.SetSetting(context.Background(), UpdatePolicyKey, "{")
	if code, b := e.do("GET", "/api/kernel/update-policy", nil); code != 500 || !strings.Contains(string(b), "更新策略格式不对") {
		t.Errorf("坏策略：%d %s", code, b)
	}
}

func TestAutoUpdateNotifyAndRun(t *testing.T) {
	e, ctl := updateEnvWith(t, mihomoReleases)
	conns := 3
	e.api.Connections = func(context.Context) (int, error) { return conns, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.api.StartAutoUpdate(ctx, time.Hour)

	// 启动时检查一次：有新稳定版 v1.19.35（预发布版不算），默认开着提醒
	eventually(t, "提醒新版本", func() bool { return e.kernelNewVersion() == "v1.19.35" })
	if st := e.policy().Status; st.Latest != "v1.19.35" || st.CheckedAt == 0 || st.Waiting != "" {
		t.Errorf("状态 = %+v", st)
	}

	// 关掉提醒：不再提醒
	p := autoupdate.DefaultPolicy()
	p.Notify = false
	if code, b := e.putPolicy(p); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	if v := e.kernelNewVersion(); v != "" {
		t.Errorf("关掉提醒后仍提醒 %s", v)
	}

	// 开自动更新，但不在空闲时段：等着
	p.Auto, p.ViaProxy = true, true
	p.WindowStart, p.WindowEnd = windowAround(false)
	e.putPolicy(p)
	eventually(t, "等空闲时段", func() bool { return strings.Contains(e.policy().Status.Waiting, "等空闲时段") })
	// 在空闲时段，但连接太多：还等着
	p.WindowStart, p.WindowEnd = windowAround(true)
	conns = 50
	e.putPolicy(p)
	eventually(t, "等连接少", func() bool { return strings.Contains(e.policy().Status.Waiting, "当前有 50 个活动连接") })
	if len(ctl.calls) != 0 {
		t.Fatalf("不该更新：%v", ctl.calls)
	}

	// 空闲了：自动更新，记为自动；更新后已是最新，不再提醒也不再等
	conns = 3
	e.putPolicy(p)
	eventually(t, "自动更新", func() bool { h := e.history(); return len(h) == 1 })
	h := e.history()[0]
	if h.Source != store.SourceAuto || h.Result != store.UpdateUpdated || h.To != "v1.19.35" {
		t.Errorf("历史 = %+v", h)
	}
	if ctl.calls[0] != "update mihomo-v1.19.35-proxy" {
		t.Errorf("调用 = %v", ctl.calls)
	}
	eventually(t, "重新检查", func() bool { st := e.policy().Status; return st.Latest == "" && st.Waiting == "" })
}

func TestAutoUpdateFailedVersionNotRetried(t *testing.T) {
	e, ctl := updateEnvWith(t, mihomoReleases)
	ctl.stuck = "v1.19.34" // 新版本起来后报的版本号不对：自动切回
	e.api.Connections = func(context.Context) (int, error) { return 0, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := autoupdate.DefaultPolicy()
	p.Auto = true
	p.WindowStart, p.WindowEnd = windowAround(true)
	e.putPolicy(p)
	e.api.StartAutoUpdate(ctx, time.Hour)
	eventually(t, "自动更新被切回", func() bool { h := e.history(); return len(h) == 1 && h[0].Result == store.UpdateRolledBack })
	eventually(t, "不再重试", func() bool {
		return strings.Contains(e.policy().Status.Waiting, "自动更新到 v1.19.35 没有成功过")
	})
	e.api.autoUpdate.Tick(ctx)
	if n := len(e.history()); n != 1 {
		t.Errorf("又自动更新了：%d 条历史", n)
	}
	// 提醒还在：手动更新仍可以
	if v := e.kernelNewVersion(); v != "v1.19.35" {
		t.Errorf("提醒 = %q", v)
	}
}

func TestManualUpdateUsesPolicyProxyAndRechecks(t *testing.T) {
	e, ctl := updateEnvWith(t, mihomoReleases)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.api.StartAutoUpdate(ctx, time.Hour)
	eventually(t, "提醒新版本", func() bool { return e.kernelNewVersion() == "v1.19.35" })
	p := autoupdate.DefaultPolicy()
	p.ViaProxy = true
	e.putPolicy(p)
	_, evs, _ := e.updateSSE("/api/kernel/update", `{"version":"v1.19.35"}`)
	if out, _ := outcomeOf(t, evs); !out.OK || ctl.calls[0] != "update mihomo-v1.19.35-proxy" {
		t.Errorf("结果 %+v，调用 %v", out, ctl.calls)
	}
	if h := e.history(); h[0].Source != store.SourceManual {
		t.Errorf("历史 = %+v", h)
	}
	// 手动更新过就重新检查：已经是最新，提醒消失
	eventually(t, "提醒消失", func() bool { return e.kernelNewVersion() == "" })
}

func TestLatestStableAndAutoUpdateGuards(t *testing.T) {
	e, _ := updateEnvWith(t, mihomoReleases)
	if v, err := e.api.latestStable(context.Background()); v != "v1.19.35" || err != nil {
		t.Errorf("latestStable = %q, %v", v, err)
	}
	e.api.Watchdog = nil
	e.api.Kernels.Root = t.TempDir()
	if _, err := e.api.latestStable(context.Background()); err == nil || !strings.Contains(err.Error(), "不知道正在用的版本") {
		t.Errorf("没有当前版本：%v", err)
	}
	e.api.Releases = nil
	if _, err := e.api.latestStable(context.Background()); err == nil {
		t.Error("没有发布源应报错")
	}

	e.api.updating.Lock()
	if err := e.api.autoUpdateKernel(context.Background(), "v1.19.35", false); err == nil || !strings.Contains(err.Error(), "正有一次更新") {
		t.Errorf("正在更新：%v", err)
	}
	e.api.updating.Unlock()
	e.api.Controller = nil
	if err := e.api.autoUpdateKernel(context.Background(), "v1.19.35", false); err == nil || !strings.Contains(err.Error(), "没有监管内核的服务") {
		t.Errorf("没有监管者：%v", err)
	}
}

func TestAutoUpdateWithoutConnections(t *testing.T) {
	// 读不到连接数的环境：只检查和提醒，不自动更新
	e, ctl := updateEnvWith(t, mihomoReleases)
	p := autoupdate.DefaultPolicy()
	p.Auto = true
	p.WindowStart, p.WindowEnd = windowAround(true)
	e.putPolicy(p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.api.StartAutoUpdate(ctx, time.Hour)
	eventually(t, "内核没有响应", func() bool { return strings.Contains(e.policy().Status.Waiting, "内核没有响应") })
	if len(ctl.calls) != 0 {
		t.Errorf("调用 = %v", ctl.calls)
	}
}
