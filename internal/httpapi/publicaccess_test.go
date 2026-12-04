package httpapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/export"
	"github.com/jinglu99/junction/internal/publicsrv"
)

type paResp struct {
	publicsrv.Settings
	ListenFixed bool   `json:"listenFixed"`
	Listening   string `json:"listening"`
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// redirectDialer 把所有直连拨号转到 addr（模拟公网地址解析到假的反向代理）。
type redirectDialer struct{ addr string }

func (d redirectDialer) DialContext(ctx context.Context, network, _ string) (net.Conn, error) {
	var nd net.Dialer
	return nd.DialContext(ctx, network, d.addr)
}

type publicEnv struct {
	*ruleEnv
	pub *publicsrv.Service
	api *Server
}

func newPublicEnv(t *testing.T, fixed string) publicEnv {
	t.Helper()
	var p publicEnv
	p.ruleEnv = newEnvFor(t, &fakeKernel{cacheDir: t.TempDir(), loaded: []string{}}, snap(), func(s *Server) {
		p.pub = &publicsrv.Service{Server: &publicsrv.Server{Exports: &export.Manager{Store: s.Store}, Bans: s.Store}, FixedListen: fixed}
		s.Public = p.pub
		s.PublicReserved = map[string]string{"8080": "管理端口"}
		p.api = s
	})
	t.Cleanup(p.pub.Close)
	p.login()
	return p
}

func TestPublicAccessSettings(t *testing.T) {
	e := newPublicEnv(t, "")
	pub := e.pub

	code, b := e.do("GET", "/api/public-access", nil)
	var got paResp
	json.Unmarshal(b, &got)
	if code != 200 || got.Enabled || got.Listen != "127.0.0.1:8081" || got.ListenFixed || got.Listening != "" || len(got.TrustedProxies) != 2 {
		t.Fatalf("默认设置 = %d %s", code, b)
	}

	for _, c := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"enabled": true, "baseUrl": "http://sub.example.com", "listen": "127.0.0.1:8081"}, "https://"},
		{map[string]any{"enabled": false, "listen": "127.0.0.1:8080"}, "管理端口"},
		{map[string]any{"listen": "127.0.0.1:8081", "trustedProxies": []string{"nginx"}}, "「nginx」"},
	} {
		code, b := e.do("PUT", "/api/public-access", c.body)
		if code != 422 || !strings.Contains(string(b), c.want) {
			t.Errorf("%v = %d %s", c.body, code, b)
		}
	}
	if resp, err := e.c.Do(mustReq(t, "PUT", e.srv.URL+"/api/public-access", "{")); err != nil || resp.StatusCode != 400 {
		t.Errorf("非法 JSON = %v %v", resp, err)
	}

	// 开启：订阅端口按设置监听，设置保存下来
	addr := freeAddr(t)
	code, b = e.do("PUT", "/api/public-access", map[string]any{"enabled": true, "baseUrl": "https://sub.example.com/", "listen": addr, "trustedProxies": []string{"127.0.0.1", "192.168.1.0/24"}})
	json.Unmarshal(b, &got)
	if code != 200 || got.BaseURL != "https://sub.example.com" || got.Listening != addr || pub.Addr() != addr {
		t.Fatalf("开启 = %d %s", code, b)
	}
	if resp, err := http.Get("http://" + addr + "/"); err != nil || resp.StatusCode != 404 {
		t.Errorf("订阅端口应已监听：%v %v", resp, err)
	}
	saved, _ := e.st.Setting(context.Background(), publicsrv.SettingKey)
	if !strings.Contains(saved, `"enabled":true`) || !strings.Contains(saved, "192.168.1.0/24") {
		t.Errorf("保存的设置 = %s", saved)
	}

	// 换到被占用的端口：422，原监听和保存的设置都不变
	busy, _ := net.Listen("tcp", "127.0.0.1:0")
	defer busy.Close()
	code, b = e.do("PUT", "/api/public-access", map[string]any{"enabled": true, "baseUrl": "https://sub.example.com", "listen": busy.Addr().String()})
	if code != 422 || !strings.Contains(string(b), "被别的程序占用") || pub.Addr() != addr {
		t.Errorf("端口被占用 = %d %s，监听 %s", code, b, pub.Addr())
	}
	if again, _ := e.st.Setting(context.Background(), publicsrv.SettingKey); again != saved {
		t.Errorf("失败时不应保存：%s", again)
	}

	// 关闭：停止监听
	code, _ = e.do("PUT", "/api/public-access", map[string]any{"enabled": false, "baseUrl": "https://sub.example.com", "listen": addr})
	if code != 200 || pub.Addr() != "" {
		t.Errorf("关闭 = %d，监听 %q", code, pub.Addr())
	}

	// 重新读设置并生效（启动、恢复备份时）
	e.st.SetSetting(context.Background(), publicsrv.SettingKey, `{"enabled":true,"baseUrl":"https://a.example","listen":"`+addr+`","trustedProxies":[]}`)
	srv := e.api
	if err := srv.ApplyPublicAccess(context.Background()); err != nil || pub.Addr() != addr {
		t.Errorf("ApplyPublicAccess：%v %q", err, pub.Addr())
	}
	e.st.SetSetting(context.Background(), publicsrv.SettingKey, `{`)
	if code, _ := e.do("GET", "/api/public-access", nil); code != 500 {
		t.Errorf("设置损坏 = %d", code)
	}
	if err := srv.ApplyPublicAccess(context.Background()); err == nil {
		t.Error("设置损坏时应报错")
	}
	if code, _ := e.do("PUT", "/api/public-access", map[string]any{"listen": addr}); code != 500 {
		t.Errorf("设置损坏时保存 = %d", code)
	}
	if code, _ := e.do("POST", "/api/public-access/test", nil); code != 500 {
		t.Errorf("设置损坏时检测 = %d", code)
	}
}

