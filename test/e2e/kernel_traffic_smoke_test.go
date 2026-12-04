//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jinglu99/junction/test/e2e/harness"
)

func startEnv(t *testing.T) *harness.Env {
	t.Helper()
	env, err := harness.Start(context.Background(), os.Getenv("MIHOMO_BIN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			saveArtifact(t, env.KernelLog)
		}
		env.Close()
	})
	return env
}

// 失败时把内核日志留到 test/e2e/artifacts/go/，CI 会上传。
func saveArtifact(t *testing.T, src string) {
	b, err := os.ReadFile(src)
	if err != nil {
		return
	}
	dir := filepath.Join("artifacts", "go")
	if os.MkdirAll(dir, 0o755) == nil {
		os.WriteFile(filepath.Join(dir, t.Name()+"-mihomo.log"), b, 0o644)
	}
}

func proxyClient(t *testing.T, env *harness.Env) *http.Client {
	t.Helper()
	u, err := url.Parse("http://" + env.MixedAddr)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u)}}
}

func TestKernelTrafficSmoke(t *testing.T) {
	env := startEnv(t)
	client := proxyClient(t, env)

	t.Run("内核 API 可用", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, env.KernelAPI+"/version", nil)
		req.Header.Set("Authorization", "Bearer "+env.KernelSecret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v struct{ Version string }
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil || v.Version == "" {
			t.Fatalf("/version 返回异常：status=%d err=%v", resp.StatusCode, err)
		}
		t.Logf("mihomo %s", v.Version)
	})

	t.Run("经 mixed 端口访问目标网站", func(t *testing.T) {
		resp, err := client.Get(env.TargetURL)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || string(body) != harness.TargetBody {
			t.Fatalf("status=%d body=%q", resp.StatusCode, body)
		}
	})

	t.Run("命中 REJECT 规则的请求被拒绝", func(t *testing.T) {
		resp, err := client.Get(env.BlockedURL)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("期望被拒绝，实际返回 200")
		}
	})
}
