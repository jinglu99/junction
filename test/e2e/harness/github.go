package harness

import (
	"bytes"
	"compress/gzip"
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
	if err := os.Symlink(e.KernelVersion, filepath.Join(e.KernelsDir, "mihomo", "current")); err != nil {
		return err
	}
	return e.prepareAssets(bin)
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

// mihomoReleases 是假的 mihomo 发布列表（新到旧），每个版本对应一个在线更新的场景：
// 比真实内核“新”的 v1.19.99（其实是包着真实内核的脚本，起来后报的还是真实内核的版本号 → 健康检查不过、自动切回）、
// 当前安装的版本、一个预发布版（用它校验配置必然失败）、真实的上一个版本（能正常更新过去）、
// 发布文件被篡改的版本（sha256 对不上）、没有本平台文件的版本。
func (e *Env) mihomoReleases() []ghRelease {
	plat := release.DefaultPlatform()
	one := func(tag string, prerelease bool, published time.Time, notes string) ghRelease {
		r := ghRelease{TagName: tag, Prerelease: prerelease, PublishedAt: published, Body: notes, Assets: []ghAsset{}}
		a, ok := e.assets[tag]
		if name := plat.AssetName(kernel.Mihomo, tag); ok && name != "" {
			r.Assets = append(r.Assets, ghAsset{Name: name, Size: int64(len(a.data)), Digest: "sha256:" + a.digest})
		}
		return r
	}
	return []ghRelease{
		one(NewerVersion, false, time.Date(2026, 11, 28, 7, 0, 0, 0, time.UTC), "## 假的新版本\n\n- 修复了一些问题"),
		one(e.KernelVersion, false, time.Date(2026, 11, 11, 7, 0, 0, 0, time.UTC), "当前安装的版本"),
		one(AlphaVersion, true, time.Date(2026, 11, 27, 7, 0, 0, 0, time.UTC), "预发布版"),
		one(e.PreviousVersion, false, time.Date(2026, 10, 21, 16, 56, 0, 0, time.UTC), "上一个版本"),
		one(TamperedVersion, false, time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC), "发布文件被篡改过"),
		one(NoAssetVersion, false, time.Date(2026, 9, 30, 17, 9, 0, 0, time.UTC), "官方没有发布这个平台的文件"),
	}
}

// 假的发布列表里的版本号：NewerVersion 比真实内核（v1.19.x）新，其余比它旧。
const (
	NewerVersion    = "v1.19.99"
	AlphaVersion    = "v1.19.99-alpha.1"
	TamperedVersion = "v1.19.1"
	NoAssetVersion  = "v1.19.0"
)

// fakeAsset 是假 GitHub 上的一个发布文件和发布信息里给的 sha256。
type fakeAsset struct {
	data   []byte
	digest string
}

// prepareAssets 准备假 GitHub 上的发布文件。上一个版本是真的发布文件（由 scripts/fetch-kernels.sh 下载到真实内核旁边），
// 其余是包成 gzip 的脚本。
func (e *Env) prepareAssets(bin string) error {
	bin, err := filepath.Abs(bin)
	if err != nil {
		return err
	}
	prevGz := os.Getenv("MIHOMO_PREVIOUS_GZ")
	if prevGz == "" {
		prevGz = filepath.Join(filepath.Dir(bin), "mihomo-previous.gz")
	}
	prev, err := os.ReadFile(prevGz)
	if err != nil {
		return fmt.Errorf("缺少上一个版本的 mihomo 发布文件（%w）：请用 make e2e 运行，或重新运行 scripts/fetch-kernels.sh", err)
	}
	if e.PreviousVersion, err = gzVersion(prev, filepath.Join(e.Dir, "previous-mihomo")); err != nil {
		return err
	}
	e.assets = map[string]fakeAsset{e.PreviousVersion: {prev, sha(prev)}}
	scripts := map[string]string{
		// 校验配置能过、也能正常代理，但内核报的版本号是真实内核的
		NewerVersion: "#!/bin/sh\nexec '" + bin + "' \"$@\"\n",
		AlphaVersion: "#!/bin/sh\necho 'level=fatal msg=\"Parse config error: 这个假内核不认识当前的配置\"' >&2\nexit 1\n",
	}
	for tag, script := range scripts {
		data, err := gzBytes([]byte(script))
		if err != nil {
			return err
		}
		e.assets[tag] = fakeAsset{data, sha(data)}
	}
	tampered, err := gzBytes([]byte("#!/bin/sh\necho 被篡改的内核\n"))
	if err != nil {
		return err
	}
	e.assets[TamperedVersion] = fakeAsset{tampered, sha([]byte("官方发布的原文件"))}
	e.assets[e.KernelVersion] = fakeAsset{[]byte("不会被下载：这个版本已经装好了"), sha([]byte("不会被下载：这个版本已经装好了"))}
	return nil
}

// handleDownload 提供发布文件：GET /MetaCubeX/mihomo/releases/download/<版本>/<文件名>。
func (e *Env) handleDownload(w http.ResponseWriter, r *http.Request) {
	tag, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/MetaCubeX/mihomo/releases/download/"), "/")
	a, ok := e.assets[tag]
	if !ok || name != release.DefaultPlatform().AssetName(kernel.Mihomo, tag) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(a.data)
}

// ResetKernels 把内核安装目录恢复成开始时的样子：只装着真实内核的版本，current 指向它；清掉更新服务的报告。
// 返回 current 原来是不是指向别的版本（这时运行中的内核要用回真实内核重启）。
func (e *Env) ResetKernels() (bool, error) {
	dir := filepath.Join(e.KernelsDir, "mihomo")
	changed := e.CurrentVersion() != e.KernelVersion
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, en := range entries {
		if en.Name() != e.KernelVersion && en.Name() != "current" {
			if err := os.RemoveAll(filepath.Join(dir, en.Name())); err != nil {
				return false, err
			}
		}
	}
	if changed {
		os.Remove(filepath.Join(dir, "current"))
		if err := os.Symlink(e.KernelVersion, filepath.Join(dir, "current")); err != nil {
			return false, err
		}
	}
	return changed, os.RemoveAll(e.ReportDir())
}

// ReportDir 是更新服务写报告的目录（管理服务的 UPDATE_REPORT_DIR）。
func (e *Env) ReportDir() string { return filepath.Join(e.Dir, "update") }

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func gzBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// gzVersion 解压一个 mihomo 发布文件到 dst，运行 -v 读出版本号。
func gzVersion(gz []byte, dst string) (string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return "", fmt.Errorf("上一个版本的发布文件不是 gzip：%w", err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, dst, "-v").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("运行上一个版本的 mihomo -v 失败：%w：%s", err, out)
	}
	v := versionRe.FindString(string(out))
	if v == "" {
		return "", fmt.Errorf("从 %q 里认不出上一个版本的版本号", out)
	}
	return v, nil
}
