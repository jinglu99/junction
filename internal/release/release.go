// Package release 读取内核官方的 GitHub Releases：有哪些版本、发布说明，以及本平台对应文件的下载地址和 sha256。
// 只从官方仓库取（mihomo：MetaCubeX/mihomo，sing-box：SagerNet/sing-box）；接口和下载地址的前缀可以改，给测试和镜像用。
package release

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
)

// 未登录的 GitHub 接口每个 IP 每小时只有 60 次，取回来的版本列表在内存里缓存一小时。
const (
	cacheTTL       = time.Hour
	attemptTimeout = 20 * time.Second // 单次接口请求的超时：直连卡住时最多等这么久就改走代理
)

var ErrNotFound = errors.New("GitHub 上没有这个版本")

// Platform 决定取哪个发布文件。
type Platform struct {
	OS, Arch string
	ARM      int // Arch 是 arm 时看它
}

// DefaultPlatform 是管理服务自己运行的平台，也就是它要管的内核的平台。
func DefaultPlatform() Platform {
	return Platform{OS: runtime.GOOS, Arch: runtime.GOARCH, ARM: goarm()}
}

// Asset 是本平台对应的发布文件。
type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`    // 下载地址
	Digest string `json:"digest"` // GitHub 提供的 sha256（"sha256:…"）；GitHub 没提供时为空
	Size   int64  `json:"size"`
}

type Release struct {
	Tag         string    `json:"tag"` // 如 v1.19.34
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"publishedAt"`
	Notes       string    `json:"notes"`
	Asset       *Asset    `json:"asset,omitempty"` // 这个版本没有本平台的文件时为空
}

// Source 是一个内核的官方发布源。
type Source struct {
	Kernel   kernel.Name
	APIBase  string // 如 https://api.github.com
	Download string // 如 https://github.com
	Token    string // 可选的 GitHub token，提高接口调用额度
	Platform Platform
	Client   *http.Client
	// Proxy 是经内核代理端口走的客户端（为 nil 时不换路）：GitHub 的接口在不少网络里直连不通，连不上时用它再试一次。
	Proxy  *http.Client
	Now    func() time.Time
	FetchN int // 一次取多少个版本，默认 20

	mu      sync.Mutex
	fetched bool
	at      time.Time
	all     []Release
}

func New(k kernel.Name, apiBase, download string) *Source {
	return &Source{Kernel: k, APIBase: strings.TrimRight(apiBase, "/"), Download: strings.TrimRight(download, "/")}
}

func (s *Source) repo() string {
	if s.Kernel == kernel.Singbox {
		return "SagerNet/sing-box"
	}
	return "MetaCubeX/mihomo"
}

func (s *Source) assetName(tag string) string { return s.Platform.AssetName(s.Kernel, tag) }

// AssetName 是这个平台在该内核某个版本里对应的发布文件名；这个内核没有这个平台的文件时返回空。
func (p Platform) AssetName(k kernel.Name, tag string) string {
	os, arch := p.OS, p.Arch
	if arch == "arm" {
		if p.ARM != 7 {
			return ""
		}
		arch = "armv7"
	}
	switch arch {
	case "amd64", "arm64", "armv7":
	default:
		return ""
	}
	if os != "linux" && os != "darwin" {
		return ""
	}
	if k == kernel.Singbox {
		return fmt.Sprintf("sing-box-%s-%s-%s.tar.gz", strings.TrimPrefix(tag, "v"), os, arch)
	}
	// 默认的 amd64 版本要求 AVX2，小主机的 CPU 多半不支持（决策 D32）
	if os == "linux" && arch == "amd64" {
		arch = "amd64-compatible"
	}
	return fmt.Sprintf("mihomo-%s-%s-%s.gz", os, arch, tag)
}

// List 返回最近的版本（新到旧）；prerelease 为 false 时只含稳定版。refresh 为 true 时不用缓存。
func (s *Source) List(ctx context.Context, count int, prerelease, refresh bool) ([]Release, error) {
	all, err := s.fetch(ctx, refresh)
	if err != nil {
		return nil, err
	}
	out := []Release{}
	for _, r := range all {
		if !prerelease && r.Prerelease {
			continue
		}
		out = append(out, r)
		if len(out) == count {
			break
		}
	}
	return out, nil
}

