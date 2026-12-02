//go:build systemd

package controller

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// 由 test/system/controller-systemd.sh 在测试机上运行：
// JUNCTION_TEST_UNIT 是收到 HUP 就往 JUNCTION_TEST_RELOAD_FILE 追加一行的临时 unit。
func testUnit(t *testing.T) string {
	unit := os.Getenv("JUNCTION_TEST_UNIT")
	if unit == "" {
		t.Skip("未设置 JUNCTION_TEST_UNIT")
	}
	return unit
}

func TestSystemdControl(t *testing.T) {
	if os.Getenv("JUNCTION_TEST_EXPECT_DENIED") != "" {
		t.Skip("无权限模式只跑 TestSystemdDenied")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := NewSystemd(testUnit(t))

	st, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Running() || st.MainPID == 0 {
		t.Fatalf("初始状态 = %+v", st)
	}

	if err := s.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	reloadFile := os.Getenv("JUNCTION_TEST_RELOAD_FILE")
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _ := os.ReadFile(reloadFile)
		if strings.Contains(string(b), "reload") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("进程没有收到 HUP")
		}
		time.Sleep(100 * time.Millisecond)
	}
	afterReload, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterReload.MainPID != st.MainPID || !afterReload.Running() {
		t.Errorf("重载后进程变了：%+v → %+v", st, afterReload)
	}

	if err := s.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	afterRestart, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterRestart.MainPID == st.MainPID || !afterRestart.Running() {
		t.Errorf("重启后进程没换：%+v → %+v", st, afterRestart)
	}
	t.Logf("PID：初始 %d，重载后 %d，重启后 %d", st.MainPID, afterReload.MainPID, afterRestart.MainPID)
}

func TestSystemdMissingUnit(t *testing.T) {
	testUnit(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := NewSystemd("junction-test-does-not-exist.service")
	if _, err := s.Status(ctx); err == nil || !strings.Contains(err.Error(), "找不到内核服务") {
		t.Errorf("Status err = %v", err)
	}
	if os.Getenv("JUNCTION_TEST_EXPECT_DENIED") == "" {
		if err := s.Restart(ctx); err == nil || !strings.Contains(err.Error(), "找不到内核服务") {
			t.Errorf("Restart err = %v", err)
		}
	}
}

// 以没有 polkit 授权的用户运行，期望得到中文的权限提示，而不是卡住等待交互认证。
func TestSystemdDenied(t *testing.T) {
	unit := testUnit(t)
	if os.Getenv("JUNCTION_TEST_EXPECT_DENIED") == "" {
		t.Skip("只在无权限模式下运行")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := NewSystemd(unit)
	if _, err := s.Status(ctx); err != nil {
		t.Errorf("读状态不需要授权，实际 %v", err)
	}
	for name, op := range map[string]func(context.Context) error{"Reload": s.Reload, "Restart": s.Restart} {
		err := op(ctx)
		if err == nil || !strings.Contains(err.Error(), "没有权限控制内核服务") {
			t.Errorf("%s err = %v，期望权限提示", name, err)
		}
		t.Logf("%s：%v", name, err)
	}
}
