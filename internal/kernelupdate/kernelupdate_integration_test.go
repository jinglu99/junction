//go:build integration

package kernelupdate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/kernel"
)

// 用真实的 mihomo 验证“用新版本校验当前配置”这一步：合法的配置通过，不合法的带回内核的报错。
func TestCheckWithRealMihomo(t *testing.T) {
	bin := os.Getenv("MIHOMO_BIN")
	if bin == "" {
		t.Skip("未设置 MIHOMO_BIN")
	}
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(data, "mihomo"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(data, "mihomo", "config.yaml")
	env := Env{DataDir: data}

	write := func(text string) {
		if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("mixed-port: 7891\nmode: rule\nlog-level: silent\n")
	if err := check(context.Background(), kernel.Mihomo, bin, env); err != nil {
		t.Fatalf("合法的配置没有通过：%v", err)
	}
	write("mixed-port: 7891\nmode: rule\nlog-level: silent\nrules:\n  - DOMAIN,example.com,NO-SUCH-GROUP\n")
	err := check(context.Background(), kernel.Mihomo, bin, env)
	if err == nil || !strings.Contains(err.Error(), "NO-SUCH-GROUP") {
		t.Errorf("不合法的配置：err = %v，期望带上内核的报错", err)
	}
}

// 端到端：从假的 GitHub 下载真实内核的一个拷贝，解压、校验、切换，之后经 current 能运行它。
func TestRunWithRealMihomo(t *testing.T) {
	bin := os.Getenv("MIHOMO_BIN")
	if bin == "" {
		t.Skip("未设置 MIHOMO_BIN")
	}
	raw, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	g := newGitHub(t)
	g.offer(kernel.Mihomo, "v9.9.9", gz(raw))
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(data, "mihomo"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "mihomo", "config.yaml"), []byte("mixed-port: 7891\nmode: rule\nlog-level: silent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	res := Run(context.Background(), Request{Kernel: kernel.Mihomo, Tag: "v9.9.9"}, Env{DataDir: data, KernelsDir: root, APIBase: g.srv.URL, DownloadBase: g.srv.URL, Client: g.srv.Client()})
	if !res.OK {
		t.Fatalf("Result = %+v", res)
	}
	current, err := os.Readlink(filepath.Join(root, "mihomo", "current"))
	if err != nil || current != "v9.9.9" {
		t.Fatalf("current = %q（%v）", current, err)
	}
	out, err := exec.Command(filepath.Join(root, "mihomo", "current", "mihomo"), "-v").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Mihomo") {
		t.Errorf("经 current 运行新版本：%q（%v）", out, err)
	}
}
