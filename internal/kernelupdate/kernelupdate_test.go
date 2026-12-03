package kernelupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/release"
)

var now = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

// fakeGitHub 提供两个内核的发布信息和发布文件。assets 的键是“内核/标签”，值是发布文件的内容；
// 各个 map 用来制造各种发布信息上的问题。
type fakeGitHub struct {
	srv      *httptest.Server
	hits     atomic.Int32
	assets   map[string][]byte
	fail     map[string]int  // 下载时返回的状态码
	corrupt  map[string]bool // 下载时给出和登记的 sha256 对不上的内容
	noDigest map[string]bool // 接口里不登记 sha256
	noAsset  map[string]bool // 接口里没有本平台的文件
	missing  map[string]bool // 接口里没有这个版本
}

func gz(data []byte) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write(data)
	w.Close()
	return b.Bytes()
}

// noisy 生成压缩不了的内容（伪随机字节）。
func noisy(n int) []byte {
	b := make([]byte, n)
	rnd := rand.New(rand.NewSource(1))
	for i := range b {
		b[i] = byte(rnd.Intn(256))
	}
	return b
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func assetKey(k kernel.Name, tag string) string { return string(k) + "/" + tag }

func newGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{assets: map[string][]byte{}, fail: map[string]int{}, corrupt: map[string]bool{},
		noDigest: map[string]bool{}, noAsset: map[string]bool{}, missing: map[string]bool{}}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.hits.Add(1)
	for _, repo := range []struct {
		k    kernel.Name
		path string
	}{{kernel.Mihomo, "MetaCubeX/mihomo"}, {kernel.Singbox, "SagerNet/sing-box"}} {
		base := "/repos/" + repo.path + "/releases"
		key := func(tag string) string { return assetKey(repo.k, tag) }
		switch {
		case strings.HasPrefix(r.URL.Path, base+"/tags/"):
			tag := strings.TrimPrefix(r.URL.Path, base+"/tags/")
			if g.missing[key(tag)] {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, g.releaseJSON(repo.k, tag))
			return
		case r.URL.Path == base:
			out := "["
			first := true
			for k, asset := range g.assets {
				if kernel.Name(strings.SplitN(k, "/", 2)[0]) != repo.k {
					continue
				}
				if !first {
					out += ","
				}
				first = false
				out += g.releaseJSON(repo.k, strings.SplitN(k, "/", 2)[1])
				_ = asset
			}
			fmt.Fprint(w, out+"]")
			return
		case strings.HasPrefix(r.URL.Path, "/"+repo.path+"/releases/download/"):
			rest := strings.TrimPrefix(r.URL.Path, "/"+repo.path+"/releases/download/")
			tag, name, _ := strings.Cut(rest, "/")
			asset := g.assets[key(tag)]
			if code := g.fail[key(tag)]; code != 0 {
				w.WriteHeader(code)
				return
			}
			if name != release.DefaultPlatform().AssetName(repo.k, tag) || asset == nil {
				http.NotFound(w, r)
				return
			}
			if g.corrupt[key(tag)] {
				w.Write([]byte("tampered"))
				return
			}
			w.Write(asset)
			return
		}
	}
	http.NotFound(w, r)
}

func (g *fakeGitHub) releaseJSON(k kernel.Name, tag string) string {
	asset := g.assets[assetKey(k, tag)]
	a := map[string]any{"name": release.DefaultPlatform().AssetName(k, tag), "size": len(asset)}
	if !g.noDigest[assetKey(k, tag)] {
		a["digest"] = sum(asset)
	}
	assets := []any{}
	if !g.noAsset[assetKey(k, tag)] {
		assets = append(assets, a)
	}
	b, _ := json.Marshal(map[string]any{"tag_name": tag, "prerelease": false, "published_at": "2026-11-28T07:01:35Z", "body": "说明", "assets": assets})
	return string(b)
}

