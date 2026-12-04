package kernelupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/store"
)

// fakeController 顶替内核控制：Update 像真的更新服务那样写报告、成功时切换 current；Restart 只记一笔。
type fakeController struct {
	root      string // 内核安装目录
	reportDir string
	calls     []string
	// result 给出某个实例的结果；为 nil 或返回 nil 时按成功处理
	result     func(instance string) *Result
	noReport   bool  // 不写报告（更新服务没跑起来）
	updateErr  error // 写完报告后 Update 返回的错误（为 nil 时，失败的结果也会返回一个错误，像 oneshot 单元那样）
	restartErr error
}

func (c *fakeController) Update(_ context.Context, instance string) error {
	c.calls = append(c.calls, "update "+instance)
	req, err := Parse(instance)
	if err != nil {
		return err
	}
	if c.noReport {
		return c.updateErr
	}
	res := Result{OK: true, Version: kernels.DirVersion(req.Kernel, req.Tag), FinishedAt: now.UnixMilli()}
	if c.result != nil {
		if r := c.result(instance); r != nil {
			res = *r
			res.FinishedAt = now.UnixMilli()
		}
	}
	if res.OK {
		link := filepath.Join(c.root, kernels.DirName(req.Kernel), "current")
		os.Remove(link)
		if err := os.Symlink(res.Version, link); err != nil {
			return err
		}
	}
	if err := WriteReport(c.reportDir, instance, res); err != nil {
		return err
	}
	if c.updateErr != nil {
		return c.updateErr
	}
	if !res.OK {
		return errors.New("单元以失败结束")
	}
	return nil
}

func (c *fakeController) Restart(context.Context) error {
	c.calls = append(c.calls, "restart")
	return c.restartErr
}

type fakeHistory struct {
	rows []store.KernelUpdate
	err  error
}

func (h *fakeHistory) RecordKernelUpdate(_ context.Context, u store.KernelUpdate) (int64, error) {
	h.rows = append(h.rows, u)
	return int64(len(h.rows)), h.err
}

func steps(evs []Event) []string {
	var out []string
	for _, e := range evs {
		s := e.Step
		switch {
		case e.Failed:
			s += "✗"
		case e.Done:
			s += "✓"
		}
		out = append(out, s)
	}
	return out
}

type updaterCase struct {
	f       *fixture
	ctl     *fakeController
	hist    *fakeHistory
	up      *Updater
	health  []string
	healthE map[string]error // 某个版本的健康检查结果
	evs     []Event
}

func newUpdater(t *testing.T) *updaterCase {
	t.Helper()
	c := &updaterCase{f: newFixture(t), hist: &fakeHistory{}, healthE: map[string]error{}}
	c.ctl = &fakeController{root: c.f.root, reportDir: t.TempDir()}
	clock := now
	c.up = &Updater{Controller: c.ctl, Kernels: kernels.Dir{Root: c.f.root}, ReportDir: c.ctl.reportDir, History: c.hist,
		Now: func() time.Time { clock = clock.Add(time.Second); return clock.Add(-time.Second) },
		Health: func(_ context.Context, _ kernel.Name, want string) error {
			c.health = append(c.health, want)
			return c.healthE[want]
		}}
	return c
}

func (c *updaterCase) run(k kernel.Name, tag string, viaProxy, running bool) Outcome {
	return c.up.Update(context.Background(), k, tag, viaProxy, running, func(e Event) { c.evs = append(c.evs, e) })
}

