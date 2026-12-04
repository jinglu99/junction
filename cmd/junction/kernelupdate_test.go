package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernelupdate"
	"github.com/jinglu99/junction/internal/release"
)

const updateTag = "v1.9.0"

// updateGitHub 是假的 GitHub，发布一个 mihomo 版本，文件内容由 content 给出；返回环境变量（安装目录、数据目录、报告目录都在临时目录里）。
func updateGitHub(t *testing.T, content []byte) (map[string]string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(content)
	w.Close()
	name := release.DefaultPlatform().AssetName(kernel.Mihomo, updateTag)
	sum := sha256.Sum256(buf.Bytes())
	asset, _ := json.Marshal(map[string]any{"name": name, "digest": "sha256:" + hex.EncodeToString(sum[:]), "size": buf.Len()})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/tags/"+updateTag):
			fmt.Fprintf(w, `{"tag_name":%q,"assets":[%s]}`, updateTag, asset)
		case strings.HasSuffix(r.URL.Path, "/releases/download/"+updateTag+"/"+name):
			w.Write(buf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	return map[string]string{
		"KERNELS_DIR": filepath.Join(root, "kernels"), "DATA_DIR": root,
		"RELEASE_API_BASE": srv.URL, "RELEASE_DOWNLOAD_BASE": srv.URL,
		"UPDATE_REPORT_DIR": filepath.Join(root, "reports"),
	}, root
}

// passCheck 是一份能通过校验的“内核”：一个什么都不做、退出码为 0 的脚本。
var passCheck = []byte("#!/bin/sh\nexit 0\n")

func getenv(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

func TestRunKernelUpdate(t *testing.T) {
	env, root := updateGitHub(t, passCheck)
	var stdout, stderr bytes.Buffer
	reportDir := env["UPDATE_REPORT_DIR"]

	// 参数不对：什么都不做
	for _, args := range [][]string{nil, {"mihomo"}, {"mihomo-../x"}, {"mihomo-v1.9.0", "extra"}} {
		if code := runKernelUpdate(context.Background(), args, getenv(env), &stdout, &stderr); code != 2 {
			t.Errorf("%v：退出码 = %d，期望 2", args, code)
		}
	}

	// 成功：装到版本目录、切换 current、写报告
	start := time.Now()
	if code := runKernelUpdate(context.Background(), []string{"mihomo-v1.9.0"}, getenv(env), &stdout, &stderr); code != 0 {
		t.Fatalf("退出码 = %d，stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "mihomo v1.9.0 已安装并切换为当前版本") {
		t.Errorf("stdout = %q", stdout.String())
	}
	if b, err := os.ReadFile(filepath.Join(root, "kernels", "mihomo", "v1.9.0", "mihomo")); err != nil || string(b) != string(passCheck) {
		t.Errorf("版本目录里的二进制 = %q（%v）", b, err)
	}
	if target, err := os.Readlink(filepath.Join(root, "kernels", "mihomo", "current")); err != nil || target != "v1.9.0" {
		t.Errorf("current = %q（%v）", target, err)
	}
	res, found, err := kernelupdate.ReadReport(reportDir, "mihomo-v1.9.0", start.Add(-2*time.Second))
	if err != nil || !found || !res.OK || res.Version != "v1.9.0" || res.Step != "" {
		t.Errorf("报告 = %+v（found=%v，%v）", res, found, err)
	}
	if info, err := os.Stat(filepath.Join(reportDir)); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("报告目录 = %v（%v）", info, err)
	}
}

func TestRunKernelUpdateFailures(t *testing.T) {
	// 新版本校验不过：不切换，半成品删掉，报告里写明是校验这一步
	env, root := updateGitHub(t, []byte("这不是可执行文件"))
	var stdout, stderr bytes.Buffer
	code := runKernelUpdate(context.Background(), []string{"mihomo-v1.9.0"}, getenv(env), &stdout, &stderr)
	res, _, _ := kernelupdate.ReadReport(env["UPDATE_REPORT_DIR"], "mihomo-v1.9.0", time.Unix(0, 0))
	if code != 1 || res.OK || res.Step != "check" || !strings.Contains(stderr.String(), "内核更新失败（check）") {
		t.Fatalf("退出码 = %d，报告 = %+v，stderr = %q", code, res, stderr.String())
	}
	if _, err := os.Lstat(filepath.Join(root, "kernels", "mihomo", "v1.9.0")); !os.IsNotExist(err) {
		t.Errorf("失败的安装留下了版本目录（%v）", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "kernels", "mihomo", "current")); !os.IsNotExist(err) {
		t.Errorf("current 被创建了（%v）", err)
	}

	// GitHub 上没有这个版本
	stderr.Reset()
	code = runKernelUpdate(context.Background(), []string{"mihomo-v1.9.9"}, getenv(env), &stdout, &stderr)
	res, found, _ := kernelupdate.ReadReport(env["UPDATE_REPORT_DIR"], "mihomo-v1.9.9", time.Unix(0, 0))
	if code != 1 || !found || res.OK || res.Step != "release" || !strings.Contains(res.Message, "没有这个版本") {
		t.Fatalf("退出码 = %d，报告 = %+v", code, res)
	}

	// 报告写不下来：按失败退出并说明原因
	stderr.Reset()
	blocked := filepath.Join(t.TempDir(), "blocked")
	os.WriteFile(blocked, []byte("x"), 0o644)
	env["UPDATE_REPORT_DIR"] = blocked
	code = runKernelUpdate(context.Background(), []string{"mihomo-v1.9.9"}, getenv(env), &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "写更新报告失败") {
		t.Fatalf("退出码 = %d，stderr = %q", code, stderr.String())
	}
}
