package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
)

type Config struct {
	ListenAddr       string
	PublicListenAddr string
	KernelAPI        string
	DataDir          string
	Controller       string
	KernelUnit       string
	MihomoBin        string
	SingboxBin       string
}

const (
	ControllerSystemd = "systemd"
	ControllerS6      = "s6"
)

// 默认值按 native 模式（开发文档 8.3、8.5 节）；docker 模式由 compose 显式设置。
func defaults() Config {
	return Config{
		KernelAPI:  "http://127.0.0.1:9090",
		DataDir:    "/var/lib/junction",
		Controller: ControllerSystemd,
		KernelUnit: "junction-kernel.service",
		MihomoBin:  "/usr/local/lib/junction/kernels/mihomo/current/mihomo",
		SingboxBin: "/usr/local/lib/junction/kernels/sing-box/current/sing-box",
	}
}

// Load 从环境变量读取配置；getenv 通常传 os.Getenv。
func Load(getenv func(string) string) (Config, error) {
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
	set(&c.MihomoBin, "MIHOMO_BIN")
	set(&c.SingboxBin, "SINGBOX_BIN")

	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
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
	if !filepath.IsAbs(c.DataDir) {
		errs = append(errs, fmt.Errorf("DATA_DIR 必须是绝对路径：%q", c.DataDir))
	}
	switch c.Controller {
	case ControllerSystemd, ControllerS6:
	default:
		errs = append(errs, fmt.Errorf("CONTROLLER 取值错误：%q，只能是 systemd 或 s6", c.Controller))
	}
	if !filepath.IsAbs(c.MihomoBin) {
		errs = append(errs, fmt.Errorf("MIHOMO_BIN 必须是绝对路径：%q", c.MihomoBin))
	}
	if !filepath.IsAbs(c.SingboxBin) {
		errs = append(errs, fmt.Errorf("SINGBOX_BIN 必须是绝对路径：%q", c.SingboxBin))
	}
	return errors.Join(errs...)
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
