//go:build e2e

package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func junction(t *testing.T, env []string, stdin string, args ...string) string {
	t.Helper()
	bin := os.Getenv("JUNCTION_BIN")
	if bin == "" {
		t.Skip("未设置 JUNCTION_BIN，请用 make e2e 运行")
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("junction %v：%v\n%s", args, err, out)
	}
	return string(out)
}

// 首次启动初始化 → 配置文件丢失后重写 → 设密码 → 启动服务可登录并看到版本 #1。
func TestInitAndServe(t *testing.T) {
	dir := t.TempDir()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	env := []string{"LISTEN_ADDR=" + addr, "DATA_DIR=" + dir, "MIHOMO_BIN=" + os.Getenv("MIHOMO_BIN"), "KERNEL_API=http://127.0.0.1:1"}

	if out := junction(t, env, "", "init"); !strings.Contains(out, "版本 #1") {
		t.Fatalf("首次初始化输出：%s", out)
	}
	conf := filepath.Join(dir, "mihomo", "config.yaml")
	first, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(conf)
	if out := junction(t, env, "", "init"); !strings.Contains(out, "重写") {
		t.Fatalf("配置丢失后输出：%s", out)
	}
	if again, _ := os.ReadFile(conf); string(again) != string(first) {
		t.Error("重写的配置与已应用版本不一致")
	}
	junction(t, env, "e2e-password\n", "password")

	cmd := exec.Command(os.Getenv("JUNCTION_BIN"), "serve")
	cmd.Env = append(os.Environ(), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	base := "http://" + addr
	for i := 0; ; i++ {
		resp, err := c.Post(base+"/api/login", "application/json", strings.NewReader(`{"password":"e2e-password"}`))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("登录：%d", resp.StatusCode)
			}
			break
		}
		if i > 50 {
			t.Fatal("serve 没有启动")
		}
		time.Sleep(100 * time.Millisecond)
	}
	resp, err := c.Get(base + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st struct {
		AppliedRevisionID int64
		Pending           []any
	}
	json.NewDecoder(resp.Body).Decode(&st)
	if st.AppliedRevisionID != 1 || len(st.Pending) != 0 {
		t.Errorf("state = %+v", st)
	}
}
