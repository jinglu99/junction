package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/watchdog"
)

// restartEnv：内核一直不响应、服务状态为 active（进程在运行但不响应），监管者是假的。
func restartEnv(t *testing.T) (*env, *countingController) {
	t.Helper()
	e := newEnv(t)
	e.login()
	ctl := &countingController{}
	wd := watchdog.New(func(context.Context) (string, error) {
		if ctl.restarts.Load() > 0 {
			return "v1.19.34", nil
		}
		return "", errors.New("连不上内核 API")
	})
	wd.Service = func(context.Context) (watchdog.Service, error) {
		return watchdog.Service{ActiveState: "active", SubState: "running"}, nil
	}
	wd.Threshold = 1
	wd.Check(context.Background())
	e.api.Watchdog, e.api.Controller = wd, ctl
	// 管理服务的时钟往后拨一小时：看门狗判定没有响应已经很久了
	e.api.Now = func() time.Time { return time.Now().Add(time.Hour) }
	return e, ctl
}

type countingController struct {
	fakeController
	restarts atomic.Int32
}

func (c *countingController) Restart(context.Context) error {
	c.restarts.Add(1)
	return nil
}

func TestWatchdogPolicyAPI(t *testing.T) {
	e, _ := restartEnv(t)
	code, b := e.do("GET", "/api/kernel/watchdog-policy", nil)
	var r watchdogPolicyResp
	json.Unmarshal(b, &r)
	if code != 200 || r.Policy != watchdog.DefaultRestartPolicy() || r.Last != nil {
		t.Errorf("默认：%d %s", code, b)
	}
	for _, c := range []struct {
		body any
		code int
		want string
	}{
		{map[string]any{"enabled": true, "afterSeconds": 5}, 422, "15 秒～30 分钟"},
		{map[string]any{"minIntervalMinutes": 0}, 422, "1 分钟～24 小时"},
		{"x", 400, "不是合法的 JSON"},
	} {
		if code, b := e.do("PUT", "/api/kernel/watchdog-policy", c.body); code != c.code || !strings.Contains(string(b), c.want) {
			t.Errorf("%v：%d %s", c.body, code, b)
		}
	}
	if code, b := e.do("PUT", "/api/kernel/watchdog-policy", map[string]any{"enabled": true, "afterSeconds": 30}); code != 200 || !strings.Contains(string(b), `"afterSeconds":30,"minIntervalMinutes":10`) {
		t.Errorf("保存：%d %s", code, b)
	}
	if _, b := e.do("GET", "/api/kernel/watchdog-policy", nil); !strings.Contains(string(b), `{"enabled":true,"afterSeconds":30`) {
		t.Errorf("读回：%s", b)
	}
	// 没有监管者时不能打开
	e.api.Controller = nil
	if code, b := e.do("PUT", "/api/kernel/watchdog-policy", map[string]any{"enabled": true, "afterSeconds": 30}); code != 422 || !strings.Contains(string(b), "不能自动重启") {
		t.Errorf("没有监管者：%d %s", code, b)
	}
	e.st.SetSetting(context.Background(), WatchdogPolicyKey, "{")
	if code, b := e.do("GET", "/api/kernel/watchdog-policy", nil); code != 500 || !strings.Contains(string(b), "自动重启策略格式不对") {
		t.Errorf("坏策略：%d %s", code, b)
	}
}

func TestAutoRestartKernel(t *testing.T) {
	e, ctl := restartEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.api.StartAutoRestart(ctx, 10*time.Millisecond)

	// 默认关着：不重启
	time.Sleep(100 * time.Millisecond)
	if n := ctl.restarts.Load(); n != 0 {
		t.Fatalf("关着时重启了 %d 次", n)
	}
	// 正在更新内核：不重启
	e.api.updating.Lock()
	e.do("PUT", "/api/kernel/watchdog-policy", map[string]any{"enabled": true, "afterSeconds": 15})
	time.Sleep(100 * time.Millisecond)
	if n := ctl.restarts.Load(); n != 0 {
		e.api.updating.Unlock()
		t.Fatalf("更新时重启了 %d 次", n)
	}
	e.api.updating.Unlock()

	eventually(t, "自动重启", func() bool { return ctl.restarts.Load() == 1 })
	// 重启后立即重新探测：页面上马上看到恢复和最近一次自动重启
	eventually(t, "状态更新", func() bool {
		_, b := e.do("GET", "/api/kernel", nil)
		var k kernelResp
		json.Unmarshal(b, &k)
		return k.Running && k.AutoRestart != nil && k.AutoRestart.OK && k.AutoRestart.DownMS >= int64(time.Hour/time.Millisecond)-5000
	})
	time.Sleep(100 * time.Millisecond)
	if n := ctl.restarts.Load(); n != 1 {
		t.Errorf("恢复后不应再重启：%d 次", n)
	}
	if _, b := e.do("GET", "/api/kernel/watchdog-policy", nil); !strings.Contains(string(b), `"last":{"at":`) {
		t.Errorf("策略接口应带上最近一次：%s", b)
	}
}

func TestAutoRestartNotStartedWithoutSupervisor(t *testing.T) {
	e, _ := restartEnv(t)
	e.api.Controller = nil
	e.api.StartAutoRestart(context.Background(), time.Millisecond)
	if e.api.autoRestart != nil {
		t.Error("没有监管者时不应启动")
	}
}
