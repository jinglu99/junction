//go:build integration

package mihomo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// 用真实 mihomo 校验未打码的 golden 文件。
func TestGoldenPassesMihomoCheck(t *testing.T) {
	bin := os.Getenv("MIHOMO_BIN")
	if bin == "" {
		t.Fatal("未设置 MIHOMO_BIN")
	}
	for _, g := range goldens {
		if g.mask {
			continue
		}
		t.Run(g.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := filepath.Join(dir, "config.yaml")
			b, err := os.ReadFile(filepath.Join("testdata", g.name+".golden.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfg, b, 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, bin, "-t", "-d", dir, "-f", cfg).CombinedOutput()
			if err != nil {
				t.Fatalf("mihomo -t 失败：%v\n%s", err, out)
			}
		})
	}
}
