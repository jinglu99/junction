package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/config"
	"github.com/jinglu99/junction/internal/controller"
	"github.com/jinglu99/junction/internal/export"
	"github.com/jinglu99/junction/internal/helper"
	"github.com/jinglu99/junction/internal/httpapi"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/kernelproxy"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/kernelupdate"
	"github.com/jinglu99/junction/internal/publicsrv"
	"github.com/jinglu99/junction/internal/release"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/subscription"
	"github.com/jinglu99/junction/internal/watchdog"
	"github.com/jinglu99/junction/internal/webui"
)

// KernelSecretKey 是内核 API secret 在 settings 表里的键；由 junction init 随机生成。
const KernelSecretKey = store.KernelSecretKey

func dbPath(cfg config.Config) string     { return filepath.Join(cfg.DataDir, "junction.db") }
func mihomoDir(cfg config.Config) string  { return filepath.Join(cfg.DataDir, "mihomo") }
func mihomoConf(cfg config.Config) string { return filepath.Join(mihomoDir(cfg), "config.yaml") }

// newHandler 组装管理端口：/api 和内嵌前端；pub 是订阅端口（可为 nil）。
func newHandler(ctx context.Context, cfg config.Config, st *store.Store, log *slog.Logger, pub *publicsrv.Service) (http.Handler, *httpapi.Server, error) {
	secret, err := st.Setting(ctx, KernelSecretKey)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, errors.New("尚未初始化：请先运行 junction init")
	}
	if err != nil {
		return nil, nil, err
	}
	u, err := url.Parse(cfg.KernelAPI)
	if err != nil {
		return nil, nil, fmt.Errorf("KERNEL_API 格式错误：%w", err)
	}
	client := &mihomo.Client{BaseURL: cfg.KernelAPI, Secret: secret}
	direct := directDialer(cfg)
	ruleFetcher := &subscription.Fetcher{Dialer: direct, Timeout: 30 * time.Second}
	ctl := newController(cfg)
	api := &httpapi.Server{
		Store: st,
		Applier: &apply.Applier{
			Store: st,
			Kernel: kernelAdapter(&mihomo.Adapter{
				Validator: mihomo.Validator{Bin: cfg.MihomoBin, DataDir: mihomoDir(cfg)},
				Client:    client,
			}, ctl),
			ConfigPath: mihomoConf(cfg),
			Render:     renderOptions(cfg, u, secret),
			NoTUN:      !cfg.TUNSupported,
			Download: func(ctx context.Context, rawURL string, via kernel.Dial) ([]byte, error) {
				return ruleFetcher.Download(ctx, rawURL, "clash.meta", via)
			},
		},
		Log:           log,
		KernelVersion: client.Version,
		MixedPort: func(ctx context.Context) (int, error) {
			rc, err := client.Configs(ctx)
			return rc.MixedPort, err
		},
		Dialer:     direct,
		ProbeURL:   cfg.ProbeURL,
		Watchdog:   newWatchdog(ctx, ctl, client, log),
		Controller: ctl,
		Kernels:    kernels.Dir{Root: cfg.KernelsDir},
		Releases:   newReleases(cfg),
		ReportDir:  cfg.UpdateReportDir,
		Connections: func(ctx context.Context) (int, error) {
			conns, err := client.Connections(ctx)
			return len(conns), err
		},
		Public: pub,
	}
	if h, ok := ctl.(*controller.Helper); ok {
		api.Desktop = h
	}
	if cfg.Desktop {
		// 桌面版只给本机用：不开订阅端口（红线 8 的公网入口只属于旁路由）
		api.DesktopToken, api.Public = cfg.DesktopToken, nil
	}
	api.PublicReserved = map[string]string{u.Port(): "内核 API 端口"}
	if _, port, err := net.SplitHostPort(cfg.ListenAddr); err == nil {
		api.PublicReserved[port] = "管理端口"
	}
	api.StartAutoUpdate(ctx, time.Minute)
	api.StartAutoRestart(ctx, 5*time.Second)
	api.StartAutoProbe(ctx, time.Minute)
	api.StartGroupTraffic(ctx, 2*time.Second, time.Minute)
	apiHandler := api.Handler()
	mux := http.NewServeMux()
	mux.Handle("/api/", apiHandler)
	mux.Handle("/sub/", apiHandler)
	mux.Handle("/kernel/", api.RequireLogin(http.StripPrefix("/kernel", kernelproxy.New(u, secret))))
	mux.Handle("/", webui.Handler())
	return mux, api, nil
}

