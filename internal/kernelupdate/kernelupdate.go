// Package kernelupdate 安装一个内核版本并切换到它：从内核的官方 GitHub Releases 下载、校验 sha256、
// 解压到版本目录、用新版本校验当前配置、切换 current 链接。由 root 的更新服务调用
// （native：junction-kernel-update@.service），管理服务只负责发起和读取报告。任何一步失败都不碰 current。
package kernelupdate

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/release"
)

// 下面几个是变量，只是为了测试能调小。
var (
	keepVersions       = 3                // 连同 current 在内最多保留的版本数
	checkTimeout       = 90 * time.Second // 用新版本校验配置的超时
	maxArchive   int64 = 300 << 20        // 下载的发布文件的大小上限，超过就不像是内核
	maxBinary    int64 = 300 << 20        // 解压出来的内核的大小上限
)

// ErrInstance 表示更新服务的参数不合法。
var ErrInstance = errors.New("参数应为“内核-版本[-direct|proxy]”，如 mihomo-v1.19.35 或 mihomo-v1.19.35-proxy")

// Request 是一次更新：把哪个内核装到哪个版本。
type Request struct {
	Kernel   kernel.Name
	Tag      string // 发布标签，如 v1.19.34
	ViaProxy bool   // 经内核的代理端口下载（GitHub 直连不通时）
}

// Env 是更新服务运行需要的环境，都来自环境变量或默认值。
type Env struct {
	DataDir      string // 内核数据目录的上一级：<DataDir>/mihomo/config.yaml 是当前运行的配置
	KernelsDir   string // 内核安装目录
	APIBase      string // GitHub 接口前缀
	DownloadBase string // 发布文件下载前缀
	Token        string // 可选的 GitHub token
	Proxy        string // ViaProxy 时用的 HTTP 代理地址
	Client       *http.Client
	Now          func() time.Time
	// Check 用指定的内核二进制校验当前配置；为 nil 时执行 mihomo -t / sing-box check。
	Check func(ctx context.Context, k kernel.Name, bin string) error
}

// Result 是一次更新的结果，写进报告文件给管理服务读。
type Result struct {
	OK         bool   `json:"ok"`
	Step       string `json:"step,omitempty"` // 出错的步骤
	Message    string `json:"message,omitempty"`
	Version    string `json:"version"` // current 指向的版本目录名
	FinishedAt int64  `json:"finishedAt"`
}

// Parse 解析更新服务的参数：<内核>-<版本>[-direct|proxy]。只接受这一种形式，别的一律拒绝。
func Parse(instance string) (Request, error) {
	req := Request{}
	rest := instance
	switch {
	case strings.HasSuffix(rest, "-proxy"):
		req.ViaProxy, rest = true, strings.TrimSuffix(rest, "-proxy")
	case strings.HasSuffix(rest, "-direct"):
		rest = strings.TrimSuffix(rest, "-direct")
	}
	name, tag, ok := strings.Cut(rest, "-")
	if !ok || (kernel.Name(name) != kernel.Mihomo && kernel.Name(name) != kernel.Singbox) || !kernels.ValidVersion(tag) {
		return Request{}, ErrInstance
	}
	req.Kernel, req.Tag = kernel.Name(name), tag
	return req, nil
}

// stepError 带着出错的步骤。
type stepError struct {
	step string
	err  error
}

func (e *stepError) Error() string { return e.err.Error() }
func (e *stepError) Unwrap() error { return e.err }

func fail(at string, err error) error { return &stepError{at, err} }

// Run 执行一次更新。这个版本已经安装过（例如回滚）时跳过下载，只校验和切换。
func Run(ctx context.Context, req Request, env Env) Result {
	now := time.Now()
	if env.Now != nil {
		now = env.Now()
	}
	res := Result{Version: kernels.DirVersion(req.Kernel, req.Tag), FinishedAt: now.UnixMilli()}
	done := func(err error) Result {
		if err != nil {
			res.OK, res.Message = false, err.Error()
			res.Step = "request"
			var se *stepError
			if errors.As(err, &se) {
				res.Step = se.step
			}
		} else {
			res.OK = true
		}
		return res
	}
	if !filepath.IsAbs(env.DataDir) || !filepath.IsAbs(env.KernelsDir) {
		return done(errors.New("DATA_DIR 和 KERNELS_DIR 必须是绝对路径"))
	}

	dir := kernels.Dir{Root: env.KernelsDir}
	bin, err := dir.Path(req.Kernel, res.Version)
	if err != nil {
		return done(err)
	}
	installed := dir.Installed(req.Kernel, req.Tag)
	if !installed {
		route, err := install(ctx, req, env, bin)
		if err != nil {
			return done(err)
		}
		if route == routeProxy && !req.ViaProxy {
			res.Message = "直连不通，已改用代理下载"
		}
	}
	if err := check(ctx, req.Kernel, bin, env); err != nil {
		if !installed {
			// 刚装上的版本校验不过：删掉，不留半成品
			os.RemoveAll(filepath.Dir(bin))
		}
		return done(fail("check", fmt.Errorf("新版本校验当前配置不通过：%w", err)))
	}
	previous := dir.Current(req.Kernel)
	if err := switchCurrent(dir, req.Kernel, res.Version); err != nil {
		return done(fail("switch", err))
	}
	if removed := cleanup(dir, req.Kernel, res.Version, previous); len(removed) > 0 {
		if res.Message != "" {
			res.Message += "；"
		}
		res.Message += "已清理旧版本：" + strings.Join(removed, "、")
	}
	return done(nil)
}

