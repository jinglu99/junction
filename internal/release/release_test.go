package release

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
)

// gh 是假的 GitHub：记下请求，按路径返回响应。
type gh struct {
	srv    *httptest.Server
	hits   atomic.Int32
	header http.Header
	handle func(path string) (int, string)
}

func newGH(t *testing.T, handle func(path string) (int, string)) *gh {
	t.Helper()
	g := &gh{handle: handle}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.hits.Add(1)
		g.header = r.Header.Clone()
		code, body := g.handle(r.URL.RequestURI())
		w.Header().Set("X-RateLimit-Remaining", "59")
		if code == http.StatusForbidden {
			w.Header().Set("X-RateLimit-Remaining", "0")
		}
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(g.srv.Close)
	return g
}

const releasesJSON = `[
 {"tag_name":"v1.19.35","prerelease":false,"published_at":"2026-12-01T07:01:35Z","body":"**新功能**\n\n- 修复了一些问题",
  "assets":[{"name":"mihomo-linux-amd64-v1.19.35.gz","size":1,"digest":"sha256:aaa"},
            {"name":"mihomo-linux-amd64-compatible-v1.19.35.gz","size":22766457,"digest":"sha256:2763f5b414527f7baf6dc57e3f82f3ab561eedf34bfd7c2f2cde1f7e592efe06","browser_download_url":"https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-amd64-compatible-v1.19.35.gz"}]},
 {"tag_name":"v1.19.36-alpha.1","prerelease":true,"published_at":"2026-12-02T07:01:35Z","body":"alpha",
  "assets":[{"name":"mihomo-linux-amd64-compatible-v1.19.36-alpha.1.gz","size":9}]},
 {"tag_name":"v1.19.34","prerelease":false,"published_at":"2026-11-11T07:01:35Z","body":"",
  "assets":[{"name":"mihomo-darwin-arm64-v1.19.34.gz","size":2,"digest":"sha256:1a7a"}]},
 {"tag_name":"Prerelease-Alpha","prerelease":true,"published_at":"2024-08-12T17:01:02Z","body":"","assets":[]}
]`

func linuxAMD64(g *gh) *Source {
	s := New(kernel.Mihomo, g.srv.URL, "https://mirror.example")
	s.Platform = Platform{OS: "linux", Arch: "amd64"}
	return s
}

func TestAssetName(t *testing.T) {
	for _, c := range []struct {
		kernel kernel.Name
		plat   Platform
		tag    string
		want   string
	}{
		{kernel.Mihomo, Platform{"linux", "amd64", 0}, "v1.19.34", "mihomo-linux-amd64-compatible-v1.19.34.gz"},
		{kernel.Mihomo, Platform{"linux", "arm64", 0}, "v1.19.34", "mihomo-linux-arm64-v1.19.34.gz"},
		{kernel.Mihomo, Platform{"linux", "arm", 7}, "v1.19.34", "mihomo-linux-armv7-v1.19.34.gz"},
		{kernel.Mihomo, Platform{"linux", "arm", 6}, "v1.19.34", ""},
		{kernel.Mihomo, Platform{"darwin", "arm64", 0}, "v1.19.34", "mihomo-darwin-arm64-v1.19.34.gz"},
		{kernel.Mihomo, Platform{"darwin", "amd64", 0}, "v1.19.34", "mihomo-darwin-amd64-v1.19.34.gz"},
		{kernel.Mihomo, Platform{"windows", "amd64", 0}, "v1.19.34", ""},
		{kernel.Mihomo, Platform{"linux", "386", 0}, "v1.19.34", ""},
		{kernel.Singbox, Platform{"linux", "amd64", 0}, "v1.14.8", "sing-box-1.14.8-linux-amd64.tar.gz"},
		{kernel.Singbox, Platform{"linux", "arm", 7}, "v1.14.8", "sing-box-1.14.8-linux-armv7.tar.gz"},
		{kernel.Singbox, Platform{"darwin", "arm64", 0}, "1.14.8", "sing-box-1.14.8-darwin-arm64.tar.gz"},
		{kernel.Singbox, Platform{"linux", "mips", 0}, "v1.14.8", ""},
	} {
		if got := c.plat.AssetName(c.kernel, c.tag); got != c.want {
			t.Errorf("%s %s/%s %s = %q，期望 %q", c.kernel, c.plat.OS, c.plat.Arch, c.tag, got, c.want)
		}
	}
}

