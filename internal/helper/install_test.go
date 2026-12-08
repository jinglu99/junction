package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAndUninstall(t *testing.T) {
	prefix := t.TempDir()
	l := layoutUnder(prefix)
	from := filepath.Join(prefix, "bundle")
	writeFile(t, filepath.Join(from, "junction"), "junction-bin")
	writeFile(t, filepath.Join(from, "mihomo"), "mihomo-bin")
	var calls []string
	lc := func(_ context.Context, args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}

	opt := InstallOptions{From: from, Registration: Registration{UID: 501, UserDir: "/Users/me/Library/Application Support/Junction/mihomo"}}
	if err := Install(context.Background(), l, opt, lc); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{l.HelperBin: "junction-bin", l.KernelBin: "mihomo-bin"} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatalf("%s = %q %v", path, b, err)
		}
		if st, _ := os.Stat(path); st.Mode().Perm() != 0o755 {
			t.Fatalf("%s 权限 %v", path, st.Mode().Perm())
		}
	}
	var reg Registration
	data, _ := os.ReadFile(l.ConfigFile)
	if json.Unmarshal(data, &reg); reg != opt.Registration {
		t.Fatalf("登记信息 %+v", reg)
	}
	p, _ := os.ReadFile(l.Plist)
	if !strings.Contains(string(p), "<string>helper</string><string>run</string>") || !strings.Contains(string(p), Label) {
		t.Fatalf("plist：%s", p)
	}
	if st, err := os.Stat(l.RunDir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatal("运行目录应为 700")
	}
	if len(calls) != 2 || calls[0] != "bootout system/"+Label || calls[1] != "bootstrap system "+l.Plist {
		t.Fatalf("launchctl 调用 %v", calls)
	}

	writeFile(t, l.StateFile, `{"kernel":true}`)
	if err := Uninstall(context.Background(), l, lc); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{l.HelperBin, l.Plist, l.Root} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s 没有删除", path)
		}
	}
}

func TestInstallRejects(t *testing.T) {
	l := layoutUnder(t.TempDir())
	lc := func(context.Context, ...string) error { return nil }
	for name, opt := range map[string]InstallOptions{
		"uid 为 0": {From: "/x", Registration: Registration{UID: 0, UserDir: "/u"}},
		"相对路径":    {From: "bundle", Registration: Registration{UID: 501, UserDir: "/u"}},
		"缺少内核二进制": {From: t.TempDir(), Registration: Registration{UID: 501, UserDir: "/u"}},
	} {
		if err := Install(context.Background(), l, opt, lc); err == nil {
			t.Errorf("%s：应拒绝", name)
		}
	}
}

func TestInstallBootstrapFails(t *testing.T) {
	prefix := t.TempDir()
	from := filepath.Join(prefix, "b")
	writeFile(t, filepath.Join(from, "junction"), "j")
	writeFile(t, filepath.Join(from, "mihomo"), "m")
	lc := func(_ context.Context, args ...string) error {
		if args[0] == "bootstrap" {
			return errors.New("denied")
		}
		return nil
	}
	err := Install(context.Background(), layoutUnder(prefix), InstallOptions{From: from, Registration: Registration{UID: 501, UserDir: "/u"}}, lc)
	if err == nil || !strings.Contains(err.Error(), "启动 helper") {
		t.Fatalf("bootstrap 失败应报错：%v", err)
	}
}

func TestPlistEscapes(t *testing.T) {
	l := layoutUnder("/tmp/a&b")
	if p := string(plist(l)); !strings.Contains(p, "a&amp;b") {
		t.Fatalf("路径应转义：%s", p)
	}
}

func TestRunRejectsBadRegistration(t *testing.T) {
	l := layoutUnder(t.TempDir())
	if err := Run(context.Background(), l, "v", nil); err == nil {
		t.Fatal("没有登记信息应报错")
	}
	writeFile(t, l.ConfigFile, `{"uid":0}`)
	if err := Run(context.Background(), l, "v", nil); err == nil {
		t.Fatal("登记信息无效应报错")
	}
}