func TestUpdateSuccess(t *testing.T) {
	c := newUpdater(t)
	out := c.run(kernel.Mihomo, "v1.1.0", true, true)
	if !out.OK || out.Result != store.UpdateUpdated || out.RolledBack || out.From != "v1.0.0" || out.To != "v1.1.0" || out.Message != "" {
		t.Errorf("Outcome = %+v", out)
	}
	if want := []string{"update", "update✓", "restart", "restart✓", "health", "health✓"}; !reflect.DeepEqual(steps(c.evs), want) {
		t.Errorf("步骤 = %v，期望 %v", steps(c.evs), want)
	}
	if c.evs[0].Detail != "下载并安装 v1.1.0" {
		t.Errorf("第一步的说明 = %q", c.evs[0].Detail)
	}
	if want := []string{"update mihomo-v1.1.0-proxy", "restart"}; !reflect.DeepEqual(c.ctl.calls, want) {
		t.Errorf("调用 = %v，期望 %v", c.ctl.calls, want)
	}
	if !reflect.DeepEqual(c.health, []string{"v1.1.0"}) || c.f.current() != "v1.1.0" {
		t.Errorf("健康检查 = %v，current = %s", c.health, c.f.current())
	}
	want := store.KernelUpdate{CreatedAt: now.UnixMilli(), Kernel: "mihomo", From: "v1.0.0", To: "v1.1.0", Result: store.UpdateUpdated, DurationMS: 2000}
	if len(c.hist.rows) != 1 || c.hist.rows[0] != want {
		t.Errorf("历史 = %+v，期望 %+v", c.hist.rows, want)
	}
}

func TestUpdateRecordsSource(t *testing.T) {
	c := newUpdater(t)
	c.up.Source = store.SourceAuto
	c.run(kernel.Mihomo, "v1.1.0", false, true)
	if len(c.hist.rows) != 1 || c.hist.rows[0].Source != store.SourceAuto {
		t.Errorf("历史 = %+v", c.hist.rows)
	}
}

func TestUpdateSwitchToInstalled(t *testing.T) {
	// 切回已安装的版本：说明里不提下载，更新服务的报告里的说明带回页面
	c := newUpdater(t)
	c.ctl.result = func(string) *Result {
		return &Result{OK: true, Version: "v0.9.0", Message: "已清理旧版本：v0.7.0"}
	}
	out := c.run(kernel.Mihomo, "v0.9.0", false, true)
	if !out.OK || out.To != "v0.9.0" || out.Message != "已清理旧版本：v0.7.0" {
		t.Errorf("Outcome = %+v", out)
	}
	if c.evs[0].Detail != "切换到已安装的 v0.9.0" || c.evs[1].Detail != "已清理旧版本：v0.7.0" {
		t.Errorf("事件 = %+v", c.evs)
	}
}

func TestUpdateInstallOnly(t *testing.T) {
	// 这个内核没在运行：只下载安装，不重启、不检查
	c := newUpdater(t)
	if err := os.MkdirAll(filepath.Join(c.f.root, "sing-box"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := c.run(kernel.Singbox, "v1.14.8", false, false)
	if !out.OK || out.Result != store.UpdateInstalled || out.To != "1.14.8" || out.Message != "已安装 1.14.8；这个内核没有在运行，切换到它时使用" {
		t.Errorf("Outcome = %+v", out)
	}
	if !reflect.DeepEqual(c.ctl.calls, []string{"update singbox-v1.14.8-direct"}) || len(c.health) != 0 {
		t.Errorf("调用 = %v，健康检查 = %v", c.ctl.calls, c.health)
	}
	if len(c.hist.rows) != 1 || c.hist.rows[0].Result != store.UpdateInstalled || c.hist.rows[0].Kernel != "singbox" {
		t.Errorf("历史 = %+v", c.hist.rows)
	}
}

func TestUpdateServiceFails(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(c *fakeController)
		wantStep string
		want     string
	}{
		{"sha256 不一致", func(c *fakeController) {
			c.result = func(string) *Result {
				return &Result{Step: "download", Message: "sha256 不一致：期望 a，实际 b"}
			}
		}, "download", "sha256 不一致：期望 a，实际 b"},
		{"新版本校验当前配置不通过", func(c *fakeController) {
			c.result = func(string) *Result {
				return &Result{Step: "check", Message: "新版本校验当前配置不通过：不认识的字段"}
			}
		}, "check", "新版本校验当前配置不通过：不认识的字段"},
		{"更新服务没跑起来", func(c *fakeController) {
			c.noReport, c.updateErr = true, errors.New("没有权限启动更新服务")
		}, "", "更新服务没有完成：没有权限启动更新服务"},
		{"更新服务结束了但没有报告", func(c *fakeController) {
			c.noReport = true
		}, "", "没有留下结果"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newUpdater(t)
			tc.setup(c.ctl)
			out := c.run(kernel.Mihomo, "v1.1.0", false, true)
			if out.OK || out.Result != store.UpdateFailed || out.RolledBack || out.Step != tc.wantStep || !strings.Contains(out.Message, tc.want) {
				t.Errorf("Outcome = %+v", out)
			}
			// 更新服务没成功：内核不动，也不回滚
			if len(c.ctl.calls) != 1 || c.f.current() != "v1.0.0" || len(c.health) != 0 {
				t.Errorf("调用 = %v，current = %s，健康检查 = %v", c.ctl.calls, c.f.current(), c.health)
			}
			if len(c.hist.rows) != 1 || c.hist.rows[0].Result != store.UpdateFailed || !strings.Contains(c.hist.rows[0].Message, tc.want) {
				t.Errorf("历史 = %+v", c.hist.rows)
			}
		})
	}
}