func TestList(t *testing.T) {
	g := newGH(t, func(path string) (int, string) { return 200, releasesJSON })
	s := linuxAMD64(g)
	ctx := context.Background()

	all, err := s.List(ctx, 10, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Tag != "v1.19.35" || all[1].Tag != "v1.19.34" {
		t.Fatalf("稳定版 = %+v", all)
	}
	a := all[0]
	if a.Prerelease || a.Notes != "**新功能**\n\n- 修复了一些问题" || a.PublishedAt.Year() != 2026 {
		t.Errorf("Release = %+v", a)
	}
	want := Asset{Name: "mihomo-linux-amd64-compatible-v1.19.35.gz", Size: 22766457, Digest: "sha256:2763f5b414527f7baf6dc57e3f82f3ab561eedf34bfd7c2f2cde1f7e592efe06",
		URL: "https://mirror.example/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-amd64-compatible-v1.19.35.gz"}
	if a.Asset == nil || *a.Asset != want {
		t.Errorf("Asset = %+v，期望 %+v", a.Asset, want)
	}
	// v1.19.34 只有 darwin 的文件：这个平台装不了
	if all[1].Asset != nil {
		t.Errorf("没有本平台文件时 Asset 应为空：%+v", all[1].Asset)
	}

	// 含预发布版本；数量上限
	withPre, err := s.List(ctx, 10, true, false)
	if err != nil || len(withPre) != 4 || withPre[1].Tag != "v1.19.36-alpha.1" || !withPre[1].Prerelease || withPre[1].Asset == nil || withPre[1].Asset.Digest != "" {
		t.Errorf("含预发布 = %+v（%v）", withPre, err)
	}
	two, _ := s.List(ctx, 2, true, false)
	if len(two) != 2 {
		t.Errorf("count = %d", len(two))
	}
	if g.hits.Load() != 1 {
		t.Errorf("同样的列表应当只请求一次，实际 %d 次", g.hits.Load())
	}
	if s.CachedAt().IsZero() {
		t.Error("CachedAt 应当有值")
	}
}

func TestCache(t *testing.T) {
	body := releasesJSON
	g := newGH(t, func(string) (int, string) { return 200, body })
	s := linuxAMD64(g)
	ctx := context.Background()
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }

	first, _ := s.List(ctx, 10, false, false)
	if first[0].Tag != "v1.19.35" {
		t.Fatalf("first = %+v", first)
	}
	// 一小时之内都用缓存，即使 GitHub 上的内容变了
	body = strings.Replace(releasesJSON, "v1.19.35", "v1.19.99", 1)
	clock = clock.Add(59 * time.Minute)
	if again, _ := s.List(ctx, 10, false, false); again[0].Tag != "v1.19.35" || g.hits.Load() != 1 {
		t.Errorf("59 分钟后应当还是缓存：%+v，请求 %d 次", again, g.hits.Load())
	}
	// 过了一小时重新拉取；refresh 立即重新拉取
	clock = clock.Add(2 * time.Minute)
	if again, _ := s.List(ctx, 10, false, false); again[0].Tag != "v1.19.99" || g.hits.Load() != 2 {
		t.Errorf("一小时后应当重新拉取：%+v，请求 %d 次", again, g.hits.Load())
	}
	if _, err := s.List(ctx, 10, false, true); err != nil || g.hits.Load() != 3 {
		t.Errorf("refresh：%v，请求 %d 次", err, g.hits.Load())
	}
	// 之后的拉取失败：平时继续用上次的列表（CachedAt 看得出它有多旧），明确要求刷新时报告失败
	g.handle = func(string) (int, string) { return 500, "oops" }
	clock = clock.Add(2 * time.Hour)
	if again, err := s.List(ctx, 10, false, false); err != nil || again[0].Tag != "v1.19.99" || !s.CachedAt().Equal(clock.Add(-2*time.Hour)) {
		t.Errorf("失败后 = %+v（%v），CachedAt = %v", again, err, s.CachedAt())
	}
	if _, err := s.List(ctx, 10, false, true); err == nil {
		t.Error("刷新失败时应当报错")
	}
}

