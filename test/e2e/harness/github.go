package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/release"
)

// 内核安装目录和假的 GitHub。内核在线更新的用例靠它们：管理服务的 KERNELS_DIR 指向安装目录，
// RELEASE_API_BASE / RELEASE_DOWNLOAD_BASE 指向假服务器（<假服务器>/github），不访问真的 GitHub。

var versionRe = regexp.MustCompile(`v[0-9]+\.[0-9]+\.[0-9]+`)

// prepareKernels 布置内核安装目录：<KernelsDir>/mihomo/<版本>/mihomo 是真实内核的一份拷贝，
// current 链接指向它（与安装脚本的布局一致）。之后内核和管理服务的校验都经 current 启动，在线更新切换的就是它。
func (e *Env) prepareKernels(bin string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-v").CombinedOutput()
	if err != nil {
		return fmt.Errorf("运行 %s -v 失败：%w：%s", bin, err, out)
	}
	e.KernelVersion = versionRe.FindString(string(out))
	if e.KernelVersion == "" {
		return fmt.Errorf("从 %q 里认不出内核版本", out)
	}
	dst := filepath.Join(e.KernelsDir, "mihomo", e.KernelVersion, "mihomo")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := copyFile(bin, dst); err != nil {
		return err
	}
	return os.Symlink(e.KernelVersion, filepath.Join(e.KernelsDir, "mihomo", "current"))
}

// CurrentMihomo 是经 current 链接启动内核的路径。
func (e *Env) CurrentMihomo() string {
	return filepath.Join(e.KernelsDir, "mihomo", "current", "mihomo")
}

// CurrentVersion 是 current 链接此刻指向的版本目录名。
func (e *Env) CurrentVersion() string {
	target, err := os.Readlink(filepath.Join(e.KernelsDir, "mihomo", "current"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst + ".tmp")
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(dst+".tmp", dst)
}

// ghRelease 和 ghAsset 是 GitHub 接口里管理服务会读的字段。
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
	Digest string `json:"digest"`
}

// ReleaseAPI 是管理服务访问假 GitHub 的接口前缀。
func (e *Env) ReleaseAPI() string { return "http://" + e.FakeAddr + "/github" }

// handleGitHub 是假的 GitHub 接口：GET /github/repos/<owner>/<repo>/releases。
func (e *Env) handleGitHub(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 5 || parts[0] != "github" || parts[1] != "repos" || parts[4] != "releases" {
		http.NotFound(w, r)
		return
	}
	list := []ghRelease{}
	if parts[2]+"/"+parts[3] == "MetaCubeX/mihomo" {
		list = e.mihomoReleases()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(list)
}

// mihomoReleases 是假的 mihomo 发布列表（新到旧）。当前安装的版本、比它新的稳定版、一个预发布版、
// 一个没有本平台文件的版本；每个版本都有本平台的文件名和 sha256，供下载用例核对。
func (e *Env) mihomoReleases() []ghRelease {
	plat := release.DefaultPlatform()
	one := func(tag string, prerelease bool, published time.Time, notes string, withAsset bool) ghRelease {
		r := ghRelease{TagName: tag, Prerelease: prerelease, PublishedAt: published, Body: notes, Assets: []ghAsset{}}
		if withAsset {
			if name := plat.AssetName(kernel.Mihomo, tag); name != "" {
				r.Assets = append(r.Assets, ghAsset{Name: name, Size: int64(len(tag)), Digest: "sha256:" + e.assetDigest(tag)})
			}
		}
		return r
	}
	return []ghRelease{
		one(NewerVersion, false, time.Date(2026, 11, 28, 7, 0, 0, 0, time.UTC), "## 假的新版本\n\n- 修复了一些问题", true),
		one(e.KernelVersion, false, time.Date(2026, 11, 11, 7, 0, 0, 0, time.UTC), "当前安装的版本", true),
		one(AlphaVersion, true, time.Date(2026, 11, 27, 7, 0, 0, 0, time.UTC), "预发布版", true),
		one(OlderVersion, false, time.Date(2026, 10, 21, 16, 56, 0, 0, time.UTC), "上一个版本", true),
		one(NoAssetVersion, false, time.Date(2026, 9, 30, 17, 9, 0, 0, time.UTC), "官方没有发布这个平台的文件", false),
	}
}

// assetDigest 是假的发布文件 v1.19.xx 对应内容的 sha256（十六进制，不带前缀）。
func (e *Env) assetDigest(tag string) string {
	sum := sha256.Sum256([]byte("junction-e2e-kernel-asset:" + tag))
	return hex.EncodeToString(sum[:])
}

// 假的发布列表里的版本号：NewerVersion 比真实内核（v1.19.x）新，OlderVersion 比它旧。
const (
	NewerVersion   = "v1.19.99"
	AlphaVersion   = "v1.19.99-alpha.1"
	OlderVersion   = "v1.19.1"
	NoAssetVersion = "v1.19.0"
)