// 下载走的路：直连，或经内核的代理端口。
const (
	routeDirect = "直连"
	routeProxy  = "经代理"
)

// install 下载、校验并解压到版本目录，返回下载走的是哪条路。
func install(ctx context.Context, req Request, env Env, bin string) (string, error) {
	src := release.New(req.Kernel, env.APIBase, env.DownloadBase)
	src.Token, src.Platform, src.Client = env.Token, release.DefaultPlatform(), env.Client
	// GitHub 的接口和发布文件一样，直连不通时经内核的代理端口再试
	src.Proxy, _ = ProxyClient(env.Proxy, nil)
	rel, err := src.ByTag(ctx, req.Tag)
	if err != nil {
		return "", fail("release", err)
	}
	switch {
	case rel.Asset == nil:
		return "", fail("release", errors.New("官方没有发布这个平台的文件"))
	case rel.Asset.Digest == "":
		return "", fail("release", errors.New("GitHub 没有提供这个文件的 sha256，无法校验"))
	}
	want := strings.ToLower(strings.TrimPrefix(rel.Asset.Digest, "sha256:"))

	kernelDir := filepath.Dir(filepath.Dir(bin))
	if err := os.MkdirAll(kernelDir, 0o755); err != nil {
		return "", fail("install", err)
	}
	tmp, err := os.MkdirTemp(kernelDir, ".install-")
	if err != nil {
		return "", fail("install", err)
	}
	defer os.RemoveAll(tmp)

	archive := filepath.Join(tmp, "download")
	route, err := download(ctx, env, rel.Asset.URL, req.ViaProxy, archive, want)
	if err != nil {
		return "", fail("download", err)
	}
	out := filepath.Join(tmp, kernels.Binary(req.Kernel))
	if err := extract(req.Kernel, archive, out); err != nil {
		return "", fail("extract", err)
	}
	os.Remove(archive)
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", fail("install", err)
	}

	// 之前失败的安装可能留下半截版本目录：是普通目录就删掉重来，是符号链接或其他东西就不碰
	versionDir := filepath.Dir(bin)
	if info, err := os.Lstat(versionDir); err == nil {
		if !info.IsDir() {
			return "", fail("install", fmt.Errorf("版本目录 %s 不是普通目录", versionDir))
		}
		if err := os.RemoveAll(versionDir); err != nil {
			return "", fail("install", err)
		}
	}
	if err := os.Rename(tmp, versionDir); err != nil {
		return "", fail("install", err)
	}
	if err := syncDir(kernelDir); err != nil {
		return "", fail("install", err)
	}
	return route, nil
}

// ProxyClient 给出经代理地址发请求的客户端；代理地址为空时返回 nil，不合法时返回错误。
// dial 是连接代理地址用的拨号函数（管理服务要绕开 TUN），为 nil 时用默认的。
func ProxyClient(proxy string, dial func(ctx context.Context, network, addr string) (net.Conn, error)) (*http.Client, error) {
	if proxy == "" {
		return nil, nil
	}
	u, err := url.Parse(proxy)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("代理地址不合法：%q", proxy)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(u)}
	if dial != nil {
		transport.DialContext = dial
	} else {
		transport.DialContext = (&net.Dialer{Timeout: 30 * time.Second}).DialContext
	}
	return &http.Client{Transport: transport}, nil
}

// download 下载发布文件并校验 sha256，返回走的是哪条路：默认先直连，连不上（被挡、超时）再经内核的代理端口；
// viaProxy 为 true 时只走代理。GitHub 一旦给了回应就不换路。校验不一致时不留下任何东西。
func download(ctx context.Context, env Env, rawURL string, viaProxy bool, dst, wantSum string) (string, error) {
	proxied, err := ProxyClient(env.Proxy, nil)
	if err != nil {
		return "", fmt.Errorf("更新用的%v", err)
	}
	type route struct {
		name   string
		client *http.Client
	}
	var routes []route
	if viaProxy {
		if proxied == nil {
			return "", errors.New("没有配置更新用的代理地址（UPDATE_PROXY）")
		}
		routes = append(routes, route{routeProxy, proxied})
	} else {
		routes = append(routes, route{routeDirect, cmp.Or(env.Client, http.DefaultClient)})
		if proxied != nil {
			routes = append(routes, route{routeProxy, proxied})
		}
	}
	var errs []error
	for i, r := range routes {
		reached, err := fetch(ctx, r.client, rawURL, dst, wantSum)
		if err == nil {
			return r.name, nil
		}
		errs = append(errs, fmt.Errorf("%s：%w", r.name, err))
		if reached || i == len(routes)-1 {
			break
		}
	}
	return "", errors.Join(errs...)
}

