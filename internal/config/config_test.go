package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"LISTEN_ADDR": "192.168.1.10:8080"}))
	if err != nil {
		t.Fatalf("Load 出错：%v", err)
	}
	want := Config{
		ListenAddr:      "192.168.1.10:8080",
		KernelAPI:       "http://127.0.0.1:9090",
		DataDir:         "/var/lib/junction",
		Controller:      "systemd",
		KernelUnit:      "junction-kernel.service",
		MihomoBin:       "/usr/local/lib/junction/kernels/mihomo/current/mihomo",
		SingboxBin:      "/usr/local/lib/junction/kernels/sing-box/current/sing-box",
		ProbeURL:        "https://ipinfo.io/json",
		KernelsDir:      "/usr/local/lib/junction/kernels",
		ReleaseAPIBase:  "https://api.github.com",
		ReleaseBase:     "https://github.com",
		UpdateReportDir: "/run/junction/update",
		UpdateProxy:     "http://127.0.0.1:7890",
		S6ServiceDir:    "/run/service",
		TUNSupported:    true,
		HelperSocket:    "/var/run/com.jinglu99.junction.helper.sock",
	}
	if c != want {
		t.Errorf("Load() = %+v\n期望 %+v", c, want)
	}
}

func TestLoadOverrides(t *testing.T) {
	m := map[string]string{
		"LISTEN_ADDR":           "[::1]:8080",
		"PUBLIC_LISTEN_ADDR":    "0.0.0.0:8443",
		"KERNEL_API":            "https://127.0.0.1:19090",
		"DATA_DIR":              "/data",
		"CONTROLLER":            "s6",
		"KERNEL_UNIT":           "k.service",
		"KERNEL_CONTROL_CMD":    "/opt/junction-ctl",
		"MIHOMO_BIN":            "/opt/mihomo",
		"SINGBOX_BIN":           "/opt/sing-box",
		"PROBE_URL":             "http://ipinfo.internal/json",
		"KERNELS_DIR":           "/opt/kernels",
		"RELEASE_API_BASE":      "https://api.example.com",
		"RELEASE_DOWNLOAD_BASE": "https://dl.example.com",
		"GITHUB_TOKEN":          "tok",
		"UPDATE_REPORT_DIR":     "/tmp/junction-update",
		"UPDATE_PROXY":          "http://127.0.0.1:7891",
		"S6_SERVICE_DIR":        "/run/s6/svc",
		"TUN_SUPPORTED":         "false",
	}
	c, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load 出错：%v", err)
	}
	want := Config{
		ListenAddr:       "[::1]:8080",
		PublicListenAddr: "0.0.0.0:8443",
		KernelAPI:        "https://127.0.0.1:19090",
		DataDir:          "/data",
		Controller:       "s6",
		KernelUnit:       "k.service",
		ControlCommand:   "/opt/junction-ctl",
		MihomoBin:        "/opt/mihomo",
		SingboxBin:       "/opt/sing-box",
		ProbeURL:         "http://ipinfo.internal/json",
		KernelsDir:       "/opt/kernels",
		ReleaseAPIBase:   "https://api.example.com",
		ReleaseBase:      "https://dl.example.com",
		GitHubToken:      "tok",
		UpdateReportDir:  "/tmp/junction-update",
		UpdateProxy:      "http://127.0.0.1:7891",
		S6ServiceDir:     "/run/s6/svc",
		HelperSocket:     "/var/run/com.jinglu99.junction.helper.sock",
	}
	if c != want {
		t.Errorf("Load() = %+v\n期望 %+v", c, want)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{name: "缺少 LISTEN_ADDR", env: map[string]string{}, want: []string{"缺少 LISTEN_ADDR"}},
		{name: "LISTEN_ADDR 无端口", env: map[string]string{"LISTEN_ADDR": "192.168.1.10"}, want: []string{"LISTEN_ADDR 格式错误"}},
		{name: "LISTEN_ADDR 端口越界", env: map[string]string{"LISTEN_ADDR": "0.0.0.0:70000"}, want: []string{"端口无效"}},
		{name: "LISTEN_ADDR 端口非数字", env: map[string]string{"LISTEN_ADDR": "0.0.0.0:http"}, want: []string{"端口无效"}},
		{name: "PUBLIC_LISTEN_ADDR 格式", env: map[string]string{"LISTEN_ADDR": ":8080", "PUBLIC_LISTEN_ADDR": "x"}, want: []string{"PUBLIC_LISTEN_ADDR 格式错误"}},
		{name: "KERNEL_API 非 http", env: map[string]string{"LISTEN_ADDR": ":8080", "KERNEL_API": "unix:///run/k.sock"}, want: []string{"KERNEL_API 格式错误"}},
		{name: "KERNEL_API 无主机", env: map[string]string{"LISTEN_ADDR": ":8080", "KERNEL_API": "http://"}, want: []string{"KERNEL_API 格式错误"}},
		{name: "DATA_DIR 相对路径", env: map[string]string{"LISTEN_ADDR": ":8080", "DATA_DIR": "data"}, want: []string{"DATA_DIR 必须是绝对路径"}},
		{name: "CONTROLLER 未知", env: map[string]string{"LISTEN_ADDR": ":8080", "CONTROLLER": "docker"}, want: []string{"CONTROLLER 取值错误"}},
		{name: "CONTROLLER=command 但没有命令", env: map[string]string{"LISTEN_ADDR": ":8080", "CONTROLLER": "command"}, want: []string{"KERNEL_CONTROL_CMD 必须是命令的绝对路径"}},
		{name: "CONTROLLER=command 但命令是相对路径", env: map[string]string{"LISTEN_ADDR": ":8080", "CONTROLLER": "command", "KERNEL_CONTROL_CMD": "systemctl"}, want: []string{"KERNEL_CONTROL_CMD 必须是命令的绝对路径"}},
		{name: "内核路径相对", env: map[string]string{"LISTEN_ADDR": ":8080", "MIHOMO_BIN": "mihomo", "SINGBOX_BIN": "sb"}, want: []string{"MIHOMO_BIN 必须是绝对路径", "SINGBOX_BIN 必须是绝对路径"}},
		{name: "多个错误一起返回", env: map[string]string{"DATA_DIR": "x", "CONTROLLER": "y"}, want: []string{"缺少 LISTEN_ADDR", "DATA_DIR", "CONTROLLER"}},
		{name: "PROBE_URL 非 http", env: map[string]string{"LISTEN_ADDR": ":8080", "PROBE_URL": "ftp://ipinfo.test/json"}, want: []string{"PROBE_URL 格式错误"}},
		{name: "PROBE_URL 无主机", env: map[string]string{"LISTEN_ADDR": ":8080", "PROBE_URL": "https://"}, want: []string{"PROBE_URL 格式错误"}},
		{name: "KERNELS_DIR 相对路径", env: map[string]string{"LISTEN_ADDR": ":8080", "KERNELS_DIR": "kernels"}, want: []string{"KERNELS_DIR 必须是绝对路径"}},
		{name: "发布接口地址不是 http", env: map[string]string{"LISTEN_ADDR": ":8080", "RELEASE_API_BASE": "api.github.com"}, want: []string{"RELEASE_API_BASE 格式错误"}},
		{name: "下载地址不是 http", env: map[string]string{"LISTEN_ADDR": ":8080", "RELEASE_DOWNLOAD_BASE": "ftp://x"}, want: []string{"RELEASE_DOWNLOAD_BASE 格式错误"}},
		{name: "报告目录是相对路径", env: map[string]string{"LISTEN_ADDR": ":8080", "UPDATE_REPORT_DIR": "reports"}, want: []string{"UPDATE_REPORT_DIR 必须是绝对路径"}},
		{name: "s6 服务目录是相对路径", env: map[string]string{"LISTEN_ADDR": ":8080", "S6_SERVICE_DIR": "service"}, want: []string{"S6_SERVICE_DIR 必须是绝对路径"}},
		{name: "TUN_SUPPORTED 不是布尔值", env: map[string]string{"LISTEN_ADDR": ":8080", "TUN_SUPPORTED": "no-tun"}, want: []string{"TUN_SUPPORTED 取值错误"}},
		{name: "helper socket 是相对路径", env: map[string]string{"LISTEN_ADDR": ":8080", "CONTROLLER": "helper", "HELPER_SOCKET": "h.sock"}, want: []string{"HELPER_SOCKET 必须是绝对路径"}},
		{name: "DESKTOP 不是布尔值", env: map[string]string{"LISTEN_ADDR": ":8080", "DESKTOP": "yes"}, want: []string{"DESKTOP 取值错误"}},
		{name: "桌面版 token 太短", env: map[string]string{"LISTEN_ADDR": "127.0.0.1:8080", "DESKTOP": "true", "DESKTOP_TOKEN": "short"}, want: []string{"DESKTOP_TOKEN 至少 32 个字符"}},
		{name: "桌面版监听局域网", env: map[string]string{"LISTEN_ADDR": "0.0.0.0:8080", "DESKTOP": "true", "DESKTOP_TOKEN": "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}, want: []string{"只能监听本机回环地址"}},
		{name: "桌面版监听地址缺主机", env: map[string]string{"LISTEN_ADDR": ":8080", "DESKTOP": "true", "DESKTOP_TOKEN": "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}, want: []string{"只能监听本机回环地址"}},
		{name: "桌面版设置订阅端口", env: map[string]string{"LISTEN_ADDR": "127.0.0.1:8080", "PUBLIC_LISTEN_ADDR": "0.0.0.0:8443", "DESKTOP": "true", "DESKTOP_TOKEN": "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}, want: []string{"桌面版不提供订阅端口"}},
		{name: "更新用的代理地址不是 http", env: map[string]string{"LISTEN_ADDR": ":8080", "UPDATE_PROXY": "127.0.0.1:7890"}, want: []string{"UPDATE_PROXY 格式错误"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(env(tt.env))
			if err == nil {
				t.Fatal("期望出错，实际没有错误")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("错误 %q 中缺少 %q", err, w)
				}
			}
		})
	}
}

func TestLoadDesktop(t *testing.T) {
	c, err := Load(env(map[string]string{
		"LISTEN_ADDR": "127.0.0.1:43210", "CONTROLLER": "helper", "HELPER_SOCKET": "/tmp/h.sock",
		"DESKTOP": "true", "DESKTOP_TOKEN": "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Desktop || c.Controller != ControllerHelper || c.HelperSocket != "/tmp/h.sock" || len(c.DesktopToken) != 32 {
		t.Fatalf("%+v", c)
	}
	if _, err := Load(env(map[string]string{"LISTEN_ADDR": "[::1]:1", "DESKTOP": "true", "DESKTOP_TOKEN": "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"})); err != nil {
		t.Fatalf("IPv6 回环应允许：%v", err)
	}
}

func TestOverlay(t *testing.T) {
	// 更新服务只用到其中几项，不做整体校验（比如没有 LISTEN_ADDR 也能拿到配置）
	c := Overlay(func(k string) string {
		if k == "KERNELS_DIR" {
			return "/opt/kernels"
		}
		return ""
	})
	if c.KernelsDir != "/opt/kernels" || c.DataDir != "/var/lib/junction" || c.UpdateReportDir != "/run/junction/update" || c.ListenAddr != "" {
		t.Errorf("Overlay() = %+v", c)
	}
}