// offer 发布一个版本，content 是发布文件的内容。
func (g *fakeGitHub) offer(k kernel.Name, tag string, content []byte) {
	g.assets[assetKey(k, tag)] = content
}

type fixture struct {
	g      *fakeGitHub
	env    Env
	root   string // 内核安装目录
	check  []string
	checkE error
}

// newFixture 准备安装目录：已经装了 v1.0.0（current）、v0.9.0、v0.8.0、v0.7.0。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{g: newGitHub(t), root: t.TempDir()}
	for _, v := range []string{"v1.0.0", "v0.9.0", "v0.8.0", "v0.7.0"} {
		installFake(t, f.root, "mihomo", v, "bin-"+v)
	}
	if err := os.Symlink("v1.0.0", filepath.Join(f.root, "mihomo", "current")); err != nil {
		t.Fatal(err)
	}
	f.env = Env{DataDir: t.TempDir(), KernelsDir: f.root, APIBase: f.g.srv.URL, DownloadBase: f.g.srv.URL,
		Client: f.g.srv.Client(), Now: func() time.Time { return now },
		Check: func(_ context.Context, _ kernel.Name, bin string) error {
			f.check = append(f.check, bin)
			return f.checkE
		}}
	return f
}

func installFake(t *testing.T, root, kernelDir, version, content string) {
	t.Helper()
	dir := filepath.Join(root, kernelDir, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, kernelDir), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) bin(version string) string {
	return filepath.Join(f.root, "mihomo", version, "mihomo")
}

