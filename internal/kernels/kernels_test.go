package kernels

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"v1.19.34": true, "1.14.7": true, "v1.19.36-alpha.1": true, "v1_2": true,
		"": false, "current": false, ".hidden": false, "-x": false, "a/b": false, "a b": false, "v1/../x": false, "版本": false,
	} {
		if got := ValidVersion(v); got != want {
			t.Errorf("ValidVersion(%q) = %v", v, got)
		}
	}
	if !ValidVersion(strings.Repeat("a", maxVersionLen)) || ValidVersion(strings.Repeat("a", maxVersionLen+1)) {
		t.Error("长度上限不对")
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"v1.19.35", "v1.19.34", -1},
		{"1.19.34", "v1.19.34", 0},
		{"v1.19.34", "v1.19.34", 0},
		{"v1.20.0", "v1.19.99", -1},
		{"v1.19", "v1.19.0", 0},
		{"v1.19.36-alpha.1", "v1.19.36", 1},
		{"v1.14.7", "1.15.0-alpha.16", 1},
		{"v1.19.36-beta.2", "v1.19.36-alpha.1", -1},
		{"v1.19.36-alpha.10", "v1.19.36-alpha.9", -1},
		{"v1.19.36-alpha", "v1.19.36-alpha.1", 1},
		{"v1.19.36-1", "v1.19.36-alpha", 1},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d，期望 %d", c.a, c.b, got, c.want)
		}
		if back := Compare(c.b, c.a); back != -c.want {
			t.Errorf("Compare(%q, %q) = %d，期望 %d", c.b, c.a, back, -c.want)
		}
	}
}

func writeBin(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDir(t *testing.T) {
	root := t.TempDir()
	d := Dir{Root: root}
	base := filepath.Join(root, "mihomo")

	writeBin(t, filepath.Join(base, "v1.19.33", "mihomo"))
	writeBin(t, filepath.Join(base, "v1.19.35", "mihomo"))
	// 不是版本目录：没有二进制、是符号链接、名字不合法
	if err := os.MkdirAll(filepath.Join(base, "v9.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "v1.19.35"), filepath.Join(base, "v8.0.0")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(base, "notes.txt"), nil, 0o644)
	if err := os.Symlink("v1.19.33", filepath.Join(base, "current")); err != nil {
		t.Fatal(err)
	}
	// sing-box 的目录名和二进制名都不一样
	writeBin(t, filepath.Join(root, "sing-box", "1.14.7", "sing-box"))

	got, err := d.List("mihomo")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Version != "v1.19.35" || got[1].Version != "v1.19.33" || got[0].Current || !got[1].Current || got[0].Size != 6 || got[0].ModTime.IsZero() {
		t.Errorf("List = %+v", got)
	}
	if d.Current("mihomo") != "v1.19.33" || d.Current("singbox") != "" {
		t.Errorf("Current = %q / %q", d.Current("mihomo"), d.Current("singbox"))
	}
	if sb, _ := d.List("singbox"); len(sb) != 1 || sb[0].Version != "1.14.7" {
		t.Errorf("sing-box = %+v", sb)
	}
	// 没装过的内核：目录不存在
	if _, err := (Dir{Root: filepath.Join(root, "missing")}).List("mihomo"); !os.IsNotExist(err) {
		t.Errorf("目录不存在时 err = %v", err)
	}
	if !d.Installed("mihomo", "v1.19.35") || d.Installed("mihomo", "v1.19.34") || d.Installed("mihomo", "v8.0.0") || d.Installed("mihomo", "../mihomo/v1.19.35") {
		t.Error("Installed 判断错误")
	}
	if p, err := d.Path("singbox", "1.14.7"); err != nil || p != filepath.Join(root, "sing-box", "1.14.7", "sing-box") {
		t.Errorf("Path = %q（%v）", p, err)
	}
	if _, err := d.Path("mihomo", "../escape"); err == nil {
		t.Error("不合法的版本号应当报错")
	}
}
