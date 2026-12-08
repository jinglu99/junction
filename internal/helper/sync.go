package helper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jinglu99/junction/internal/atomicfile"
)

const maxSyncFile = 64 << 20

// syncDirs 是内核运行目录里由管理服务提供的子目录（订阅与规则集缓存，预检时写好，D7 的 write-cache）。
var syncDirs = []string{filepath.Join("providers", "proxy"), filepath.Join("providers", "rule")}

// Sync 把管理服务（普通用户）的内核目录 src 里的 config.yaml 与订阅 / 规则集缓存复制到 root 的运行目录 dst，
// 返回运行目录里的配置路径。只复制属主为 uid 的普通文件；用户目录、各级子目录和文件是符号链接，
// 或遇到目录、特殊文件，一律拒绝，避免 root 被引导去读写别处。
func Sync(src, dst string, uid int) (string, error) {
	if err := realDir(src); err != nil {
		return "", err
	}
	for _, d := range append([]string{"."}, syncDirs...) {
		if err := os.MkdirAll(filepath.Join(dst, d), 0o700); err != nil {
			return "", fmt.Errorf("创建运行目录：%w", err)
		}
	}
	conf := filepath.Join(dst, "config.yaml")
	if err := copyRegular(filepath.Join(src, "config.yaml"), conf, uid); err != nil {
		return "", err
	}
	for _, d := range syncDirs {
		if err := realDir(filepath.Join(src, filepath.Dir(d))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err := realDir(filepath.Join(src, d)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(filepath.Join(src, d))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("读取 %s：%w", d, err)
		}
		for _, e := range entries {
			if !e.Type().IsRegular() {
				return "", fmt.Errorf("拒绝复制 %s：不是普通文件", filepath.Join(d, e.Name()))
			}
			if err := copyRegular(filepath.Join(src, d, e.Name()), filepath.Join(dst, d, e.Name()), uid); err != nil {
				return "", err
			}
		}
	}
	return conf, nil
}

// realDir 要求 p 是真实目录而不是符号链接（O_NOFOLLOW 只管最后一级，中间各级要逐个检查）。
func realDir(p string) error {
	st, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("拒绝读取 %s：不是目录（可能是符号链接）", p)
	}
	return nil
}

func copyRegular(from, to string, uid int) error {
	f, err := os.OpenFile(from, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("读取 %s：%w", from, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("拒绝复制 %s：不是普通文件", from)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != uid {
		return fmt.Errorf("拒绝复制 %s：文件属主不是登记的用户", from)
	}
	if st.Size() > maxSyncFile {
		return fmt.Errorf("拒绝复制 %s：超过 %d MB", from, maxSyncFile>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSyncFile+1))
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(to, data, 0o600)
}
