package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/release"
	"github.com/jinglu99/junction/internal/watchdog"
)

const ghReleases = `[
 {"tag_name":"v1.19.36-alpha.1","prerelease":true,"published_at":"2026-12-02T07:01:35Z","body":"alpha",
  "assets":[{"name":"mihomo-linux-amd64-compatible-v1.19.36-alpha.1.gz","size":9,"digest":"sha256:ccc"}]},
 {"tag_name":"v1.19.35","prerelease":false,"published_at":"2026-12-01T07:01:35Z","body":"**新功能**",
  "assets":[{"name":"mihomo-linux-amd64-compatible-v1.19.35.gz","size":10,"digest":"sha256:2763f5b414527f7baf6dc57e3f82f3ab561eedf34bfd7c2f2cde1f7e592efe06"}]},
 {"tag_name":"v1.19.34","prerelease":false,"published_at":"2026-11-11T07:01:35Z","body":"",
  "assets":[{"name":"mihomo-linux-amd64-compatible-v1.19.34.gz","size":11,"digest":"sha256:2763f5b414527f7baf6dc57e3f82f3ab561eedf34bfd7c2f2cde1f7e592efe06"}]},
 {"tag_name":"v1.19.33","prerelease":false,"published_at":"2026-10-21T16:56:13Z","body":"旧版",
  "assets":[{"name":"mihomo-darwin-arm64-v1.19.33.gz","size":12,"digest":"sha256:060b"}]},
 {"tag_name":"v1.19.32","prerelease":false,"published_at":"2026-09-30T17:09:36Z","body":"没有校验值",
  "assets":[{"name":"mihomo-linux-amd64-compatible-v1.19.32.gz","size":13}]}
]`

