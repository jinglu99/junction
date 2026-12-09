package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"

	"github.com/jinglu99/junction/internal/helper"
	"github.com/jinglu99/junction/internal/probe"
)

type Config struct {
	ListenAddr       string
	PublicListenAddr string
	KernelAPI        string
	DataDir          string
	Controller       string
	KernelUnit       string
	ControlCommand   string // CONTROLLER=command 时控制内核的命令
	MihomoBin        string
	SingboxBin       string
	ProbeURL         string // 出口地区探测地址
	KernelsDir       string // 已安装内核版本的目录
	ReleaseAPIBase   string // 内核官方发布信息的接口前缀
	ReleaseBase      string // 内核发布文件的下载前缀
	GitHubToken      string // 可选，提高 GitHub 接口的调用额度
	UpdateReportDir  string // 更新服务写结果报告的目录（管理服务读）
	UpdateProxy      string // 更新服务经代理下载内核时用的代理地址（内核的代理端口）
	S6ServiceDir     string // CONTROLLER=s6 时 s6 的服务目录（内含 kernel、kernel-update）
	TUNSupported     bool   // 部署方式能否建 TUN（docker 模式为 false，决策 D43）
	HelperSocket     string // CONTROLLER=helper 时桌面版 root helper 的 unix socket
	Desktop          bool   // 桌面版（macOS，由 App 拉起）：只监听本机、用 DesktopToken 认证、隐藏旁路由专属功能
	DesktopToken     string // 桌面版 App 生成的随机 token，代替密码登录

	tunErr     error
	desktopErr error
}

const (
	ControllerSystemd = "systemd"
	ControllerS6      = "s6"
	ControllerCommand = "command"
	ControllerHelper  = "helper"

	minDesktopToken = 32
)

// 默认值按 native 模式（docs/development/build-deploy.md「native 模式」「环境变量」）；docker 模式由 compose 显式设置。
func defaults() Config {
	return Config{
		KernelAPI:       "http://127.0.0.1:9090",
		DataDir:         "/var/lib/junction",
		Controller:      ControllerSystemd,
		KernelUnit:      "junction-kernel.service",
		MihomoBin:       "/usr/local/lib/junction/kernels/mihomo/current/mihomo",
		SingboxBin:      "/usr/local/lib/junction/kernels/sing-box/current/sing-box",
		ProbeURL:        probe.DefaultURL,
		KernelsDir:      "/usr/local/lib/junction/kernels",
		ReleaseAPIBase:  "https://api.github.com",
		ReleaseBase:     "https://github.com",
		UpdateReportDir: "/run/junction/update",
		UpdateProxy:     "http://127.0.0.1:7890",
		S6ServiceDir:    "/run/service",
		TUNSupported:    true,
		HelperSocket:    helper.DefaultLayout().Socket,
	}
}

