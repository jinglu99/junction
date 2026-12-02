package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/model"
)

func TestRawOverrideAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	if code, b := e.do("PUT", "/api/raw-overrides/mihomo", map[string]string{"text": "rules:\n  - MATCH,DIRECT\n"}, "If-Match", "1"); code != 422 || !strings.Contains(string(b), "不能写「rules」") {
		t.Errorf("越界：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/raw-overrides/mihomo", map[string]string{"text": "tcp-concurrent: true\n"}, "If-Match", "1"); code != 200 {
		t.Fatalf("保存：%d %s", code, b)
	}
	if code, _ := e.do("PUT", "/api/raw-overrides/singbox", map[string]string{"text": `{"log":{}}`}, "If-Match", "2"); code != 200 {
		t.Error("保存 sing-box 覆盖失败")
	}
	w, _ := e.st.Working(context.Background())
	if w.Snapshot.RawOverrides.Mihomo != "tcp-concurrent: true\n" || w.Snapshot.RawOverrides.Singbox != `{"log":{}}` {
		t.Errorf("覆盖 = %+v", w.Snapshot.RawOverrides)
	}
	if code, _ := e.do("PUT", "/api/raw-overrides/clash", map[string]string{"text": ""}, "If-Match", "3"); code != 404 {
		t.Error("未知内核应 404")
	}
	if code, _ := e.do("PUT", "/api/raw-overrides/mihomo", "x", "If-Match", "3"); code != 400 {
		t.Error("坏请求应 400")
	}
}

func TestPreviewDraft(t *testing.T) {
	e := newEnv(t)
	e.login()
	b := snap().BaseSettings
	b.LogLevel = "verbose"
	code, body := e.do("POST", "/api/preview", map[string]any{"baseSettings": b, "rawOverrides": model.RawOverrides{Mihomo: "rules: []\n"}})
	var res struct {
		Kernel, Config string
		Errors         []model.ValidationError
	}
	json.Unmarshal(body, &res)
	if code != 200 || res.Kernel != "mihomo" || len(res.Errors) != 2 || res.Errors[0].Entity != model.ValidateBase || res.Errors[1].Entity != model.ValidateRawMihomo {
		t.Errorf("预览：%d %s", code, body)
	}
	if strings.Contains(res.Config, "SECRET123456") {
		t.Error("预览泄露了订阅地址")
	}
	// 只传通用设置；工作副本没变
	code, body = e.do("POST", "/api/preview", map[string]any{})
	json.Unmarshal(body, &res)
	if code != 200 || len(res.Errors) != 0 || !strings.Contains(res.Config, "r1=a.com") {
		t.Errorf("无草稿：%d %s", code, body)
	}
	if w, _ := e.st.Working(context.Background()); w.Version != 1 {
		t.Error("预览不应修改工作副本")
	}
	if code, _ := e.do("POST", "/api/preview", "x"); code != 400 {
		t.Error("坏请求应 400")
	}
}