func TestPublicAccessFixedListen(t *testing.T) {
	fixed := freeAddr(t)
	e := newPublicEnv(t, fixed)
	pub := e.pub
	code, b := e.do("PUT", "/api/public-access", map[string]any{"enabled": false, "listen": "127.0.0.1:9999"})
	var got paResp
	json.Unmarshal(b, &got)
	if code != 200 || !got.ListenFixed || got.Listen != fixed || got.Listening != fixed || pub.Addr() != fixed {
		t.Errorf("固定监听地址 = %d %s", code, b)
	}
}

func TestPublicAccessCheck(t *testing.T) {
	e := newPublicEnv(t, "")
	if code, b := e.do("POST", "/api/public-access/test", nil); code != 422 || !strings.Contains(string(b), "先开启公网访问") {
		t.Errorf("未开启时检测 = %d %s", code, b)
	}
	// 公网地址“解析”到一个证书不受信任的 https 服务：检测结论是证书问题
	ts := httptest.NewTLSServer(http.NotFoundHandler())
	defer ts.Close()
	e.api.Dialer = redirectDialer{strings.TrimPrefix(ts.URL, "https://")}
	addr := freeAddr(t)
	if code, b := e.do("PUT", "/api/public-access", map[string]any{"enabled": true, "baseUrl": "https://sub.example.com", "listen": addr, "trustedProxies": []string{"127.0.0.1"}}); code != 200 {
		t.Fatalf("开启 = %d %s", code, b)
	}
	code, b := e.do("POST", "/api/public-access/test", nil)
	var res publicsrv.CheckResult
	json.Unmarshal(b, &res)
	if code != 200 || res.OK || !strings.Contains(res.Message, "证书校验不通过") || !strings.Contains(res.Message, "https://sub.example.com/sub/<探测 token>") {
		t.Errorf("检测 = %d %s", code, b)
	}
}

func TestPublicAccessWithoutService(t *testing.T) {
	e := newEnvFor(t, &fakeKernel{cacheDir: t.TempDir(), loaded: []string{}}, snap(), nil)
	e.login()
	if code, _ := e.do("PUT", "/api/public-access", map[string]any{"listen": "127.0.0.1:8081"}); code != 503 {
		t.Errorf("没有订阅端口时保存 = %d", code)
	}
	if code, _ := e.do("POST", "/api/public-access/test", nil); code != 422 {
		t.Errorf("没有订阅端口时检测 = %d", code)
	}
	if code, b := e.do("GET", "/api/public-access", nil); code != 200 || !strings.Contains(string(b), `"listening":""`) {
		t.Errorf("没有订阅端口时读取 = %d %s", code, b)
	}
	if err := (&Server{}).ApplyPublicAccess(context.Background()); err != nil {
		t.Error(err)
	}
}

func mustReq(t *testing.T, method, url, body string) *http.Request {
	t.Helper()
	r, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	return r
}