func (f *fixture) current() string {
	target, err := os.Readlink(filepath.Join(f.root, "mihomo", "current"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// leftovers 返回内核目录里残留的临时文件和目录。
func (f *fixture) leftovers(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.root, "mihomo"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestParse(t *testing.T) {
	for instance, want := range map[string]Request{
		"mihomo-v1.19.35":             {Kernel: kernel.Mihomo, Tag: "v1.19.35"},
		"mihomo-v1.19.35-direct":      {Kernel: kernel.Mihomo, Tag: "v1.19.35"},
		"mihomo-v1.19.35-proxy":       {Kernel: kernel.Mihomo, Tag: "v1.19.35", ViaProxy: true},
		"singbox-v1.14.8-proxy":       {Kernel: kernel.Singbox, Tag: "v1.14.8", ViaProxy: true},
		"mihomo-v1.19.36-alpha.1":     {Kernel: kernel.Mihomo, Tag: "v1.19.36-alpha.1"},
		"mihomo-v1.19.36-alpha-proxy": {Kernel: kernel.Mihomo, Tag: "v1.19.36-alpha", ViaProxy: true},
	} {
		got, err := Parse(instance)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %+v（%v），期望 %+v", instance, got, err, want)
		}
	}
	for _, instance := range []string{
		"", "mihomo", "mihomo-", "-v1.19.35", "xray-v1.19.35", "mihomo-current", "mihomo-v1/..", "mihomo-../x", "mihomo-.hidden",
		"mihomo v1.19.35", "mihomo-v1.19.35;", "mihomo-" + strings.Repeat("a", 70),
	} {
		if _, err := Parse(instance); !errors.Is(err, ErrInstance) {
			t.Errorf("Parse(%q) err = %v，期望 ErrInstance", instance, err)
		}
	}
}

func TestRunInstallsAndSwitches(t *testing.T) {
	f := newFixture(t)
	f.g.offer(kernel.Mihomo, "v1.1.0", gz([]byte("new binary")))

	res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.1.0"}, f.env)
	if !res.OK || res.Step != "" || res.Version != "v1.1.0" || res.FinishedAt != now.UnixMilli() {
		t.Fatalf("Result = %+v", res)
	}
	// 下载的文件校验过、解压到了版本目录，权限让管理服务也能运行它
	if b, err := os.ReadFile(f.bin("v1.1.0")); err != nil || string(b) != "new binary" {
		t.Errorf("新版本的二进制 = %q（%v）", b, err)
	}
	for path, want := range map[string]os.FileMode{f.bin("v1.1.0"): 0o755, filepath.Dir(f.bin("v1.1.0")): 0o755} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s 的权限 = %v（%v），期望 %o", path, info, err, want)
		}
	}
	// 用新版本校验过，current 切到新版本
	if want := []string{f.bin("v1.1.0")}; !reflect.DeepEqual(f.check, want) {
		t.Errorf("校验 = %v，期望 %v", f.check, want)
	}
	if f.current() != "v1.1.0" {
		t.Errorf("current = %s", f.current())
	}
	// 连同新版本只保留最近 3 个：v0.8.0、v0.7.0 被清理
	for _, v := range []string{"v1.0.0", "v0.9.0"} {
		if _, err := os.Stat(f.bin(v)); err != nil {
			t.Errorf("%s 不该被清理：%v", v, err)
		}
	}
	for _, v := range []string{"v0.8.0", "v0.7.0"} {
		if _, err := os.Stat(f.bin(v)); !os.IsNotExist(err) {
			t.Errorf("%s 应当被清理（%v）", v, err)
		}
	}
	if res.Message != "已清理旧版本：v0.8.0、v0.7.0" {
		t.Errorf("Message = %q", res.Message)
	}
	if left := f.leftovers(t); len(left) != 0 {
		t.Errorf("留下了临时文件：%v", left)
	}
	// 向 GitHub 问了一次发布信息、下载了一次
	if f.g.hits.Load() != 2 {
		t.Errorf("GitHub 请求数 = %d，期望 2", f.g.hits.Load())
	}
}

func TestRunAlreadyInstalledSkipsDownload(t *testing.T) {
	f := newFixture(t)
	res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v0.9.0"}, f.env)
	if !res.OK || res.Version != "v0.9.0" || f.current() != "v0.9.0" || f.g.hits.Load() != 0 || len(f.check) != 1 {
		t.Fatalf("Result = %+v，current = %s，GitHub 请求数 = %d，校验 %d 次", res, f.current(), f.g.hits.Load(), len(f.check))
	}
	// 切过去的旧版本一定保留，不会因为“只保留 3 个”被删
	if _, err := os.Stat(f.bin("v0.9.0")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(f.bin("v0.7.0")); !os.IsNotExist(err) {
		t.Error("v0.7.0 应当被清理")
	}
}

func TestRunFailures(t *testing.T) {
	newTag, oldTag := "v1.1.0", "v0.9.0"
	for _, c := range []struct {
		what  string
		tag   string
		setUp func(f *fixture) // 在大小上限恢复默认之后执行
		kept  bool             // 这个版本本来就装着：失败后不该被删
		step  string
		want  string
	}{
		{"GitHub 上没有这个版本", newTag, func(f *fixture) { f.g.missing[assetKey(kernel.Mihomo, newTag)] = true }, false, "release", "没有这个版本"},
		{"没有本平台的文件", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, gz([]byte("x")))
			f.g.noAsset[assetKey(kernel.Mihomo, newTag)] = true
		}, false, "release", "没有发布这个平台的文件"},
		{"没有 sha256", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, gz([]byte("x")))
			f.g.noDigest[assetKey(kernel.Mihomo, newTag)] = true
		}, false, "release", "无法校验"},
		{"下载失败", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, gz([]byte("x")))
			f.g.fail[assetKey(kernel.Mihomo, newTag)] = 503
		}, false, "download", "HTTP 503"},
		{"sha256 不一致", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, gz([]byte("x")))
			f.g.corrupt[assetKey(kernel.Mihomo, newTag)] = true
		}, false, "download", "sha256 不一致"},
		{"发布文件不是压缩包", newTag, func(f *fixture) { f.g.offer(kernel.Mihomo, newTag, []byte("<html>不是文件</html>")) }, false, "extract", "不是 gzip"},
		{"下载的文件太大", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, noisy(5000)) // 压缩不了的内容，文件本身就超过上限
			maxArchive = 1000
		}, false, "download", "超过"},
		{"解压出来的文件太大", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, gz([]byte(strings.Repeat("x", 5000))))
			maxBinary = 1000
		}, false, "extract", "超过"},
		{"新版本校验当前配置不通过", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, gz([]byte("x")))
			f.checkE = errors.New("配置里有不认识的字段")
		}, false, "check", "校验当前配置不通过：配置里有不认识的字段"},
		{"已经装着的版本校验不通过", oldTag, func(f *fixture) { f.checkE = errors.New("配置里有不认识的字段") }, true, "check", "校验当前配置不通过"},
		{"数据目录不是绝对路径", newTag, func(f *fixture) {
			f.g.offer(kernel.Mihomo, newTag, gz([]byte("x")))
			f.env.DataDir = "data"
		}, false, "request", "绝对路径"},
		{"current 是个目录，换不掉", oldTag, func(f *fixture) {
			link := filepath.Join(f.root, "mihomo", "current")
			os.Remove(link)
			os.Mkdir(link, 0o755)
		}, true, "switch", ""},
	} {
		t.Run(c.what, func(t *testing.T) {
			f := newFixture(t)
			maxArchive, maxBinary = 300<<20, 300<<20
			t.Cleanup(func() { maxArchive, maxBinary = 300<<20, 300<<20 })
			c.setUp(f)

			res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: c.tag}, f.env)
			if res.OK || res.Step != c.step || !strings.Contains(res.Message, c.want) || res.Version != c.tag || res.FinishedAt != now.UnixMilli() {
				t.Fatalf("Result = %+v，期望步骤 %q、包含 %q", res, c.step, c.want)
			}
			// current 没变，没留下临时文件
			if c.step != "switch" && f.current() != "v1.0.0" {
				t.Errorf("current = %s", f.current())
			}
			if left := f.leftovers(t); len(left) != 0 {
				t.Errorf("留下了临时文件：%v", left)
			}
			_, statErr := os.Stat(f.bin(c.tag))
			switch {
			case c.kept && statErr != nil:
				t.Errorf("本来就装着的版本被删了：%v", statErr)
			case !c.kept && c.step != "switch" && statErr == nil:
				t.Error("失败的安装留下了半成品版本目录")
			}
		})
	}
}