// newWatchdog 定时探测内核 API；内核没有响应时再读内核服务的状态，用来区分“进程没在运行”和“进程在运行但不响应”。
func newWatchdog(ctx context.Context, ctl controller.KernelController, client *mihomo.Client, log *slog.Logger) *watchdog.Watchdog {
	wd := watchdog.New(client.Version)
	if ctl != nil {
		wd.Service = func(ctx context.Context) (watchdog.Service, error) {
			st, err := ctl.Status(ctx)
			return watchdog.Service{ActiveState: st.ActiveState, SubState: st.SubState, Restarts: st.Restarts}, err
		}
	}
	if log != nil {
		wd.OnChange = func(prev, cur watchdog.State) {
			if cur.Running {
				if prev.Failures > 0 {
					log.Info("内核已恢复响应", "downFor", time.Duration(cur.Since-prev.Since)*time.Millisecond)
				}
				return
			}
			log.Warn("内核没有响应", "err", cur.LastErr, "service", cur.Service)
		}
	}
	wd.Start(ctx)
	return wd
}

// newReleases 给两个内核各建一个官方发布源。访问 GitHub 先直连（绕开 TUN），连不上时显式经内核的代理端口
// （UPDATE_PROXY）再试；每个内核只有一个实例，取回来的版本列表在它里面缓存。
func newReleases(cfg config.Config) func(kernel.Name) *release.Source {
	direct := directDialer(cfg)
	transport := &http.Transport{DialContext: direct.DialContext, TLSHandshakeTimeout: 10 * time.Second}
	// 配置在启动时已经校验过，这里不会出错
	proxied, _ := kernelupdate.ProxyClient(cfg.UpdateProxy, direct.DialContext)
	sources := map[kernel.Name]*release.Source{}
	for _, k := range []kernel.Name{kernel.Mihomo, kernel.Singbox} {
		src := release.New(k, cfg.ReleaseAPIBase, cfg.ReleaseBase)
		src.Token, src.Platform, src.Client = cfg.GitHubToken, release.DefaultPlatform(), &http.Client{Transport: transport}
		src.Proxy = proxied
		sources[k] = src
	}
	return func(k kernel.Name) *release.Source { return sources[k] }
}

// newController 按部署模式给出控制内核的方式。
func newController(cfg config.Config) controller.KernelController {
	switch cfg.Controller {
	case config.ControllerSystemd:
		return controller.NewSystemd(cfg.KernelUnit)
	case config.ControllerS6:
		return controller.NewS6(cfg.S6ServiceDir)
	case config.ControllerCommand:
		return &controller.Command{Program: cfg.ControlCommand}
	case config.ControllerHelper:
		return &controller.Helper{Client: &helper.Client{Socket: cfg.HelperSocket}}
	}
	return nil
}

func serve(ctx context.Context, getenv func(string) string, stderr io.Writer) int {
	log := slog.New(slog.NewTextHandler(stderr, nil))
	cfg, err := config.Load(getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if cfg.Desktop {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go watchParent(ctx, cancel, os.Getppid, 2*time.Second)
	}
	st, err := store.Open(ctx, dbPath(cfg))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer st.Close()
	exports := &export.Manager{Store: st}
	// D61 之前经家里的导出链接沿用主规则，现在只能用独立规则：启动时转换一次
	if n, err := exports.ConvertLegacy(ctx); err != nil {
		log.Error("转换经家里的导出链接失败", "err", err)
	} else if n > 0 {
		log.Info("已把经家里的导出链接转换为独立规则", "count", n)
	}
	pub := &publicsrv.Service{
		Server:      &publicsrv.Server{Exports: exports, Bans: st, Log: log},
		FixedListen: cfg.PublicListenAddr,
	}
	defer pub.Close()
	bg, stopBg := context.WithCancel(ctx)
	h, api, err := newHandler(bg, cfg, st, log, pub)
	if err != nil {
		stopBg()
		fmt.Fprintln(stderr, err)
		return 1
	}
	// 退出时先停后台任务，等分组流量写完最后一批，再关数据库
	defer func() {
		stopBg()
		api.WaitGroupTraffic()
	}()
	exports.SubscriptionCache = api.Applier.Kernel.SubscriptionCache
	startHelperKernel(ctx, api, log)
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		fmt.Fprintf(stderr, "监听 %s 失败：%v\n", cfg.ListenAddr, err)
		return 1
	}
	if err := api.ApplyPublicAccess(ctx); err != nil {
		// 环境变量固定的订阅端口起不来是部署问题，直接退出；页面上设置的端口起不来不影响管理端口，到页面上改
		if cfg.PublicListenAddr != "" {
			ln.Close()
			fmt.Fprintln(stderr, err)
			return 1
		}
		log.Error("订阅端口没有启动", "err", err)
	} else if addr := pub.Addr(); addr != "" {
		log.Info("订阅端口已启动", "listen", addr)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Info("管理服务已启动", "listen", ln.Addr().String())
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