func TestUpdateIgnoresStaleReport(t *testing.T) {
	// 上一次留下的成功报告不能当成这一次的结果
	c := newUpdater(t)
	if err := WriteReport(c.ctl.reportDir, "mihomo-v1.1.0-direct", Result{OK: true, Version: "v1.1.0", FinishedAt: now.Add(-time.Hour).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	c.ctl.noReport = true
	if out := c.run(kernel.Mihomo, "v1.1.0", false, true); out.OK || !strings.Contains(out.Message, "没有留下结果") {
		t.Errorf("Outcome = %+v", out)
	}
}

func TestUpdateUnreadableReport(t *testing.T) {
	c := newUpdater(t)
	c.ctl.noReport = true
	if err := os.WriteFile(filepath.Join(c.ctl.reportDir, "mihomo-v1.1.0-direct.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := c.run(kernel.Mihomo, "v1.1.0", false, true); out.OK || !strings.Contains(out.Message, "读不到更新服务的结果") {
		t.Errorf("Outcome = %+v", out)
	}
}

func TestUpdateRollsBackWhenUnhealthy(t *testing.T) {
	c := newUpdater(t)
	c.healthE["v1.1.0"] = errors.New("内核报的版本是 v1.0.0，不是 v1.1.0")
	out := c.run(kernel.Mihomo, "v1.1.0", false, true)
	if out.OK || out.Result != store.UpdateRolledBack || !out.RolledBack {
		t.Errorf("Outcome = %+v", out)
	}
	if want := "v1.1.0 启动后不正常：内核报的版本是 v1.0.0，不是 v1.1.0，已自动切回 v1.0.0"; out.Message != want {
		t.Errorf("Message = %q，期望 %q", out.Message, want)
	}
	if want := []string{"update mihomo-v1.1.0-direct", "restart", "update mihomo-v1.0.0-direct", "restart"}; !reflect.DeepEqual(c.ctl.calls, want) {
		t.Errorf("调用 = %v，期望 %v", c.ctl.calls, want)
	}
	// 切回时的更新服务不单独报步骤
	if want := []string{"update", "update✓", "restart", "restart✓", "health", "health✗", "rollback", "restart", "restart✓", "health", "health✓", "rollback✓"}; !reflect.DeepEqual(steps(c.evs), want) {
		t.Errorf("步骤 = %v，期望 %v", steps(c.evs), want)
	}
	if !reflect.DeepEqual(c.health, []string{"v1.1.0", "v1.0.0"}) || c.f.current() != "v1.0.0" {
		t.Errorf("健康检查 = %v，current = %s", c.health, c.f.current())
	}
	if len(c.hist.rows) != 1 || c.hist.rows[0].Result != store.UpdateRolledBack || c.hist.rows[0].Message != out.Message {
		t.Errorf("历史 = %+v", c.hist.rows)
	}
}

func TestUpdateRollsBackWhenRestartFails(t *testing.T) {
	c := newUpdater(t)
	c.ctl.restartErr = errors.New("单元启动失败")
	out := c.run(kernel.Mihomo, "v1.1.0", false, true)
	// 切回后重启同样失败：记为已回滚，并说明内核仍不正常
	if out.OK || !out.RolledBack || !strings.Contains(out.Message, "内核重启失败：单元启动失败") || !strings.Contains(out.Message, "切回 v1.0.0 后内核仍不正常") {
		t.Errorf("Outcome = %+v", out)
	}
	if len(c.health) != 0 || c.f.current() != "v1.0.0" {
		t.Errorf("健康检查 = %v，current = %s", c.health, c.f.current())
	}
	if want := []string{"update", "update✓", "restart", "restart✗", "rollback", "restart", "restart✗"}; !reflect.DeepEqual(steps(c.evs), want) {
		t.Errorf("步骤 = %v，期望 %v", steps(c.evs), want)
	}
}

func TestUpdateRollbackServiceFails(t *testing.T) {
	c := newUpdater(t)
	c.healthE["v1.1.0"] = errors.New("30 秒内没有恢复")
	c.ctl.result = func(instance string) *Result {
		if instance == "mihomo-v1.0.0-direct" {
			return &Result{Step: "check", Message: "旧版本也校验不过"}
		}
		return nil
	}
	out := c.run(kernel.Mihomo, "v1.1.0", false, true)
	if out.Result != store.UpdateRolledBack || !strings.Contains(out.Message, "切回 v1.0.0 失败：旧版本也校验不过") {
		t.Errorf("Outcome = %+v", out)
	}
	if want := []string{"update mihomo-v1.1.0-direct", "restart", "update mihomo-v1.0.0-direct"}; !reflect.DeepEqual(c.ctl.calls, want) {
		t.Errorf("调用 = %v", c.ctl.calls)
	}
}

func TestUpdateNothingToRollBackTo(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(c *updaterCase)
		tag  string
	}{
		{"原来就没有 current", func(c *updaterCase) { os.Remove(filepath.Join(c.f.root, "mihomo", "current")) }, "v1.1.0"},
		{"重新切到正在用的版本", func(*updaterCase) {}, "v1.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newUpdater(t)
			tc.prep(c)
			c.healthE[tc.tag] = errors.New("30 秒内没有恢复")
			out := c.run(kernel.Mihomo, tc.tag, false, true)
			if out.OK || out.Result != store.UpdateFailed || out.RolledBack || !strings.Contains(out.Message, "没有可以切回的版本") {
				t.Errorf("Outcome = %+v", out)
			}
			if len(c.ctl.calls) != 2 {
				t.Errorf("调用 = %v", c.ctl.calls)
			}
		})
	}
}

func TestUpdateHistoryFailureIsReported(t *testing.T) {
	c := newUpdater(t)
	c.hist.err = errors.New("磁盘满了")
	out := c.run(kernel.Mihomo, "v1.1.0", false, true)
	if !out.OK || !strings.Contains(out.Message, "更新历史没有记上：磁盘满了") {
		t.Errorf("Outcome = %+v", out)
	}
}

func TestUpdateWithoutHealthOrEmit(t *testing.T) {
	c := newUpdater(t)
	c.up.Health, c.up.History = nil, nil
	if out := c.up.Update(context.Background(), kernel.Mihomo, "v1.1.0", false, true, nil); !out.OK {
		t.Errorf("Outcome = %+v", out)
	}
}

func TestUpdateTimeout(t *testing.T) {
	// 更新服务卡住时按 UpdateTimeout 放弃
	c := newUpdater(t)
	c.up.UpdateTimeout = 10 * time.Millisecond
	c.up.Controller = blockingController{}
	out := c.up.Update(context.Background(), kernel.Mihomo, "v1.1.0", false, true, nil)
	if out.OK || !strings.Contains(out.Message, context.DeadlineExceeded.Error()) {
		t.Errorf("Outcome = %+v", out)
	}
}

type blockingController struct{}

func (blockingController) Update(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func (blockingController) Restart(context.Context) error { return nil }

func TestInstance(t *testing.T) {
	if got := Instance(kernel.Mihomo, "v1.19.35", false); got != "mihomo-v1.19.35-direct" {
		t.Errorf("直连 = %s", got)
	}
	if got := Instance(kernel.Singbox, "1.14.7", true); got != "singbox-1.14.7-proxy" {
		t.Errorf("经代理 = %s", got)
	}
	for _, s := range []string{Instance(kernel.Mihomo, "v1.19.35", false), Instance(kernel.Singbox, "1.14.7", true)} {
		if _, err := Parse(s); err != nil {
			t.Errorf("Parse(%s) = %v", s, err)
		}
	}
}