func TestRunReplacesHalfInstalledDir(t *testing.T) {
	f := newFixture(t)
	f.g.offer(kernel.Mihomo, "v1.1.0", gz([]byte("x")))
	// 上一次装到一半留下的目录（没有二进制）
	if err := os.MkdirAll(filepath.Dir(f.bin("v1.1.0")), 0o700); err != nil {
		t.Fatal(err)
	}
	if res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.1.0"}, f.env); !res.OK {
		t.Fatalf("Result = %+v", res)
	}
	if _, err := os.Stat(f.bin("v1.1.0")); err != nil {
		t.Errorf("没有装上：%v", err)
	}

	// 版本目录是个符号链接：不碰
	f.g.offer(kernel.Mihomo, "v1.2.0", gz([]byte("y")))
	os.Remove(filepath.Dir(f.bin("v1.2.0")))
	if err := os.Symlink(filepath.Dir(f.bin("v1.0.0")), filepath.Dir(f.bin("v1.2.0"))); err != nil {
		t.Fatal(err)
	}
	if res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.2.0"}, f.env); res.OK || res.Step != "install" || !strings.Contains(res.Message, "不是普通目录") {
		t.Errorf("Result = %+v", res)
	}
	if info, err := os.Lstat(filepath.Dir(f.bin("v1.2.0"))); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("符号链接被动了（%v）", err)
	}
}

