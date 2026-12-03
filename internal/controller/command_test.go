package controller

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeScript 写一个把第一个参数记到 args 文件的脚本：exit 是退出码；sleepSec 大于 0 时先睡一会儿（测超时）。
func writeScript(t *testing.T, exit, sleepSec int) string {
	t.Helper()
	dir := t.TempDir()
	body := "#!/bin/sh\necho \"$1 $(id -u)\" >> \"" + dir + "/args\"\n"
	if sleepSec > 0 {
		body += "sleep " + strconv.Itoa(sleepSec) + "\n"
	}
	if exit != 0 {
		body += "echo failed-command\n"
	}
	body += "exit " + strconv.Itoa(exit) + "\n"
	p := filepath.Join(dir, "ctl")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCommand(t *testing.T) {
	t.Run("restart 和 reload 各执行一次对应命令，不带 shell", func(t *testing.T) {
		p := writeScript(t, 0, 0)
		c := &Command{Program: p}
		if err := c.Restart(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := c.Reload(context.Background()); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "args"))
		if string(b) != "restart "+strconv.Itoa(os.Getuid())+"\nreload "+strconv.Itoa(os.Getuid())+"\n" {
			t.Errorf("执行的命令 = %q", b)
		}
	})
	t.Run("命令失败时带上输出", func(t *testing.T) {
		err := (&Command{Program: writeScript(t, 3, 0)}).Restart(context.Background())
		if err == nil || !strings.Contains(err.Error(), "failed-command") || !strings.Contains(err.Error(), "restart") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("update 把实例名作为第二个参数", func(t *testing.T) {
		p := writeScript(t, 0, 0)
		c := &Command{Program: p}
		if err := c.Update(context.Background(), "singbox-v1.14.8-direct"); err != nil {
			t.Fatal(err)
		}
		// 实例名不合法时不执行命令
		if err := c.Update(context.Background(), "mihomo-../x"); err == nil {
			t.Error("期望报错")
		}
		if b, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "args")); string(b) != "update "+strconv.Itoa(os.Getuid())+"\n" {
			t.Errorf("执行的命令 = %q", b)
		}
	})
	t.Run("命令不存在", func(t *testing.T) {
		if err := (&Command{Program: filepath.Join(t.TempDir(), "missing")}).Restart(context.Background()); err == nil {
			t.Error("期望报错")
		}
	})
	t.Run("超时后不再等命令的子进程", func(t *testing.T) {
		c := &Command{Program: writeScript(t, 0, 30), Timeout: 100 * time.Millisecond}
		start := time.Now()
		if err := c.Restart(context.Background()); err == nil {
			t.Error("期望超时报错")
		}
		if time.Since(start) > 5*time.Second {
			t.Errorf("没有按时结束：%v", time.Since(start))
		}
	})
	t.Run("不提供内核服务的状态", func(t *testing.T) {
		if _, err := (&Command{Program: "true"}).Status(context.Background()); err == nil {
			t.Error("期望报错")
		}
		if _, err := (&Command{Program: writeScript(t, 1, 0)}).Status(context.Background()); err == nil {
			t.Error("命令失败时期望报错")
		}
	})
	t.Run("status 打印服务状态", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "ctl")
		os.WriteFile(p, []byte("#!/bin/sh\n[ \"$1\" = status ] && echo 'active running'\n"), 0o755)
		st, err := (&Command{Program: p}).Status(context.Background())
		if err != nil || st.ActiveState != "active" || st.SubState != "running" || !st.Running() {
			t.Errorf("Status = %+v, %v", st, err)
		}
	})
}
