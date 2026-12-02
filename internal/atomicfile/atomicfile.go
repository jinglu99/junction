// Package atomicfile 原子写文件：读者要么看到旧内容，要么看到完整的新内容。
package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteFile 写同目录临时文件、fsync 后 rename 覆盖目标，再 fsync 目录。
func WriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("创建临时文件：%w", err)
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(perm); err != nil {
		return fmt.Errorf("设置文件权限：%w", err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("写入 %s：%w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("写入 %s：%w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("写入 %s：%w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("替换 %s：%w", path, err)
	}
	ok = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
