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
// 返回运行目录里的配置路径。只复制普通文件，遇到符号链接、目录或特殊文件直接拒绝，避免 root 被引导去读写别处。
func Sync(src, dst string) (string, error) {
	for _, d := range append([]string{"."}, syncDirs...) {
		if err := os.MkdirAll(filepath.Join(dst, d), 0o700); err != nil {
			return "", fmt.Errorf("创建运行目录：%w", err)
		}
	}
	conf := filepath.Join(dst, "config.yaml")
	if err := copyRegular(filepath.Join(src, "config.yaml"), conf); err != nil {
		return "", err
	}
	for _, d := range syncDirs {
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
			if err := copyRegular(filepath.Join(src, d, e.Name()), filepath.Join(dst, d, e.Name())); err != nil {
				return "", err
			}
		}
	}
	return conf, nil
}

func copyRegular(from, to string) error {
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
	if st.Size() > maxSyncFile {
		return fmt.Errorf("拒绝复制 %s：超过 %d MB", from, maxSyncFile>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSyncFile+1))
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(to, data, 0o600)
}