func TestRunViaProxy(t *testing.T) {
	f := newFixture(t)
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			for _, x := range v {
				w.Header().Add(k, x)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	t.Cleanup(proxy.Close)
	f.env.Proxy = proxy.URL

	// 直连下载不经过代理
	f.g.offer(kernel.Mihomo, "v1.1.0", gz([]byte("direct")))
	if res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.1.0"}, f.env); !res.OK || proxied.Load() != 0 {
		t.Fatalf("直连：Result = %+v，经过代理 %d 次", res, proxied.Load())
	}
	// GitHub 的接口请求直连，发布文件经代理下载
	f.g.offer(kernel.Mihomo, "v1.2.0", gz([]byte("via proxy")))
	if res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.2.0", ViaProxy: true}, f.env); !res.OK || proxied.Load() != 1 {
		t.Fatalf("经代理：Result = %+v，经过代理 %d 次", res, proxied.Load())
	}
	if b, _ := os.ReadFile(f.bin("v1.2.0")); string(b) != "via proxy" {
		t.Errorf("二进制 = %q", b)
	}
	f.g.offer(kernel.Mihomo, "v1.3.0", gz([]byte("z")))
	f.env.Proxy = ""
	if res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.3.0", ViaProxy: true}, f.env); res.OK || res.Step != "download" || !strings.Contains(res.Message, "UPDATE_PROXY") {
		t.Errorf("没配代理：Result = %+v", res)
	}
	f.env.Proxy = "::bad"
	if res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.3.0", ViaProxy: true}, f.env); res.OK || res.Step != "download" || !strings.Contains(res.Message, "不合法") {
		t.Errorf("代理地址不合法：Result = %+v", res)
	}
}

// tarGz 按 sing-box 发布包的结构打一个 tar.gz：文件都在 <目录名>/ 下。
func tarGz(t *testing.T, dir string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: dir + "/" + name, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	return gz(buf.Bytes())
}

func TestRunSingbox(t *testing.T) {
	tag := "v1.14.8"
	if release.DefaultPlatform().AssetName(kernel.Singbox, tag) == "" {
		t.Skip("这个平台没有 sing-box 的发布文件")
	}
	f := newFixture(t)
	f.g.offer(kernel.Singbox, tag, tarGz(t, "sing-box-1.14.8-linux-amd64", map[string]string{"LICENSE": "mit", "sing-box": "sing-box binary"}))

	res := Run(context.Background(), Request{Kernel: kernel.Singbox, Tag: tag}, f.env)
	// sing-box 的版本目录名不带 v（与安装脚本一致）
	bin := filepath.Join(f.root, "sing-box", "1.14.8", "sing-box")
	if !res.OK || res.Version != "1.14.8" || f.check[0] != bin {
		t.Fatalf("Result = %+v，校验 = %v", res, f.check)
	}
	if b, err := os.ReadFile(bin); err != nil || string(b) != "sing-box binary" || f.current() != "v1.0.0" {
		t.Errorf("sing-box 二进制 = %q（%v），mihomo 的 current = %s", b, err, f.current())
	}
	link, err := os.Readlink(filepath.Join(f.root, "sing-box", "current"))
	if err != nil || link != "1.14.8" {
		t.Errorf("sing-box 的 current = %q（%v）", link, err)
	}

	// 压缩包里没有 sing-box 时报错，不切换
	f.g.offer(kernel.Singbox, "v1.14.9", tarGz(t, "x", map[string]string{"other": "file"}))
	if res := Run(context.Background(), Request{Kernel: kernel.Singbox, Tag: "v1.14.9"}, f.env); res.OK || res.Step != "extract" || !strings.Contains(res.Message, "没有 sing-box") {
		t.Errorf("Result = %+v", res)
	}
	// tar 包坏了
	f.g.offer(kernel.Singbox, "v1.15.0", gz([]byte("not a tar")))
	if res := Run(context.Background(), Request{Kernel: kernel.Singbox, Tag: "v1.15.0"}, f.env); res.OK || res.Step != "extract" || !strings.Contains(res.Message, "读发布文件") {
		t.Errorf("Result = %+v", res)
	}
}