// ByTag 按标签取一个版本（更新服务用它的下载地址和 sha256）。缓存里有就不再请求 GitHub。
func (s *Source) ByTag(ctx context.Context, tag string) (Release, error) {
	all, _ := s.fetch(ctx, false)
	for _, r := range all {
		if r.Tag == tag {
			return r, nil
		}
	}
	var raw ghRelease
	if err := s.request(ctx, "/repos/"+s.repo()+"/releases/tags/"+tag, &raw); err != nil {
		return Release{}, err
	}
	return s.convert(raw), nil
}

// CachedAt 是缓存里的数据取回来的时间；还没有取过时返回零值。
func (s *Source) CachedAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at
}

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Source) fetch(ctx context.Context, refresh bool) ([]Release, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !refresh && s.fetched && s.now().Sub(s.at) < cacheTTL {
		return s.all, nil
	}
	n := s.FetchN
	if n <= 0 {
		n = 20
	}
	var raw []ghRelease
	if err := s.request(ctx, fmt.Sprintf("/repos/%s/releases?per_page=%d", s.repo(), n), &raw); err != nil {
		// 拉不到新的就继续用上次的列表（CachedAt 看得出它有多旧）；明确要求刷新时把失败报告出去
		if !refresh && s.fetched {
			return s.all, nil
		}
		return nil, err
	}
	all := make([]Release, 0, len(raw))
	for _, r := range raw {
		all = append(all, s.convert(r))
	}
	s.all, s.at, s.fetched = all, s.now(), true
	return all, nil
}

// request 调 GitHub 接口，把响应解析进 out（out 为 nil 时只看状态码）。先用直连；连不上（直连被挡、超时）时
// 经内核的代理端口再试一次。GitHub 一旦给了回应（哪怕是被限流）就不再换路。
func (s *Source) request(ctx context.Context, path string, out any) error {
	reached, err := s.attempt(ctx, path, cmp.Or(s.Client, http.DefaultClient), out)
	if reached || err == nil || s.Proxy == nil {
		if err != nil && !reached {
			return fmt.Errorf("连不上 GitHub（%s）：%w；可以稍后再试，或检查服务器能不能访问 GitHub", s.APIBase, err)
		}
		return err
	}
	reached, perr := s.attempt(ctx, path, s.Proxy, out)
	if reached || perr == nil {
		return perr
	}
	return fmt.Errorf("连不上 GitHub（%s）：直连不通（%v），经内核的代理端口也不通（%v）；请稍后再试", s.APIBase, err, perr)
}

// attempt 发一次请求：reached 表示 GitHub 给了回应（之后出错就是 GitHub 那边的原因，换路也没用）。
func (s *Source) attempt(ctx context.Context, path string, client *http.Client, out any) (reached bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.APIBase+path, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "junction")
	if s.Token != "" {
		req.Header.Set("Authorization", "Bearer "+s.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0":
		return true, errors.New("GitHub 接口的调用次数已用完（未登录时每个 IP 每小时 60 次）：请稍后再试，或给管理服务配置 GITHUB_TOKEN")
	case resp.StatusCode == http.StatusNotFound:
		return true, ErrNotFound
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return true, fmt.Errorf("GitHub 拒绝了请求（HTTP %d）：请检查 GITHUB_TOKEN 是否有效", resp.StatusCode)
	case resp.StatusCode >= 300:
		return true, fmt.Errorf("GitHub 接口返回 HTTP %d", resp.StatusCode)
	}
	if out == nil {
		return true, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return true, fmt.Errorf("读取 GitHub 的响应：%w", err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return true, fmt.Errorf("看不懂 GitHub 的响应：%w", err)
	}
	return true, nil
}

// ghRelease 和 ghAsset 是 GitHub 接口里用到的字段。
type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Body        string    `json:"body"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // GitHub 新近才提供，老的接口版本或个别文件可能没有
}

// convert 挑出本平台的文件。下载地址按下载前缀拼出来，不用接口里带的那个（它指向 GitHub 自己的域名）。
func (s *Source) convert(r ghRelease) Release {
	rel := Release{Tag: r.TagName, Prerelease: r.Prerelease, PublishedAt: r.PublishedAt, Notes: r.Body}
	if want := s.assetName(r.TagName); want != "" {
		for _, a := range r.Assets {
			if a.Name == want {
				rel.Asset = &Asset{Name: a.Name, URL: fmt.Sprintf("%s/%s/releases/download/%s/%s", s.Download, s.repo(), r.TagName, a.Name),
					Digest: a.Digest, Size: a.Size}
			}
		}
	}
	return rel
}
