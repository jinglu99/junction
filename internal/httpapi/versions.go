package httpapi

import (
	"cmp"
	"errors"
	"io/fs"
	"net/http"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/release"
)

const listVersions = 15

// versionItem 是一个可用版本，带上它相对本机的状态。
type versionItem struct {
	release.Release
	Installed   bool   `json:"installed"`
	Newer       bool   `json:"newer"`       // 比正在运行的版本（没在运行时看 current 指向的）新
	Installable bool   `json:"installable"` // 能不能装到这台机器上
	Reason      string `json:"reason,omitempty"`
}

type versionsResp struct {
	Kernel    string         `json:"kernel"`
	Running   string         `json:"running"`             // 内核报上来的版本；内核没响应时为空
	Current   string         `json:"current"`             // current 链接指向的版本（下次启动用的）
	Installed []kernels.Info `json:"installed"`           // 新的在前
	Available []versionItem  `json:"available"`           // 官方发布的新到旧
	CheckedAt int64          `json:"checkedAt,omitempty"` // 发布信息是什么时候取回来的（毫秒时间戳）
	Error     string         `json:"error,omitempty"`     // 取不到可用版本或读不到安装目录时的原因
}

// kernelVersions 列出一个内核的可用版本和本机已安装的版本。取不到 GitHub 上的发布信息时，已安装的部分照常返回。
// 参数：kernel（默认是当前内核）、prerelease=1（含预发布版）、refresh=1（不用缓存，重新向 GitHub 取）。
func (s *Server) kernelVersions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	k := s.Applier.Kernel.Name()
	if v := q.Get("kernel"); v != "" {
		if k = kernel.Name(v); k != kernel.Mihomo && k != kernel.Singbox {
			writeError(w, http.StatusBadRequest, "bad_request", "kernel 只能是 mihomo 或 singbox", nil)
			return
		}
	}
	resp := versionsResp{Kernel: string(k), Installed: []kernels.Info{}, Available: []versionItem{}}
	if s.Watchdog != nil && k == s.Applier.Kernel.Name() {
		resp.Running = s.Watchdog.State().Version
	}
	if installed, err := s.Kernels.List(k); err == nil {
		resp.Installed, resp.Current = installed, s.Kernels.Current(k)
	} else if !errors.Is(err, fs.ErrNotExist) {
		resp.Error = "读不到已安装的内核目录 " + s.Kernels.Root + "：" + err.Error() + "（检查 KERNELS_DIR 设置）"
	}

	if s.Releases == nil {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	src := s.Releases(k)
	list, err := src.List(r.Context(), listVersions, q.Get("prerelease") == "1", q.Get("refresh") == "1")
	if err != nil {
		if resp.Error != "" {
			resp.Error += "；"
		}
		resp.Error += "取不到可用版本：" + err.Error()
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp.CheckedAt = src.CachedAt().UnixMilli()
	base := cmp.Or(resp.Running, resp.Current)
	for _, rel := range list {
		it := versionItem{Release: rel, Installed: s.Kernels.Installed(k, rel.Tag)}
		it.Newer = base != "" && kernels.Compare(rel.Tag, base) < 0
		switch {
		case it.Installed:
			it.Installable = true
		case rel.Asset == nil:
			it.Reason = "官方没有发布这个平台的文件"
		case rel.Asset.Digest == "":
			it.Reason = "GitHub 没有提供这个文件的 sha256，无法校验"
		default:
			it.Installable = true
		}
		resp.Available = append(resp.Available, it)
	}
	writeJSON(w, http.StatusOK, resp)
}