func TestCheckRunsKernel(t *testing.T) {
	// 默认的校验：用新版本的二进制、数据目录和配置文件
	dir := t.TempDir()
	fake := filepath.Join(dir, "mihomo-v9", "mihomo")
	if err := os.MkdirAll(filepath.Dir(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	args := filepath.Join(dir, "args")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" > \""+args+"\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := Env{DataDir: dir, KernelsDir: dir}
	if err := check(context.Background(), kernel.Mihomo, fake, env); err != nil {
		t.Fatal(err)
	}
	mihomoDir := filepath.Join(dir, "mihomo")
	if b, err := os.ReadFile(args); err != nil || string(b) != "-t -d "+mihomoDir+" -f "+filepath.Join(mihomoDir, "config.yaml")+"\n" {
		t.Errorf("mihomo 的参数 = %q（%v）", b, err)
	}
	check(context.Background(), kernel.Singbox, fake, env)
	if b, _ := os.ReadFile(args); string(b) != "check -c "+filepath.Join(dir, "singbox", "config.json")+"\n" {
		t.Errorf("sing-box 的参数 = %q", b)
	}

	// 内核报错时带回输出；跑不起来时说明原因；卡住时按超时结束
	for _, c := range []struct {
		script string
		want   string
	}{
		{"#!/bin/sh\necho '配置第 3 行有问题'\nexit 1\n", "配置第 3 行有问题"},
		{"#!/bin/sh\nsleep 30\n", "校验超时"},
	} {
		os.WriteFile(fake, []byte(c.script), 0o755)
		old := checkTimeout
		checkTimeout = 300 * time.Millisecond
		err := check(context.Background(), kernel.Mihomo, fake, env)
		checkTimeout = old
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q：err = %v，期望包含 %q", c.script, err, c.want)
		}
	}
	if err := check(context.Background(), kernel.Mihomo, filepath.Join(dir, "missing"), env); err == nil || !strings.Contains(err.Error(), "无法运行") {
		t.Errorf("err = %v", err)
	}
}

func TestReport(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reports")
	const instance = "mihomo-v1.19.35-direct"
	res := Result{OK: true, Version: "v1.19.35", FinishedAt: now.UnixMilli()}
	if _, found, err := ReadReport(dir, instance, now); err != nil || found {
		t.Fatalf("还没有报告时 found = %v（%v）", found, err)
	}
	if err := WriteReport(dir, instance, res); err != nil {
		t.Fatal(err)
	}
	// 目录自动建好，文件管理服务读得到
	if info, err := os.Stat(filepath.Join(dir, instance+".json")); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("报告文件 = %v（%v）", info, err)
	}
	got, found, err := ReadReport(dir, instance, now)
	if err != nil || !found || got != res {
		t.Errorf("ReadReport = %+v（found=%v，%v）", got, found, err)
	}
	// 上一次留下的旧报告不算数
	if _, found, _ := ReadReport(dir, instance, now.Add(time.Second)); found {
		t.Error("旧报告不该被当成本次的")
	}
	if _, found, _ := ReadReport(dir, instance, now); !found {
		t.Error("finishedAt 等于发起时间的报告应当算数")
	}
	// 覆盖写入
	if err := WriteReport(dir, instance, Result{FinishedAt: now.UnixMilli() + 1000}); err != nil {
		t.Fatal(err)
	}
	if got, found, _ := ReadReport(dir, instance, now); !found || got.FinishedAt != now.UnixMilli()+1000 {
		t.Errorf("ReadReport = %+v", got)
	}
	// 坏文件
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadReport(dir, "bad", now); err == nil || !strings.Contains(err.Error(), "看不懂") {
		t.Errorf("err = %v", err)
	}
	// 目录建不出来
	if err := WriteReport(filepath.Join(dir, instance+".json", "nested"), instance, res); err == nil {
		t.Error("期望报错")
	}
}

// brokenTransport 模拟直连不通。
type brokenTransport struct{ hits atomic.Int32 }