func TestByTag(t *testing.T) {
	g := newGH(t, func(path string) (int, string) {
		if strings.HasPrefix(path, "/repos/MetaCubeX/mihomo/releases/tags/") {
			if strings.HasSuffix(path, "/v1.19.33") {
				return 200, `{"tag_name":"v1.19.33","prerelease":false,"published_at":"2026-10-21T16:56:13Z","body":"旧版","assets":[{"name":"mihomo-linux-amd64-compatible-v1.19.33.gz","size":1,"digest":"sha256:3865"}]}`
			}
			return 404, `{"message":"Not Found"}`
		}
		return 200, releasesJSON
	})
	s := linuxAMD64(g)
	ctx := context.Background()

	// 缓存里有的不再请求
	r, err := s.ByTag(ctx, "v1.19.35")
	if err != nil || r.Asset == nil || r.Asset.Digest != "sha256:2763f5b414527f7baf6dc57e3f82f3ab561eedf34bfd7c2f2cde1f7e592efe06" || g.hits.Load() != 1 {
		t.Fatalf("ByTag = %+v（%v），请求 %d 次", r, err, g.hits.Load())
	}
	// 缓存里没有的单独请求一次
	r, err = s.ByTag(ctx, "v1.19.33")
	if err != nil || r.Notes != "旧版" || r.Asset == nil || r.Asset.Digest != "sha256:3865" ||
		r.Asset.URL != "https://mirror.example/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-compatible-v1.19.33.gz" || g.hits.Load() != 2 {
		t.Errorf("ByTag = %+v（%v），请求 %d 次", r, err, g.hits.Load())
	}
	if _, err := s.ByTag(ctx, "v1.19.00"); !errors.Is(err, ErrNotFound) {
		t.Errorf("不存在的版本：err = %v，期望 ErrNotFound", err)
	}
}

func TestRequestErrors(t *testing.T) {
	for _, c := range []struct {
		what  string
		code  int
		retry bool // 之后能不能再成功
		want  string
	}{
		{"次数用完（403）", http.StatusForbidden, false, "调用次数已用完"},
		{"次数用完（429）", http.StatusTooManyRequests, false, "调用次数已用完"},
		{"token 无效", http.StatusUnauthorized, false, "GITHUB_TOKEN"},
		{"不存在", http.StatusNotFound, false, "没有这个版本"},
		{"服务器出错", http.StatusInternalServerError, true, "HTTP 500"},
	} {
		code := c.code
		g := newGH(t, func(string) (int, string) {
			if code == 0 {
				return 200, releasesJSON
			}
			return code, "{}"
		})
		s := linuxAMD64(g)
		if _, err := s.List(context.Background(), 10, false, false); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s：err = %v，期望包含 %q", c.what, err, c.want)
		}
		if c.retry {
			code = 0
			if _, err := s.List(context.Background(), 10, false, false); err != nil {
				t.Errorf("%s：恢复后应当能取到：%v", c.what, err)
			}
		}
	}
	// 连不上、响应不是 JSON
	s := New(kernel.Mihomo, "http://127.0.0.1:1", "https://github.com")
	s.Platform = Platform{OS: "linux", Arch: "amd64"}
	if _, err := s.List(context.Background(), 10, false, false); err == nil || !strings.Contains(err.Error(), "连不上 GitHub") {
		t.Errorf("连不上：err = %v", err)
	}
	bad := newGH(t, func(string) (int, string) { return 200, "<html>" })
	if _, err := linuxAMD64(bad).List(context.Background(), 10, false, false); err == nil || !strings.Contains(err.Error(), "看不懂") {
		t.Errorf("坏响应：err = %v", err)
	}
}

func TestRequestHeaders(t *testing.T) {
	g := newGH(t, func(path string) (int, string) {
		if path != "/repos/SagerNet/sing-box/releases?per_page=7" {
			t.Errorf("path = %q", path)
		}
		return 200, `[{"tag_name":"v1.14.8","assets":[]}]`
	})
	s := New(kernel.Singbox, g.srv.URL, "https://github.com")
	s.Token, s.FetchN = "tok_123", 7
	if _, err := s.List(context.Background(), 5, true, false); err != nil {
		t.Fatal(err)
	}
	if g.header.Get("Authorization") != "Bearer tok_123" || g.header.Get("Accept") != "application/vnd.github+json" || g.header.Get("User-Agent") != "junction" {
		t.Errorf("请求头 = %v", g.header)
	}
}
