package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/export"
)

func TestExportsAndLANSubscription(t *testing.T) {
	e := newEnv(t)

	// 未登录访问 /api/exports 应返回 401
	if resp, err := http.Get(e.srv.URL + "/api/exports"); err != nil || resp.StatusCode != 401 {
		t.Fatalf("未登录访问 /api/exports：%v %v", resp, err)
	}

	e.login()

	// 初始为空数组
	code, b := e.do("GET", "/api/exports", nil)
	if code != 200 || strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("初始列表 = %d %s", code, b)
	}

	// 新建参数校验：非法 JSON 与空名称
	if resp, err := e.c.Post(e.srv.URL+"/api/exports", "application/json", strings.NewReader("{")); err != nil || resp.StatusCode != 400 {
		t.Errorf("非法 JSON = %v (%v)", resp, err)
	}
	if code, _ := e.do("POST", "/api/exports", map[string]any{"name": "  "}); code != 422 {
		t.Errorf("空名称 = %d", code)
	}
	// 额外规则不合法：422 并说明第几条
	badRules := map[string]any{"name": "x", "rules": []map[string]any{{"type": "DOMAIN", "value": "a.com", "target": "g-gone"}}}
	if code, b := e.do("POST", "/api/exports", badRules); code != 422 || !strings.Contains(string(b), "第 1 条额外规则") {
		t.Errorf("额外规则目标不存在 = %d %s", code, b)
	}

	// 新建两条链接（不含 TUN / 含 TUN）
	code, b = e.do("POST", "/api/exports", map[string]any{"name": "我的 iPhone", "includeTun": false})
	if code != 200 {
		t.Fatalf("新建链接：%d %s", code, b)
	}
	var phone export.Link
	if err := json.Unmarshal(b, &phone); err != nil || phone.ID == "" || len(phone.Token) != 32 || phone.IncludeTUN {
		t.Fatalf("新建响应 = %+v (%v)", phone, err)
	}
	code, b = e.do("POST", "/api/exports", map[string]any{"name": "工作笔记本", "includeTun": true})
	var laptop export.Link
	json.Unmarshal(b, &laptop)
	if code != 200 || !laptop.IncludeTUN {
		t.Fatalf("新建含 TUN 链接：%d %s", code, b)
	}

	// 尚未应用过配置时：预览和下载返回 422，/sub/:token 返回 404
	if code, _ := e.do("GET", "/api/exports/"+phone.ID+"/preview", nil); code != 422 {
		t.Errorf("未应用时预览：%d，期望 422", code)
	}
	if code, _ := e.do("GET", "/api/exports/"+phone.ID+"/download", nil); code != 422 {
		t.Errorf("未应用时下载：%d，期望 422", code)
	}
	if resp, _ := http.Get(e.srv.URL + "/sub/" + phone.Token); resp.StatusCode != 404 {
		t.Errorf("未应用时 /sub/:token = %d，期望 404", resp.StatusCode)
	}

	// 应用一次配置；之后再修改工作副本但不应用，确认导出始终来自已应用版本而非草稿
	e.applySSE(`{"message":"初始应用"}`)
	draftRules := snap().Rules
	draftRules[0].Value = "unapplied-draft.example.com"
	e.putRules("1", draftRules)
	// 订阅还没拉到节点：预览返回 422 并说明是哪个订阅
	if code, b := e.do("GET", "/api/exports/"+phone.ID+"/preview", nil); code != 422 || !strings.Contains(string(b), "还没有拉到节点") {
		t.Errorf("没有订阅缓存时预览：%d %s，期望 422", code, b)
	}
	// 导出的节点来自内核里的订阅缓存（这里是 Clash YAML 格式）
	nodes := "proxies:\n  - {name: 香港 01, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-256-gcm, password: NODEPASS777}\n"
	if err := os.WriteFile(e.k.SubscriptionCache("s1"), []byte(nodes), 0o600); err != nil {
		t.Fatal(err)
	}

	// 预览：默认打码，reveal=1 显示完整节点，都不含原始订阅地址和草稿修改
	code, b = e.do("GET", "/api/exports/"+phone.ID+"/preview", nil)
	var pv struct {
		RevisionID int64  `json:"revisionId"`
		Config     string `json:"config"`
	}
	json.Unmarshal(b, &pv)
	if code != 200 || pv.RevisionID != 1 || strings.Contains(pv.Config, "SECRET123456") || strings.Contains(pv.Config, "NODEPASS777") ||
		!strings.Contains(pv.Config, "name: 香港 01") || strings.Contains(pv.Config, "unapplied-draft") ||
		strings.Contains(pv.Config, "\ntun:\n") {
		t.Errorf("默认预览不符合预期：%d rev=%d\n%s", code, pv.RevisionID, pv.Config)
	}
	code, b = e.do("GET", "/api/exports/"+laptop.ID+"/preview?reveal=1", nil)
	json.Unmarshal(b, &pv)
	if code != 200 || strings.Contains(pv.Config, "SECRET123456") || !strings.Contains(pv.Config, "NODEPASS777") || !strings.Contains(pv.Config, "\ntun:\n") ||
		strings.Contains(pv.Config, "exclude-uid") || strings.Contains(pv.Config, "external-controller") {
		t.Errorf("reveal=1 含 TUN 预览不符合预期：%d\n%s", code, pv.Config)
	}

	// 下载文件：带附件响应头，含完整节点
	code, b = e.do("GET", "/api/exports/"+phone.ID+"/download", nil)
	if code != 200 || strings.Contains(string(b), "SECRET123456") || !strings.Contains(string(b), "NODEPASS777") || !strings.Contains(string(b), "listen: 127.0.0.1:1053") {
		t.Errorf("下载内容不符合预期：%d\n%s", code, b)
	}

	// 管理端口上的 /sub/:token（不带登录 Cookie 的裸客户端）：合法 token 返回 200，非法路径/方法/token 一律 404
	for _, bad := range []string{"/sub/", "/sub/wrong-token-1234567890abcdef", "/sub/" + phone.Token + "/extra"} {
		resp, err := http.Get(e.srv.URL + bad)
		if err != nil || resp.StatusCode != 404 {
			t.Errorf("GET %s = %v (%v)，期望 404", bad, resp, err)
		}
	}
	if resp, err := http.Post(e.srv.URL+"/sub/"+phone.Token, "", nil); err != nil || resp.StatusCode != 404 {
		t.Errorf("POST /sub/:token = %v (%v)，期望 404", resp, err)
	}

	resp, err := http.Get(e.srv.URL + "/sub/" + phone.Token)
	if err != nil {
		t.Fatal(err)
	}
	subBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Profile-Update-Interval") != "24" ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "Junction.yaml") ||
		strings.Contains(string(subBody), "SECRET123456") || !strings.Contains(string(subBody), "NODEPASS777") {
		t.Fatalf("/sub/:token 响应异常：%d %v\n%s", resp.StatusCode, resp.Header, subBody)
	}

	// 列表反映拉取次数和局域网来源
	_, b = e.do("GET", "/api/exports", nil)
	var list []export.Link
	json.Unmarshal(b, &list)
	if len(list) != 2 || list[0].FetchCount != 1 || list[0].LastSource != "lan" || list[0].LastIP == "" {
		t.Errorf("拉取后列表统计 = %+v", list)
	}

	// 修改链接属性与错误分支
	if code, b := e.do("PUT", "/api/exports/"+phone.ID, map[string]any{"matchTarget": "HOME"}); code != 422 || !strings.Contains(string(b), "兜底") {
		t.Errorf("不经家里却兜底到家里 = %d %s", code, b)
	}
	code, b = e.do("PUT", "/api/exports/"+phone.ID, map[string]any{"rules": []map[string]any{{"type": "DOMAIN-SUFFIX", "value": "corp.example", "target": "DIRECT"}}, "matchTarget": "REJECT"})
	if code != 200 || !strings.Contains(string(b), `"matchTarget":"REJECT"`) {
		t.Fatalf("保存额外规则 = %d %s", code, b)
	}
	if code, b := e.do("GET", "/api/exports/"+phone.ID+"/preview", nil); code != 200 || !strings.Contains(string(b), `DOMAIN-SUFFIX,corp.example,DIRECT`) || !strings.Contains(string(b), `MATCH,REJECT`) {
		t.Errorf("预览应带额外规则和兜底 = %d %s", code, b)
	}
	none := []map[string]any{}
	if code, _ := e.do("PUT", "/api/exports/"+phone.ID, map[string]any{"rules": none, "matchTarget": ""}); code != 200 {
		t.Errorf("清空额外规则 = %d", code)
	}
	if code, _ := e.do("PUT", "/api/exports/"+phone.ID, map[string]any{"name": ""}); code != 422 {
		t.Errorf("PUT 空名称 = %d", code)
	}
	if req, _ := http.NewRequest("PUT", e.srv.URL+"/api/exports/"+phone.ID, strings.NewReader("{")); true {
		if r, err := e.c.Do(req); err != nil || r.StatusCode != 400 {
			t.Errorf("PUT 非法 JSON = %v (%v)", r, err)
		}
	}
	code, b = e.do("PUT", "/api/exports/"+phone.ID, map[string]any{"name": "主力 iPhone", "includeTun": true})
	json.Unmarshal(b, &phone)
	if code != 200 || phone.Name != "主力 iPhone" || !phone.IncludeTUN {
		t.Errorf("PUT 链接 = %d %+v", code, phone)
	}

	// 重置 token：旧链接立即 404，新链接 200 且统计清零
	oldTok := phone.Token
	code, b = e.do("POST", "/api/exports/"+phone.ID+"/reset-token", nil)
	json.Unmarshal(b, &phone)
	if code != 200 || phone.Token == oldTok || phone.FetchCount != 0 {
		t.Fatalf("重置链接 = %d %+v", code, phone)
	}
	if resp, _ := http.Get(e.srv.URL + "/sub/" + oldTok); resp.StatusCode != 404 {
		t.Errorf("重置后旧 token 状态码 = %d，期望 404", resp.StatusCode)
	}
	if resp, _ := http.Get(e.srv.URL + "/sub/" + phone.Token); resp.StatusCode != 200 {
		t.Errorf("重置后新 token 状态码 = %d，期望 200", resp.StatusCode)
	}

	// 删除链接：删除后 /sub/:token 返回 404，各种不存在 ID 返回 404
	if code, _ := e.do("DELETE", "/api/exports/"+phone.ID, nil); code != 200 {
		t.Errorf("删除链接 = %d", code)
	}
	if resp, _ := http.Get(e.srv.URL + "/sub/" + phone.Token); resp.StatusCode != 404 {
		t.Errorf("删除后 token 状态码 = %d，期望 404", resp.StatusCode)
	}
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/exports/missing", map[string]any{"name": "x"}},
		{"POST", "/api/exports/missing/reset-token", nil},
		{"DELETE", "/api/exports/missing", nil},
		{"GET", "/api/exports/missing/preview", nil},
		{"GET", "/api/exports/missing/download", ""},
	} {
		var body any
		if call.method == "PUT" {
			body = call.body
		}
		if code, _ := e.do(call.method, call.path, body); code != 404 {
			t.Errorf("%s %s = %d，期望 404", call.method, call.path, code)
		}
	}
}
