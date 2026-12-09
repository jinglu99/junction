package helper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSyncCopiesConfigAndCaches(t *testing.T) {
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "run")
	writeFile(t, filepath.Join(src, "config.yaml"), "mixed-port: 7890\n")
	writeFile(t, filepath.Join(src, "providers", "proxy", "sub_a.yaml"), "proxies: []\n")
	writeFile(t, filepath.Join(src, "providers", "rule", "rs_b.mrs"), "bin")
	writeFile(t, filepath.Join(src, "cache.db"), "not copied")

	conf, err := Sync(src, dst, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	if conf != filepath.Join(dst, "config.yaml") {
		t.Fatalf("配置路径 %s", conf)
	}
	for rel, want := range map[string]string{"config.yaml": "mixed-port: 7890\n", "providers/proxy/sub_a.yaml": "proxies: []\n", "providers/rule/rs_b.mrs": "bin"} {
		got, err := os.ReadFile(filepath.Join(dst, rel))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v", rel, got, err)
		}
		if st, _ := os.Stat(filepath.Join(dst, rel)); st.Mode().Perm() != 0o600 {
			t.Fatalf("%s 权限 %v", rel, st.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "cache.db")); !os.IsNotExist(err) {
		t.Fatal("只复制配置与缓存")
	}
	// 再同步一次覆盖旧内容
	writeFile(t, filepath.Join(src, "config.yaml"), "mixed-port: 7891\n")
	if _, err := Sync(src, dst, os.Getuid()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(conf); string(got) != "mixed-port: 7891\n" {
		t.Fatalf("没有覆盖：%q", got)
	}
}

func TestSyncWithoutProviderDirs(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "config.yaml"), "a: 1\n")
	if _, err := Sync(src, t.TempDir(), os.Getuid()); err != nil {
		t.Fatal(err)
	}
}

func TestSyncRejects(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	writeFile(t, secret, "root only")
	cases := map[string]func(src string){
		"配置是符号链接": func(src string) { os.Symlink(secret, filepath.Join(src, "config.yaml")) },
		"缓存是符号链接": func(src string) {
			writeFile(t, filepath.Join(src, "config.yaml"), "a: 1\n")
			os.MkdirAll(filepath.Join(src, "providers", "proxy"), 0o700)
			os.Symlink(secret, filepath.Join(src, "providers", "proxy", "x.yaml"))
		},
		"缓存目录里有子目录": func(src string) {
			writeFile(t, filepath.Join(src, "config.yaml"), "a: 1\n")
			os.MkdirAll(filepath.Join(src, "providers", "rule", "sub"), 0o700)
		},
		"缓存目录是符号链接": func(src string) {
			writeFile(t, filepath.Join(src, "config.yaml"), "a: 1\n")
			os.MkdirAll(filepath.Join(src, "providers"), 0o700)
			os.Symlink(filepath.Dir(secret), filepath.Join(src, "providers", "proxy"))
		},
		"providers 是符号链接": func(src string) {
			writeFile(t, filepath.Join(src, "config.yaml"), "a: 1\n")
			other := t.TempDir()
			os.MkdirAll(filepath.Join(other, "proxy"), 0o700)
			writeFile(t, filepath.Join(other, "proxy", "x.yaml"), "root only")
			os.Symlink(other, filepath.Join(src, "providers"))
		},
		"没有配置": func(string) {},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			setup(src)
			if _, err := Sync(src, dst, os.Getuid()); err == nil {
				t.Fatal("应拒绝")
			}
			if b, err := os.ReadFile(filepath.Join(dst, "providers", "proxy", "x.yaml")); err == nil && strings.Contains(string(b), "root only") {
				t.Fatal("符号链接指向的内容被复制了")
			}
		})
	}
}

// 用户目录本身换成符号链接，或文件属主不是登记的用户（例如经符号链接目录指到 root 的文件），都要拒绝
func TestSyncRejectsForeignOwnerAndLinkedRoot(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "config.yaml"), "a: 1\n")
	if _, err := Sync(src, t.TempDir(), os.Getuid()+1); err == nil || !strings.Contains(err.Error(), "属主") {
		t.Fatalf("属主不符应拒绝：%v", err)
	}
	link := filepath.Join(t.TempDir(), "user")
	os.Symlink(src, link)
	if _, err := Sync(link, t.TempDir(), os.Getuid()); err == nil {
		t.Fatal("用户目录是符号链接应拒绝")
	}
}

func TestSyncRejectsLargeFile(t *testing.T) {
	src := t.TempDir()
	f, _ := os.Create(filepath.Join(src, "config.yaml"))
	f.Truncate(maxSyncFile + 1)
	f.Close()
	if _, err := Sync(src, t.TempDir(), os.Getuid()); err == nil || !strings.Contains(err.Error(), "MB") {
		t.Fatalf("超大文件应拒绝：%v", err)
	}
}