// Load 从环境变量读取配置并校验；getenv 通常传 os.Getenv。
func Load(getenv func(string) string) (Config, error) {
	c := Overlay(getenv)
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Overlay 在默认值上应用环境变量，不做校验：更新服务（root）只要其中几项，各自校验。
func Overlay(getenv func(string) string) Config {
	c := defaults()
	set := func(dst *string, key string) {
		if v := getenv(key); v != "" {
			*dst = v
		}
	}
	set(&c.ListenAddr, "LISTEN_ADDR")
	set(&c.PublicListenAddr, "PUBLIC_LISTEN_ADDR")
	set(&c.KernelAPI, "KERNEL_API")
	set(&c.DataDir, "DATA_DIR")
	set(&c.Controller, "CONTROLLER")
	set(&c.KernelUnit, "KERNEL_UNIT")
	set(&c.ControlCommand, "KERNEL_CONTROL_CMD")
	set(&c.MihomoBin, "MIHOMO_BIN")
	set(&c.SingboxBin, "SINGBOX_BIN")
	set(&c.ProbeURL, "PROBE_URL")
	set(&c.KernelsDir, "KERNELS_DIR")
	set(&c.ReleaseAPIBase, "RELEASE_API_BASE")
	set(&c.ReleaseBase, "RELEASE_DOWNLOAD_BASE")
	set(&c.GitHubToken, "GITHUB_TOKEN")
	set(&c.UpdateReportDir, "UPDATE_REPORT_DIR")
	set(&c.UpdateProxy, "UPDATE_PROXY")
	set(&c.S6ServiceDir, "S6_SERVICE_DIR")
	set(&c.HelperSocket, "HELPER_SOCKET")
	set(&c.DesktopToken, "DESKTOP_TOKEN")
	if v := getenv("DESKTOP"); v != "" {
		c.Desktop, c.desktopErr = strconv.ParseBool(v)
		if c.desktopErr != nil {
			c.desktopErr = fmt.Errorf("DESKTOP 取值错误：%q，只能是 true 或 false", v)
		}
	}
	if v := getenv("TUN_SUPPORTED"); v != "" {
		c.TUNSupported, c.tunErr = strconv.ParseBool(v)
		if c.tunErr != nil {
			c.tunErr = fmt.Errorf("TUN_SUPPORTED 取值错误：%q，只能是 true 或 false", v)
		}
	}
	return c
}

func (c Config) validate() error {
	var errs []error
	if c.ListenAddr == "" {
		errs = append(errs, errors.New("缺少 LISTEN_ADDR：请填写管理端口的局域网监听地址，例如 192.168.1.10:8080"))
	} else if err := checkHostPort(c.ListenAddr); err != nil {
		errs = append(errs, fmt.Errorf("LISTEN_ADDR 格式错误：%w", err))
	}
	if c.PublicListenAddr != "" {
		if err := checkHostPort(c.PublicListenAddr); err != nil {
			errs = append(errs, fmt.Errorf("PUBLIC_LISTEN_ADDR 格式错误：%w", err))
		}
	}
	if u, err := url.Parse(c.KernelAPI); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, fmt.Errorf("KERNEL_API 格式错误：%q 不是 http(s) 地址", c.KernelAPI))
	}
	if u, err := url.Parse(c.ProbeURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, fmt.Errorf("PROBE_URL 格式错误：%q 不是 http(s) 地址", c.ProbeURL))
	}
	if !filepath.IsAbs(c.DataDir) {
		errs = append(errs, fmt.Errorf("DATA_DIR 必须是绝对路径：%q", c.DataDir))
	}
	if !filepath.IsAbs(c.KernelsDir) {
		errs = append(errs, fmt.Errorf("KERNELS_DIR 必须是绝对路径：%q", c.KernelsDir))
	}
	if c.tunErr != nil {
		errs = append(errs, c.tunErr)
	}
	if !filepath.IsAbs(c.S6ServiceDir) {
		errs = append(errs, fmt.Errorf("S6_SERVICE_DIR 必须是绝对路径：%q", c.S6ServiceDir))
	}
	if !filepath.IsAbs(c.UpdateReportDir) {
		errs = append(errs, fmt.Errorf("UPDATE_REPORT_DIR 必须是绝对路径：%q", c.UpdateReportDir))
	}
	for name, v := range map[string]string{"RELEASE_API_BASE": c.ReleaseAPIBase, "RELEASE_DOWNLOAD_BASE": c.ReleaseBase, "UPDATE_PROXY": c.UpdateProxy} {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s 格式错误：%q 不是 http(s) 地址", name, v))
		}
	}
	switch c.Controller {
	case ControllerSystemd, ControllerS6:
	case ControllerHelper:
		if !filepath.IsAbs(c.HelperSocket) {
			errs = append(errs, fmt.Errorf("HELPER_SOCKET 必须是绝对路径：%q", c.HelperSocket))
		}
	case ControllerCommand:
		if !filepath.IsAbs(c.ControlCommand) {
			errs = append(errs, fmt.Errorf("CONTROLLER=command 时 KERNEL_CONTROL_CMD 必须是命令的绝对路径：%q", c.ControlCommand))
		}
	default:
		errs = append(errs, fmt.Errorf("CONTROLLER 取值错误：%q，只能是 systemd、s6、command 或 helper", c.Controller))
	}
	if c.desktopErr != nil {
		errs = append(errs, c.desktopErr)
	}
	if c.Desktop {
		errs = append(errs, c.validateDesktop()...)
	}
	if !filepath.IsAbs(c.MihomoBin) {
		errs = append(errs, fmt.Errorf("MIHOMO_BIN 必须是绝对路径：%q", c.MihomoBin))
	}
	if !filepath.IsAbs(c.SingboxBin) {
		errs = append(errs, fmt.Errorf("SINGBOX_BIN 必须是绝对路径：%q", c.SingboxBin))
	}
	return errors.Join(errs...)
}

// 桌面版的管理端口只给本机 App 用，没有密码，全靠 token。
func (c Config) validateDesktop() []error {
	var errs []error
	if len(c.DesktopToken) < minDesktopToken {
		errs = append(errs, fmt.Errorf("DESKTOP=true 时 DESKTOP_TOKEN 至少 %d 个字符", minDesktopToken))
	}
	if host, _, err := net.SplitHostPort(c.ListenAddr); err == nil {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			errs = append(errs, fmt.Errorf("DESKTOP=true 时 LISTEN_ADDR 只能监听本机回环地址：%q", c.ListenAddr))
		}
	}
	if c.PublicListenAddr != "" {
		errs = append(errs, errors.New("桌面版不提供订阅端口，不能设置 PUBLIC_LISTEN_ADDR"))
	}
	return errs
}

func checkHostPort(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%q 应为 地址:端口", addr)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%q 端口无效", addr)
	}
	return nil
}
