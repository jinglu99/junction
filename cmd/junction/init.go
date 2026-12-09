package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/atomicfile"
	"github.com/jinglu99/junction/internal/config"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// defaultSnapshot 是首次初始化的工作副本：全部直连（决策 D8），TUN 默认关闭、DNS 先用国内 DoH（决策 D34）。
// 不能建 TUN 的部署（docker）只提供代理端口，DNS 只在本机监听，不占宿主机的 53 端口（决策 D48）。
// 桌面版只给本机用：不开放局域网、DNS 只在本机监听，TUN 不用 Linux 专属的 auto-redirect（决策 D53）。
func defaultSnapshot(cfg config.Config) model.Snapshot {
	s := model.Snapshot{
		Rules: []model.Rule{{ID: "rule_match", Order: 1, Type: model.RuleMatch, Target: model.Direct, Enabled: true}},
		BaseSettings: model.BaseSettings{
			MixedPort: 7890,
			AllowLAN:  true,
			LogLevel:  "info",
			DNS: model.DNS{
				Listen:               "0.0.0.0:53",
				Mode:                 "fake-ip",
				FakeIPRange:          "198.18.0.1/16",
				FakeIPFilter:         []string{"+.lan", "+.local"},
				Nameservers:          []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
				BootstrapNameservers: []string{"223.5.5.5", "119.29.29.29"},
			},
			TUN: model.TUN{Stack: "mixed", AutoRoute: true, AutoRedirect: true, DNSHijack: []string{"any:53", "tcp://any:53"}},
		},
	}
	if !cfg.TUNSupported || cfg.Desktop {
		s.BaseSettings.DNS.Listen = "127.0.0.1:1053"
	}
	if cfg.Desktop {
		s.BaseSettings.AllowLAN = false
		s.BaseSettings.TUN.AutoRedirect = false
	}
	return s
}

// offlineKernel 在内核启动之前使用：只渲染和校验，不热加载。
type offlineKernel struct{ *mihomo.Adapter }

func (offlineKernel) Apply(context.Context, string) error { return nil }

// initialize 准备数据目录，供内核和管理服务启动；可重复执行。
// 数据库为空：生成内核 secret、写入初始工作副本、渲染校验后写配置并记为版本 #1。
// 已有已应用版本：配置文件丢失时按该版本重写；内容不一致只提示，不覆盖。
func initialize(ctx context.Context, cfg config.Config, validator mihomo.Validator, out io.Writer) error {
	// 订阅 / 规则集缓存目录由管理服务预先建好：内核（root）在里面写缓存，管理服务应用时能原子替换。
	for _, d := range []string{mihomoDir(cfg), filepath.Join(mihomoDir(cfg), "providers", "proxy"), filepath.Join(mihomoDir(cfg), "providers", "rule")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("创建数据目录：%w", err)
		}
	}
	// sing-box 的数据目录现在就建好：更新服务的单元把它列为可写路径，路径必须事先存在
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "singbox"), 0o700); err != nil {
		return fmt.Errorf("创建数据目录：%w", err)
	}
	if err := ensureFile(filepath.Join(cfg.DataDir, "kernel.active"), []byte("mihomo\n")); err != nil {
		return err
	}
	st, err := store.Open(ctx, dbPath(cfg))
	if err != nil {
		return err
	}
	defer st.Close()

	secret, err := st.Setting(ctx, KernelSecretKey)
	if errors.Is(err, store.ErrNotFound) {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		secret = hex.EncodeToString(b)
		if err := st.SetSetting(ctx, KernelSecretKey, secret); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	if _, err := st.Working(ctx); errors.Is(err, store.ErrNotFound) {
		if _, err := st.SaveWorking(ctx, defaultSnapshot(cfg), 0); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	stt, err := st.State(ctx)
	if errors.Is(err, store.ErrNotFound) {
		u, err := url.Parse(cfg.KernelAPI)
		if err != nil {
			return fmt.Errorf("KERNEL_API 格式错误：%w", err)
		}
		a := &apply.Applier{
			Store:      st,
			Kernel:     offlineKernel{&mihomo.Adapter{Validator: validator}},
			ConfigPath: mihomoConf(cfg),
			Render:     renderOptions(cfg, u, secret),
			NoTUN:      !cfg.TUNSupported,
		}
		res, err := a.Apply(ctx, "初始化", nil)
		if err != nil {
			return fmt.Errorf("生成初始配置失败：%w", err)
		}
		fmt.Fprintf(out, "已初始化：生成内核 secret 和初始配置（版本 #%d）\n", res.Revision.ID)
		return nil
	}
	if err != nil {
		return err
	}

	rev, err := st.Revision(ctx, stt.AppliedRevisionID)
	if err != nil {
		return err
	}
	if !cfg.TUNSupported && rev.Snapshot.BaseSettings.TUN.Enable {
		return fmt.Errorf("已应用的配置（版本 #%d）开着 TUN，docker 部署不支持 TUN：请先在原来的 native 部署上关闭 TUN 并应用，再把数据目录迁移过来", rev.ID)
	}
	disk, err := os.ReadFile(mihomoConf(cfg))
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := atomicfile.WriteFile(mihomoConf(cfg), []byte(rev.RenderedConfig), 0o600); err != nil {
			return fmt.Errorf("重写配置文件：%w", err)
		}
		fmt.Fprintf(out, "配置文件丢失，已按已应用版本 #%d 重写\n", rev.ID)
	case err != nil:
		return fmt.Errorf("读取配置文件：%w", err)
	case !bytes.Equal(disk, []byte(rev.RenderedConfig)):
		fmt.Fprintf(out, "警告：%s 与已应用版本 #%d 不一致（可能被手动修改过），未覆盖；在网页上应用一次即可恢复为由 Junction 管理的配置\n", mihomoConf(cfg), rev.ID)
	}
	return nil
}

// renderOptions 是写给本机内核的渲染参数；桌面版（helper 托管内核）不写 Linux 专属的 TUN 项。
func renderOptions(cfg config.Config, kernelAPI *url.URL, secret string) kernel.RenderOptions {
	return kernel.RenderOptions{Controller: kernelAPI.Host, Secret: secret, ManagerUID: os.Getuid(), Desktop: cfg.Controller == config.ControllerHelper}
}

func ensureFile(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicfile.WriteFile(path, data, 0o600)
}

func runInit(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	v := mihomo.Validator{Bin: cfg.MihomoBin, DataDir: mihomoDir(cfg)}
	if err := initialize(ctx, cfg, v, stdout); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
