//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// startServe 启动 junction serve，等管理端口能登录后返回已登录的客户端；返回的函数停止进程。
func startServe(t *testing.T, env []string, addr string) (*http.Client, func()) {
	t.Helper()
	cmd := exec.Command(os.Getenv("JUNCTION_BIN"), "serve")
	cmd.Env = append(os.Environ(), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			cmd.Process.Kill()
			cmd.Wait()
		}
	}
	t.Cleanup(stop)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	for i := 0; ; i++ {
		resp, err := c.Post("http://"+addr+"/api/login", "application/json", strings.NewReader(`{"password":"e2e-password"}`))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("登录：%d", resp.StatusCode)
			}
			return c, stop
		}
		if i > 50 {
			t.Fatal("serve 没有启动")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func apiJSON(t *testing.T, c *http.Client, method, url, body string, out any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s：%d %s", method, url, resp.StatusCode, b)
	}
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
}

func pubGet(t *testing.T, method, url, xff string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// 订阅端口：开启公网访问后只有允许公网的 /sub/:token 可用，其余全 404；伪造 XFF 仍按真实 IP 限流；错误 5 次后封禁，重启后仍封禁。
func TestPublicPort(t *testing.T) {
	dir := t.TempDir()
	addr, pub := freePort(t), freePort(t)
	env := []string{"LISTEN_ADDR=" + addr, "PUBLIC_LISTEN_ADDR=" + pub, "DATA_DIR=" + dir,
		"MIHOMO_BIN=" + os.Getenv("MIHOMO_BIN"), "KERNEL_API=http://127.0.0.1:1"}
	junction(t, env, "", "init")
	junction(t, env, "e2e-password\n", "password")
	c, stop := startServe(t, env, addr)

	var link struct{ ID, Token string }
	apiJSON(t, c, "POST", "http://"+addr+"/api/exports", `{"name":"出门手机"}`, &link)
	sub := "http://" + pub + "/sub/" + link.Token

	// 直连的 127.0.0.1 是默认可信代理，用 XFF 模拟不同的公网客户端，互不影响各自的计数
	if code, _ := pubGet(t, "GET", sub, "198.51.100.1"); code != 404 {
		t.Errorf("未允许公网的链接 = %d，期望 404", code)
	}
	if code, _ := pubGet(t, "GET", sub, "198.51.100.3"); code != 404 {
		t.Errorf("未开启公网访问 = %d，期望 404", code)
	}
	if code, _ := pubGet(t, "GET", "http://"+addr+"/sub/"+link.Token, ""); code != 200 {
		t.Errorf("局域网仍可拉取 = %d", code)
	}
	apiJSON(t, c, "PUT", "http://"+addr+"/api/exports/"+link.ID, `{"allowPublic":true}`, nil)
	if code, _ := pubGet(t, "GET", sub, "198.51.100.2"); code != 404 {
		t.Errorf("公网总开关未开启 = %d，期望 404", code)
	}
	var pa struct {
		ListenFixed bool
		Listening   string
	}
	apiJSON(t, c, "PUT", "http://"+addr+"/api/public-access", `{"enabled":true,"baseUrl":"https://sub.example.com","trustedProxies":["127.0.0.1","::1"]}`, &pa)
	if !pa.ListenFixed || pa.Listening != pub {
		t.Errorf("环境变量固定的监听地址 = %+v", pa)
	}
	code, body := pubGet(t, "GET", sub, "198.51.100.1")
	if code != 200 || !strings.Contains(body, "mixed-port:") || strings.Contains(body, "secret:") {
		t.Errorf("允许公网后拉取 = %d\n%s", code, body)
	}
	for i, p := range []string{"/", "/api/state", "/api/exports", "/kernel/version", "/kernel/configs", "/sub/", "/sub/" + link.Token + "/x"} {
		if code, body := pubGet(t, "GET", "http://"+pub+p, fmt.Sprintf("198.51.100.%d", 10+i)); code != 404 || body != "" {
			t.Errorf("订阅端口 %s = %d %q，期望空的 404", p, code, body)
		}
	}
	if code, _ := pubGet(t, "POST", sub, "198.51.100.30"); code != 404 {
		t.Errorf("POST %s = %d", sub, code)
	}

	var list []struct {
		PublicFetchCount int64
		LastSource       string
		LastIP           string
	}
	apiJSON(t, c, "GET", "http://"+addr+"/api/exports", "", &list)
	if len(list) != 1 || list[0].PublicFetchCount != 1 || list[0].LastSource != "public" || list[0].LastIP != "198.51.100.1" {
		t.Errorf("公网访问记录 = %+v", list)
	}

	// 伪造 XFF：左边每次换一个假地址，仍按可信代理右侧的真实 IP 计数
	for i := 0; i < 10; i++ {
		if code, _ := pubGet(t, "GET", sub, fmt.Sprintf("10.9.9.%d, 203.0.113.5", i)); code != 200 {
			t.Fatalf("第 %d 次 = %d", i+1, code)
		}
	}
	if code, _ := pubGet(t, "GET", sub, "1.2.3.4, 203.0.113.5"); code != 429 {
		t.Errorf("第 11 次 = %d，期望 429", code)
	}

	// 错误 token 爆破：第 5 次后封禁，正确 token 也 404
	const attacker = "203.0.113.66"
	for i := 0; i < 5; i++ {
		pubGet(t, "GET", fmt.Sprintf("http://%s/sub/guess%02d0123456789abcdef", pub, i), attacker)
	}
	if code, _ := pubGet(t, "GET", sub, attacker); code != 404 {
		t.Errorf("封禁后正确 token = %d，期望 404", code)
	}
	if code, _ := pubGet(t, "GET", sub, "203.0.113.67"); code != 200 {
		t.Errorf("其他 IP 不受影响 = %d", code)
	}

	stop()
	startServe(t, env, addr)
	if code, _ := pubGet(t, "GET", sub, attacker); code != 404 {
		t.Errorf("重启后封禁仍应生效 = %d", code)
	}
	if code, _ := pubGet(t, "GET", sub, "203.0.113.68"); code != 200 {
		t.Errorf("重启后正常拉取 = %d", code)
	}
}