// versionsEnv 假装一台机器：装了 mihomo v1.19.33 和 v1.19.34（current 指向 v1.19.34），内核正在运行 v1.19.34。
func versionsEnv(t *testing.T, gh func(path string) (int, string)) (*env, *atomic.Int32) {
	t.Helper()
	e := newEnv(t)
	root := t.TempDir()
	for _, v := range []string{"v1.19.33", "v1.19.34"} {
		dir := filepath.Join(root, "mihomo", v)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "mihomo"), []byte("bin"), 0o755)
	}
	os.Symlink("v1.19.34", filepath.Join(root, "mihomo", "current"))
	os.MkdirAll(filepath.Join(root, "sing-box", "1.14.7"), 0o755)
	os.WriteFile(filepath.Join(root, "sing-box", "1.14.7", "sing-box"), []byte("bin"), 0o755)

	hits := &atomic.Int32{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		code, body := 500, "oops"
		if gh != nil {
			code, body = gh(r.URL.RequestURI())
		}
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(fake.Close)

	wd := watchdog.New(func(context.Context) (string, error) { return "v1.19.34", nil })
	wd.Check(context.Background())
	s := &Server{
		Store: e.st, Applier: &apply.Applier{Store: e.st, Kernel: e.k}, Watchdog: wd,
		Kernels:  kernels.Dir{Root: root},
		Releases: releasesAt(fake.URL),
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	e2 := &env{t: t, srv: srv, c: &http.Client{Jar: jar}, st: e.st, k: e.k, api: s}
	e2.login()
	return e2, hits
}

// releasesAt 给两个内核各建一个指向假 GitHub 的发布源（和管理服务的组装方式一样：每个内核一个，缓存才留得住）。
func releasesAt(api string) func(kernel.Name) *release.Source {
	sources := map[kernel.Name]*release.Source{}
	for _, k := range []kernel.Name{kernel.Mihomo, kernel.Singbox} {
		src := release.New(k, api, "https://dl.example")
		src.Platform = release.Platform{OS: "linux", Arch: "amd64"}
		sources[k] = src
	}
	return func(k kernel.Name) *release.Source { return sources[k] }
}

func TestKernelVersions(t *testing.T) {
	e, hits := versionsEnv(t, func(path string) (int, string) {
		if path != "/repos/MetaCubeX/mihomo/releases?per_page=20" && path != "/repos/SagerNet/sing-box/releases?per_page=20" {
			t.Errorf("path = %q", path)
		}
		return 200, ghReleases
	})

	code, b := e.do("GET", "/api/kernel/versions", nil)
	var v versionsResp
	json.Unmarshal(b, &v)
	if code != 200 || v.Kernel != "mihomo" || v.Running != "v1.19.34" || v.Current != "v1.19.34" || v.Error != "" || v.CheckedAt == 0 {
		t.Fatalf("%d %s", code, b)
	}
	if len(v.Installed) != 2 || v.Installed[0].Version != "v1.19.34" || !v.Installed[0].Current || v.Installed[1].Version != "v1.19.33" || v.Installed[1].Current || v.Installed[0].Size != 3 {
		t.Errorf("Installed = %+v", v.Installed)
	}
	type flags = struct {
		Tag         string
		Installed   bool
		Newer       bool
		Installable bool
		Reason      string
	}
	var got []flags
	json.Unmarshal(b, &struct {
		Available *[]flags `json:"available"`
	}{&got})
	want := []flags{
		{"v1.19.35", false, true, true, ""},
		{"v1.19.34", true, false, true, ""},
		{"v1.19.33", true, false, true, ""},
		{"v1.19.32", false, false, false, "GitHub 没有提供这个文件的 sha256，无法校验"},
	}
	if len(got) != len(want) {
		t.Fatalf("Available = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Available[%d] = %+v，期望 %+v", i, got[i], want[i])
		}
	}
	var first struct {
		Available []struct {
			Notes string                `json:"notes"`
			Asset *struct{ URL string } `json:"asset"`
		} `json:"available"`
	}
	json.Unmarshal(b, &first)
	if first.Available[0].Notes != "**新功能**" || first.Available[0].Asset == nil || !strings.HasSuffix(first.Available[0].Asset.URL, "/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-amd64-compatible-v1.19.35.gz") {
		t.Errorf("第一个版本的说明或下载地址不对：%+v", first.Available[0])
	}

	// 含预发布版；同样的列表只向 GitHub 请求一次，要求刷新时再请求
	_, b = e.do("GET", "/api/kernel/versions?prerelease=1", nil)
	if !strings.HasPrefix(string(b), `{"kernel":"mihomo","running":"v1.19.34","current":"v1.19.34"`) || !strings.Contains(string(b), `"tag":"v1.19.36-alpha.1","prerelease":true`) || hits.Load() != 1 {
		t.Errorf("含预发布 = %s，请求 %d 次", b, hits.Load())
	}
	e.do("GET", "/api/kernel/versions?refresh=1", nil)
	if hits.Load() != 2 {
		t.Errorf("刷新后请求 %d 次，期望 2", hits.Load())
	}

	// 另一个内核：没有在运行，已安装的目录名不带 v
	_, b = e.do("GET", "/api/kernel/versions?kernel=singbox", nil)
	var sb versionsResp
	json.Unmarshal(b, &sb)
	if sb.Kernel != "singbox" || sb.Running != "" || len(sb.Installed) != 1 || sb.Installed[0].Version != "1.14.7" {
		t.Errorf("singbox = %s", b)
	}
	if code, b := e.do("GET", "/api/kernel/versions?kernel=xray", nil); code != 400 {
		t.Errorf("未知内核：%d %s", code, b)
	}
}

func TestKernelVersionsDegraded(t *testing.T) {
	// GitHub 通不了：已安装的照常返回，并说明原因
	e, _ := versionsEnv(t, nil)
	_, b := e.do("GET", "/api/kernel/versions", nil)
	var v versionsResp
	json.Unmarshal(b, &v)
	if v.Error == "" || !strings.Contains(v.Error, "HTTP 500") || len(v.Installed) != 2 || v.Available == nil || len(v.Available) != 0 || v.CheckedAt != 0 {
		t.Errorf("GitHub 不通时 = %s", b)
	}

	// 没有安装目录（例如开发机）、也没有配置发布源：不报错，已安装为空
	s := &Server{Store: e.st, Applier: &apply.Applier{Store: e.st, Kernel: e.k}, Kernels: kernels.Dir{Root: filepath.Join(t.TempDir(), "none")}}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	e2 := &env{t: t, srv: srv, c: &http.Client{Jar: jar}, st: e.st}
	e2.login()
	_, b = e2.do("GET", "/api/kernel/versions", nil)
	if string(b) != `{"kernel":"mihomo","running":"","current":"","installed":[],"available":[]}`+"\n" {
		t.Errorf("没有安装目录、没有发布源时 = %s", b)
	}
}