func (t *brokenTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.hits.Add(1)
	return nil, errors.New("connection reset")
}

func TestRunFallsBackToProxy(t *testing.T) {
	f := newFixture(t)
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			for _, x := range v {
				w.Header().Add(k, x)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	t.Cleanup(proxy.Close)
	f.env.Proxy = proxy.URL
	direct := &brokenTransport{}
	f.env.Client = &http.Client{Transport: direct}

	// 直连不通：发布信息和发布文件都自动改经内核的代理端口，报告里说明
	f.g.offer(kernel.Mihomo, "v1.3.0", gz([]byte("auto")))
	res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.3.0"}, f.env)
	if !res.OK || !strings.HasPrefix(res.Message, "直连不通，已改用代理下载") || f.current() != "v1.3.0" {
		t.Fatalf("Result = %+v，current = %s", res, f.current())
	}
	if b, _ := os.ReadFile(f.bin("v1.3.0")); string(b) != "auto" {
		t.Errorf("二进制 = %q", b)
	}
	// 直连试了两次（接口、下载），都失败后各经代理一次
	if direct.hits.Load() != 2 || proxied.Load() != 2 {
		t.Errorf("直连 %d 次、代理 %d 次，期望各 2 次", direct.hits.Load(), proxied.Load())
	}

	// GitHub 给了回应（下载返回 503）：不换路，报告里带着直连的原因
	f.g.offer(kernel.Mihomo, "v1.4.0", gz([]byte("x")))
	f.g.fail[assetKey(kernel.Mihomo, "v1.4.0")] = 503
	f.env.Client = f.g.srv.Client()
	res = Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.4.0"}, f.env)
	if res.OK || res.Step != "download" || !strings.Contains(res.Message, "直连：下载失败：GitHub 返回 HTTP 503") || strings.Contains(res.Message, "经代理") {
		t.Errorf("Result = %+v", res)
	}
	if res.OK || proxied.Load() != 2 {
		t.Errorf("GitHub 给了回应时不该换路：代理请求 %d 次", proxied.Load())
	}
}

func TestProxyClient(t *testing.T) {
	if c, err := ProxyClient("", nil); err != nil || c != nil {
		t.Errorf("空地址：(%v, %v)", c, err)
	}
	if _, err := ProxyClient("::bad", nil); err == nil {
		t.Error("不合法的地址应当报错")
	}
	c, err := ProxyClient("http://127.0.0.1:7890", func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("dialed") })
	if err != nil || c == nil {
		t.Fatalf("ProxyClient = (%v, %v)", c, err)
	}
	// 连接的是代理地址，走的是传入的拨号函数
	if _, err := c.Get("http://example.invalid/x"); err == nil || !strings.Contains(err.Error(), "dialed") {
		t.Errorf("err = %v", err)
	}
}

func TestCleanupKeepsPreviousForRollback(t *testing.T) {
	// 从很旧的版本（排在最近 3 个之外）升级：更新前的版本要留着，新版本不正常时才能回滚
	f := newFixture(t)
	for _, v := range []string{"v1.3.0", "v1.2.0", "v1.1.0"} {
		installFake(t, f.root, "mihomo", v, "bin-"+v)
	}
	os.Remove(filepath.Join(f.root, "mihomo", "current"))
	if err := os.Symlink("v0.7.0", filepath.Join(f.root, "mihomo", "current")); err != nil {
		t.Fatal(err)
	}
	res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v1.3.0"}, f.env)
	if !res.OK || f.current() != "v1.3.0" {
		t.Fatalf("Result = %+v，current = %s", res, f.current())
	}
	if res.Message != "已清理旧版本：v1.0.0、v0.9.0、v0.8.0" {
		t.Errorf("Message = %q", res.Message)
	}
	if _, err := os.Stat(f.bin("v0.7.0")); err != nil {
		t.Errorf("更新前的版本被清理了：%v", err)
	}
}
