package mihomo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientReload(t *testing.T) {
	var gotPath, gotAuth, gotQuery, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotQuery, gotAuth = r.Method, r.URL.RawQuery, r.Header.Get("Authorization")
		var body struct{ Path string }
		json.NewDecoder(r.Body).Decode(&body)
		gotPath = body.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL + "/", Secret: "s3"}
	if err := c.Reload(context.Background(), "/data/mihomo/config.yaml"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut || gotQuery != "force=true" || gotAuth != "Bearer s3" || gotPath != "/data/mihomo/config.yaml" {
		t.Errorf("请求 = %s ?%s auth=%q path=%q", gotMethod, gotQuery, gotAuth, gotPath)
	}
}

func TestClientVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/version" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"meta":true,"version":"v1.19.34"}`))
	}))
	defer srv.Close()
	v, err := (&Client{BaseURL: srv.URL}).Version(context.Background())
	if err != nil || v != "v1.19.34" {
		t.Errorf("Version = %q, %v", v, err)
	}
}

func TestClientErrors(t *testing.T) {
	// 处理函数不读请求体时，服务端察觉不到客户端断开；关闭服务前显式放行。
	release := make(chan struct{})
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"secret 不对", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
			"secret 与内核配置不一致"},
		{"内核报错（JSON）", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"message":"Body invalid"}`))
		}, "内核返回错误（HTTP 400）：Body invalid"},
		{"内核报错（文本）", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("oops\n"))
		}, "内核返回错误（HTTP 500）：oops"},
		{"超时", func(w http.ResponseWriter, r *http.Request) { <-release }, "无法连接内核 API"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := (&Client{BaseURL: srv.URL}).Reload(ctx, "/x")
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "热加载失败") {
				t.Errorf("err = %v，期望包含 %q", err, tt.want)
			}
			if tt.name == "超时" {
				close(release)
			}
		})
	}

	if _, err := (&Client{BaseURL: "http://127.0.0.1:1"}).Version(context.Background()); err == nil || !strings.Contains(err.Error(), "请确认内核正在运行") {
		t.Errorf("连接失败 err = %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not json")) }))
	defer srv.Close()
	if _, err := (&Client{BaseURL: srv.URL}).Version(context.Background()); err == nil || !strings.Contains(err.Error(), "解析内核版本") {
		t.Errorf("坏响应 err = %v", err)
	}
	if err := (&Client{BaseURL: "://bad"}).Reload(context.Background(), "/x"); err == nil {
		t.Error("非法地址应报错")
	}
}
