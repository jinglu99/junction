//go:build integration

package mihomo

import (
	"context"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// 用真实 mihomo 校验几类错误配置，确认能定位到条目。
func TestValidateWithRealMihomo(t *testing.T) {
	bin := os.Getenv("MIHOMO_BIN")
	if bin == "" {
		t.Fatal("未设置 MIHOMO_BIN")
	}
	valid := func() model.Snapshot {
		s := validateSnapshot()
		s.BaseSettings = load(t, "minimal.json").BaseSettings
		s.Groups[1].Members = []string{"DIRECT"}
		s.Groups[1].Filter = ""
		s.Rules[0].Value = "10.0.0.0/8"
		s.Rules[2].Type, s.Rules[2].Value = model.RuleDomainSuffix, "a.com"
		return s
	}
	tests := []struct {
		name   string
		mutate func(s *model.Snapshot)
		entity model.ValidationEntity
		ids    []string // 任一即可：循环引用的报错顺序不固定
	}{
		{"合法", func(s *model.Snapshot) {}, "", nil},
		{"DNS 跟随系统", func(s *model.Snapshot) {
			s.BaseSettings.DNS.BootstrapNameservers = []string{"system"}
			s.BaseSettings.DNS.Nameservers = []string{"system"}
		}, "", nil},
		{"规则值不合法", func(s *model.Snapshot) { s.Rules[0].Value = "999.0.0.0/8" }, model.ValidateRule, []string{"r1"}},
		{"规则正则不合法", func(s *model.Snapshot) { s.Rules[2].Type, s.Rules[2].Value = model.RuleDomainRegex, "(abc" }, model.ValidateRule, []string{"r2"}},
		{"分组循环引用", func(s *model.Snapshot) { s.Groups[1].Members = []string{"ga"} }, model.ValidateGroup, []string{"ga", "gb"}},
		{"分组没有成员", func(s *model.Snapshot) { s.Groups[1].Members = nil }, model.ValidateGroup, []string{"gb"}},
		{"分组 filter 不合法（内核 panic）", func(s *model.Snapshot) { s.Groups[1].Filter = "(abc" }, model.ValidateGroup, []string{"gb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid()
			tt.mutate(&s)
			r, err := Render(s, kernel.RenderOptions{Controller: "127.0.0.1:19099", Secret: "x", ManagerUID: 990})
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, r.Config, 0o600); err != nil {
				t.Fatal(err)
			}
			errs := Validator{Bin: bin, DataDir: dir}.Validate(context.Background(), path, r.Lines)
			if tt.ids == nil {
				if errs != nil {
					t.Fatalf("期望通过，实际 %+v", errs)
				}
				return
			}
			if len(errs) == 0 || errs[0].Entity != tt.entity || !slices.Contains(tt.ids, errs[0].ID) || errs[0].Line == 0 {
				t.Fatalf("期望定位到 %s %v，实际 %+v", tt.entity, tt.ids, errs)
			}
			t.Logf("%s", errs[0].Message)
		})
	}
}