// fetch 发一次下载请求，边下边算 sha256；reached 表示 GitHub 给了回应。
func fetch(ctx context.Context, client *http.Client, rawURL, dst, wantSum string) (reached bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "junction")
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return true, fmt.Errorf("下载失败：GitHub 返回 HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return true, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArchive+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		os.Remove(dst)
		return true, fmt.Errorf("下载失败：%w", err)
	case n > maxArchive:
		os.Remove(dst)
		return true, fmt.Errorf("发布文件超过 %d MB，不像是内核", maxArchive>>20)
	case hex.EncodeToString(h.Sum(nil)) != wantSum:
		os.Remove(dst)
		return true, fmt.Errorf("sha256 不一致：期望 %s，实际 %s", wantSum, hex.EncodeToString(h.Sum(nil)))
	}
	return true, nil
}

// extract 从发布文件里取出内核二进制：mihomo 是单个 gzip 文件，sing-box 是 tar.gz（取里面的 sing-box）。
func extract(k kernel.Name, archive, dst string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("发布文件不是 gzip 压缩包")
	}
	defer zr.Close()
	var src io.Reader = zr
	if k == kernel.Singbox {
		found := false
		tr := tar.NewReader(zr)
		for !found {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("读发布文件：%w", err)
			}
			if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == kernels.Binary(k) {
				src, found = tr, true
			}
		}
		if !found {
			return fmt.Errorf("发布文件里没有 %s", kernels.Binary(k))
		}
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(src, maxBinary+1))
	if err := out.Sync(); copyErr == nil {
		copyErr = err
	}
	if err := out.Close(); copyErr == nil {
		copyErr = err
	}
	switch {
	case copyErr != nil:
		return fmt.Errorf("解压失败：%w", copyErr)
	case n > maxBinary:
		return fmt.Errorf("解压出来的文件超过 %d MB，不像是内核", maxBinary>>20)
	}
	return nil
}

func check(ctx context.Context, k kernel.Name, bin string, env Env) error {
	if env.Check != nil {
		return env.Check(ctx, k, bin)
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if k == kernel.Singbox {
		cmd = exec.CommandContext(ctx, bin, "check", "-c", filepath.Join(env.DataDir, "singbox", "config.json"))
	} else {
		cmd = exec.CommandContext(ctx, bin, "-t", "-d", filepath.Join(env.DataDir, "mihomo"), "-f", filepath.Join(env.DataDir, "mihomo", "config.yaml"))
	}
	// 超时后被杀掉的进程如果还留着占着输出管道的子进程，等一小会儿就放手
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("校验超时（%s）：可能正在下载 geo 数据库，请检查网络", checkTimeout)
	}
	if text := strings.TrimSpace(string(out)); text != "" {
		return errors.New(text)
	}
	return fmt.Errorf("内核的校验程序无法运行：%v", err)
}

// switchCurrent 原子地把 current 链接换到 target：先建一个临时链接，再改名覆盖。
func switchCurrent(dir kernels.Dir, k kernel.Name, target string) error {
	link := filepath.Join(dir.Root, kernels.DirName(k), "current")
	tmp := fmt.Sprintf("%s.%d", link, os.Getpid())
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(link))
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// cleanup 按版本从新到旧保留最近几个，删掉更早的；返回删掉的版本。
// current 指向的一定保留；previous 是这次更新之前 current 指向的版本，也要保留——新版本不正常时要靠它回滚，
// 从很旧的版本升级时它可能已经排在最近几个之外。
func cleanup(dir kernels.Dir, k kernel.Name, current, previous string) []string {
	list, err := dir.List(k)
	if err != nil {
		return nil
	}
	keep := map[string]bool{current: true, previous: true}
	for i, v := range list {
		if i < keepVersions {
			keep[v.Version] = true
		}
	}
	var removed []string
	for _, v := range list {
		if !keep[v.Version] {
			if p, err := dir.Path(k, v.Version); err == nil {
				if os.RemoveAll(filepath.Dir(p)) == nil {
					removed = append(removed, v.Version)
				}
			}
		}
	}
	return removed
}

// WriteReport 把结果写到 <dir>/<实例>.json（先写临时文件再改名），给管理服务读。
func WriteReport(reportDir, instance string, res Result) error {
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(res)
	if err != nil {
		return err
	}
	path := filepath.Join(reportDir, instance+".json")
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadReport 读一个实例的报告。finished 早于 since 的算上一次留下的旧报告，这时 found 为 false。
func ReadReport(reportDir, instance string, since time.Time) (res Result, found bool, err error) {
	b, err := os.ReadFile(filepath.Join(reportDir, instance+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, err
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return Result{}, false, fmt.Errorf("看不懂更新服务的报告：%w", err)
	}
	return res, res.FinishedAt >= since.UnixMilli(), nil
}
