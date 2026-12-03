package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/jinglu99/junction/internal/httpapi"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/store"
)

func fakeValidator(err error) mihomo.Validator {
	return mihomo.Validator{Bin: "mihomo", Run: func(context.Context, string, ...string) ([]byte, error) { return nil, err }}
}

func TestInitialize(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	os.RemoveAll(mihomoDir(cfg))
	var out bytes.Buffer
	if err := initialize(ctx, cfg, fakeValidator(nil), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "版本 #1") {
		t.Errorf("输出 = %q", out.String())
	}
	st, _ := store.Open(ctx, dbPath(cfg))
	secret, _ := st.Setting(ctx, KernelSecretKey)
	w, _ := st.Working(ctx)
	state, err := st.State(ctx)
	rev, _ := st.Revision(ctx, state.AppliedRevisionID)
	st.Close()
	if len(secret) != 64 || err != nil || rev.ID != 1 || rev.Message != "初始化" || len(w.Snapshot.Rules) != 1 {
		t.Fatalf("secret=%q state=%+v err=%v rev=%d", secret, state, err, rev.ID)
	}
	conf, _ := os.ReadFile(mihomoConf(cfg))
	for _, want := range []string{"secret: " + secret, fmt.Sprintf("exclude-uid: [%d]", os.Getuid()), "MATCH,DIRECT", "enable: false"} {
		if !strings.Contains(string(conf), want) {
			t.Errorf("初始配置缺少 %q", want)
		}
	}
	if fi, _ := os.Stat(mihomoConf(cfg)); fi.Mode().Perm() != 0o600 {
		t.Errorf("配置文件权限 %o", fi.Mode().Perm())
	}
	for _, d := range []string{"providers/proxy", "providers/rule"} {
		if fi, err := os.Stat(filepath.Join(mihomoDir(cfg), d)); err != nil || !fi.IsDir() {
			t.Errorf("缺少缓存目录 %s", d)
		}
	}
	// 更新服务的单元把两个内核的数据目录列为可写路径，必须事先存在
	if fi, err := os.Stat(filepath.Join(cfg.DataDir, "singbox")); err != nil || !fi.IsDir() {
		t.Errorf("缺少 sing-box 的数据目录：%v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(cfg.DataDir, "kernel.active")); string(b) != "mihomo\n" {
		t.Errorf("kernel.active = %q", b)
	}

	// 再执行一次：什么都不变
	out.Reset()
	if err := initialize(ctx, cfg, fakeValidator(errors.New("不应再校验")), &out); err != nil || out.Len() != 0 {
		t.Fatalf("重复执行：%v %q", err, out.String())
	}
	st, _ = store.Open(ctx, dbPath(cfg))
	if s2, _ := st.Setting(ctx, KernelSecretKey); s2 != secret {
		t.Error("重复执行不应更换 secret")
	}
	st.Close()

	// 配置文件丢失：按已应用版本重写
	os.Remove(mihomoConf(cfg))
	out.Reset()
	if err := initialize(ctx, cfg, fakeValidator(nil), &out); err != nil || !strings.Contains(out.String(), "已按已应用版本 #1 重写") {
		t.Fatalf("配置丢失：%v %q", err, out.String())
	}
	if b, _ := os.ReadFile(mihomoConf(cfg)); !bytes.Equal(b, conf) {
		t.Error("重写的内容与已应用版本不一致")
	}

	// 被手动改过：只提示不覆盖
	os.WriteFile(mihomoConf(cfg), []byte("mixed-port: 1\n"), 0o600)
	out.Reset()
	if err := initialize(ctx, cfg, fakeValidator(nil), &out); err != nil || !strings.Contains(out.String(), "不一致") {
		t.Fatalf("内容不一致：%v %q", err, out.String())
	}
	if b, _ := os.ReadFile(mihomoConf(cfg)); string(b) != "mixed-port: 1\n" {
		t.Error("不应覆盖被修改的配置")
	}
}

// 不能建 TUN 的部署（docker）：初始 DNS 只在本机监听；迁移来的数据开着 TUN 时拒绝启动（决策 D43、D45）。
func TestInitializeNoTUN(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	cfg.TUNSupported = false
	var out bytes.Buffer
	if err := initialize(ctx, cfg, fakeValidator(nil), &out); err != nil {
		t.Fatal(err)
	}
	conf, _ := os.ReadFile(mihomoConf(cfg))
	if !strings.Contains(string(conf), "listen: 127.0.0.1:1053") {
		t.Errorf("初始 DNS 监听不对：\n%s", conf)
	}

	// 模拟从 native 迁来、已应用版本开着 TUN 的数据
	native := testConfig(t)
	if err := initialize(ctx, native, fakeValidator(nil), &out); err != nil {
		t.Fatal(err)
	}
	st, _ := store.Open(ctx, dbPath(native))
	state, _ := st.State(ctx)
	rev, _ := st.Revision(ctx, state.AppliedRevisionID)
	rev.Snapshot.BaseSettings.TUN.Enable = true
	rev.Snapshot.Rules[0].Value = "tun-on"
	rev.ID = 0
	if _, err := st.RecordApplied(ctx, rev); err != nil {
		t.Fatal(err)
	}
	st.Close()
	native.TUNSupported = false
	err := initialize(ctx, native, fakeValidator(nil), &out)
	if err == nil || !strings.Contains(err.Error(), "开着 TUN") || !strings.Contains(err.Error(), "native 部署上关闭 TUN") {
		t.Errorf("err = %v", err)
	}
}

func TestInitializeErrors(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	var out bytes.Buffer
	err := initialize(ctx, cfg, fakeValidator(errors.New("boom")), &out)
	if err == nil || !strings.Contains(err.Error(), "生成初始配置失败") {
		t.Errorf("校验失败：%v", err)
	}
	if _, err := os.Stat(mihomoConf(cfg)); !os.IsNotExist(err) {
		t.Error("校验失败时不应写配置文件")
	}

	bad := testConfig(t)
	bad.KernelAPI = "http://[::1"
	if err := initialize(ctx, bad, fakeValidator(nil), &out); err == nil {
		t.Error("KERNEL_API 非法时应报错")
	}
	ro := testConfig(t)
	ro.DataDir = filepath.Join(ro.DataDir, "file")
	os.WriteFile(ro.DataDir, nil, 0o600)
	if err := initialize(ctx, ro, fakeValidator(nil), &out); err == nil {
		t.Error("数据目录不可用时应报错")
	}

	var stderr bytes.Buffer
	if code := runInit(ctx, func(string) string { return "" }, &out, &stderr); code != 1 {
		t.Errorf("缺少配置：%d", code)
	}
	env := map[string]string{"LISTEN_ADDR": "127.0.0.1:8080", "DATA_DIR": cfg.DataDir, "MIHOMO_BIN": "/nonexistent/mihomo"}
	stderr.Reset()
	if code := runInit(ctx, func(k string) string { return env[k] }, &out, &stderr); code != 1 || !strings.Contains(stderr.String(), "找不到 mihomo") {
		t.Errorf("找不到内核：%d %q", code, stderr.String())
	}
}

func TestPassword(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	env := map[string]string{"LISTEN_ADDR": "127.0.0.1:8080", "DATA_DIR": cfg.DataDir}
	getenv := func(k string) string { return env[k] }
	pipe := func(s string) *os.File {
		r, w, _ := os.Pipe()
		w.WriteString(s)
		w.Close()
		return r
	}
	var out, stderr bytes.Buffer
	if code := runPassword(ctx, getenv, pipe("new-password\n"), &out, &stderr); code != 0 {
		t.Fatalf("%d %s", code, stderr.String())
	}
	st, _ := store.Open(ctx, dbPath(cfg))
	h, _ := st.Setting(ctx, httpapi.PasswordKey)
	st.Close()
	if bcrypt.CompareHashAndPassword([]byte(h), []byte("new-password")) != nil {
		t.Error("密码未保存")
	}
	for _, in := range []string{"123\n", ""} {
		stderr.Reset()
		if code := runPassword(ctx, getenv, pipe(in), &out, &stderr); code != 1 {
			t.Errorf("输入 %q 应失败", in)
		}
	}
	if code := runPassword(ctx, func(string) string { return "" }, pipe("x\n"), &out, &stderr); code != 1 {
		t.Error("缺少配置时应失败")
	}
}
