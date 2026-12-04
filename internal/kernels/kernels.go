// Package kernels 管理已安装的内核版本。目录布局：<根>/<内核目录>/<版本>/ 里放二进制，
// <根>/<内核目录>/current 是指向当前版本目录的相对符号链接（kernel-run 经它启动内核）。
// native 模式下这个目录属于 root，管理服务只读；安装和切换由 root 的更新服务完成。
package kernels

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
)

const maxVersionLen = 64

type Dir struct {
	Root string
}

// Info 是一个已安装的版本。
type Info struct {
	Version string    `json:"version"`
	Current bool      `json:"current"` // current 链接指向它
	Size    int64     `json:"size"`    // 二进制的大小
	ModTime time.Time `json:"modTime"`
}

// DirName 是内核在安装目录下的目录名（与安装脚本、发行包一致）。
func DirName(k kernel.Name) string {
	if k == kernel.Singbox {
		return "sing-box"
	}
	return "mihomo"
}

// Binary 是内核可执行文件的名字。
func Binary(k kernel.Name) string { return DirName(k) }

// ValidVersion 判断能不能当版本目录名：只接受字母、数字、点、横线、下划线，且不能和 current 链接重名。
func ValidVersion(v string) bool {
	if v == "" || len(v) > maxVersionLen || v == "current" {
		return false
	}
	for _, c := range v {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return v[0] != '.' && v[0] != '-'
}

// List 返回已安装的版本，新的在前。目录不存在时返回 ErrNotExist。
func (d Dir) List(k kernel.Name) ([]Info, error) {
	dir := filepath.Join(d.Root, DirName(k))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	current := d.Current(k)
	out := []Info{}
	for _, e := range entries {
		// 版本目录必须是真的目录：不接受符号链接，免得读写到安装目录以外的地方
		if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 || !ValidVersion(e.Name()) {
			continue
		}
		bin := filepath.Join(dir, e.Name(), Binary(k))
		info, err := os.Stat(bin)
		if err != nil {
			continue
		}
		out = append(out, Info{Version: e.Name(), Current: e.Name() == current, Size: info.Size(), ModTime: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return Compare(out[i].Version, out[j].Version) < 0 })
	return out, nil
}

// Current 是 current 链接指向的版本（下次启动内核时用的那个）；没有链接时返回空。
func (d Dir) Current(k kernel.Name) string {
	target, err := os.Readlink(filepath.Join(d.Root, DirName(k), "current"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// Path 是某个版本里二进制的路径；版本名不合法时返回错误。
func (d Dir) Path(k kernel.Name, version string) (string, error) {
	dir, err := d.versionDir(k, version)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, Binary(k)), nil
}

// ErrNotFound 表示这个版本没有安装。
var ErrNotFound = errors.New("这个版本没有安装")

// DirVersion 是一个发布标签对应的版本目录名：mihomo 与标签相同（v1.19.34），sing-box 去掉开头的 v（1.14.7），与安装脚本一致。
func DirVersion(k kernel.Name, tag string) string {
	if k == kernel.Singbox {
		return strings.TrimPrefix(tag, "v")
	}
	return tag
}

// Installed 判断某个版本装没装（传发布标签）：版本目录是真的目录（不是符号链接），里面有二进制。
func (d Dir) Installed(k kernel.Name, tag string) bool {
	dir, err := d.versionDir(k, DirVersion(k, tag))
	if err != nil {
		return false
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, Binary(k)))
	return err == nil
}

func (d Dir) versionDir(k kernel.Name, version string) (string, error) {
	if !ValidVersion(version) {
		return "", fmt.Errorf("版本号不合法：%q", version)
	}
	return filepath.Join(d.Root, DirName(k), version), nil
}

// Compare 比较两个版本号：a 比 b 新返回 -1，相同返回 0，旧返回 1。忽略开头的 v；
// 主版本、次版本、修订号按数字比，带预发布后缀的比不带的旧，预发布后缀之间按语义化版本的规则比。
func Compare(a, b string) int {
	a, b = strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v")
	an, ap, _ := strings.Cut(a, "-")
	bn, bp, _ := strings.Cut(b, "-")
	if c := compareNumbers(an, bn); c != 0 {
		return c
	}
	switch {
	case ap == bp:
		return 0
	case ap == "":
		return -1
	case bp == "":
		return 1
	}
	return -comparePre(ap, bp)
}

// comparePre 比较预发布后缀（如 alpha.1 与 beta.2）：逐段比，纯数字的段按数值比且小于带字母的段。
func comparePre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, xerr := strconv.Atoi(as[i])
		y, yerr := strconv.Atoi(bs[i])
		var c int
		switch {
		case xerr == nil && yerr == nil && x != y:
			if x > y {
				c = 1
			} else {
				c = -1
			}
		case xerr == nil && yerr != nil:
			c = -1
		case xerr != nil && yerr == nil:
			c = 1
		default:
			c = strings.Compare(as[i], bs[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

// compareNumbers 逐段比较点分数字；段数少的按补 0 算（1.19 等于 1.19.0）。
func compareNumbers(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			if x > y {
				return -1
			}
			return 1
		}
	}
	return 0
}
