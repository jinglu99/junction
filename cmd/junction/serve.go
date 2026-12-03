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
	"github.com/jinglu99/junction/internal/dialer"
	"github.com/jinglu99/junction/internal/export"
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

// newHandler 组装管理端口：/api 和内嵌前端。
func newHandler(ctx context.Context, cfg config.Config, st *store.Store, log *slog.Logger) (http.Handler, error) {
	secret, err := st.Setting(ctx, KernelSecretKey)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errors.New("尚未初始化：请先运行 junction init")
	}
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(cfg.KernelAPI)
	if err != nil {
		return nil, fmt.Errorf("KERNEL_API 格式错误：%w", err)
	}
	client := &mihomo.Client{BaseURL: cfg.KernelAPI, Secret: secret}
	ruleFetcher := &subscription.Fetcher{Dialer: dialer.Direct(), Timeout: 30 * time.Second}
	api := &httpapi.Server{
		Store: st,
		Applier: &apply.Applier{
			Store: st,
			Kernel: &mihomo.Adapter{
				Validator: mihomo.Validator{Bin: cfg.MihomoBin, DataDir: mihomoDir(cfg)},
				Client:    client,
			},
			ConfigPath: mihomoConf(cfg),
			Render:     kernel.RenderOptions{Controller: u.Host, Secret: secret, ManagerUID: os.Getuid()},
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
		Dialer:     dialer.Direct(),
		ProbeURL:   cfg.ProbeURL,
		Watchdog:   newWatchdog(ctx, cfg, client, log),
		Controller: newController(cfg),
		Kernels:    kernels.Dir{Root: cfg.KernelsDir},
		Releases:   newReleases(cfg),
		ReportDir:  cfg.UpdateReportDir,
		Connections: func(ctx context.Context) (int, error) {
			conns, err := client.Connections(ctx)
			return len(conns), err
		},
	}
	api.StartAutoUpdate(ctx, time.Minute)
	api.StartAutoRestart(ctx, 5*time.Second)
	api.StartAutoProbe(ctx, time.Minute)
	apiHandler := api.Handler()
	mux := http.NewServeMux()
	mux.Handle("/api/", apiHandler)
	mux.Handle("/sub/", apiHandler)
	mux.Handle("/kernel/", api.RequireLogin(http.StripPrefix("/kernel", kernelproxy.New(u, secret))))
	mux.Handle("/", webui.Handler())
	return mux, nil
}

// newWatchdog 定时探测内核 API；内核没有响应时再读内核服务的状态，用来区分“进程没在运行”和“进程在运行但不响应”。
func newWatchdog(ctx context.Context, cfg config.Config, client *mihomo.Client, log *slog.Logger) *watchdog.Watchdog {
	wd := watchdog.New(client.Version)
	if ctl := newController(cfg); ctl != nil {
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
	transport := &http.Transport{DialContext: dialer.Direct().DialContext, TLSHandshakeTimeout: 10 * time.Second}
	// 配置在启动时已经校验过，这里不会出错
	proxied, _ := kernelupdate.ProxyClient(cfg.UpdateProxy, dialer.Direct().DialContext)
	sources := map[kernel.Name]*release.Source{}
	for _, k := range []kernel.Name{kernel.Mihomo, kernel.Singbox} {
		src := release.New(k, cfg.ReleaseAPIBase, cfg.ReleaseBase)
		src.Token, src.Platform, src.Client = cfg.GitHubToken, release.DefaultPlatform(), &http.Client{Transport: transport}
		src.Proxy = proxied
		sources[k] = src
	}
	return func(k kernel.Name) *release.Source { return sources[k] }
}

// newController 按部署模式给出控制内核的方式；s6 随 docker 部署（M8）接入，在那之前为 nil。
func newController(cfg config.Config) controller.KernelController {
	switch cfg.Controller {
	case config.ControllerSystemd:
		return controller.NewSystemd(cfg.KernelUnit)
	case config.ControllerCommand:
		return &controller.Command{Program: cfg.ControlCommand}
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
	st, err := store.Open(ctx, dbPath(cfg))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer st.Close()
	h, err := newHandler(ctx, cfg, st, log)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		fmt.Fprintf(stderr, "监听 %s 失败：%v\n", cfg.ListenAddr, err)
		return 1
	}
	type listener struct {
		name string
		ln   net.Listener
		srv  *http.Server
	}
	run := []listener{{"管理服务已启动", ln, &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}}}
	if cfg.PublicListenAddr != "" {
		pln, err := net.Listen("tcp", cfg.PublicListenAddr)
		if err != nil {
			ln.Close()
			fmt.Fprintf(stderr, "监听订阅端口 %s 失败：%v\n", cfg.PublicListenAddr, err)
			return 1
		}
		pub := &publicsrv.Server{Exports: &export.Manager{Store: st}, Bans: st, Log: log}
		run = append(run, listener{"订阅端口已启动", pln, &http.Server{Handler: pub, ReadHeaderTimeout: 10 * time.Second}})
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		shut, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		for _, x := range run {
			x.srv.Shutdown(shut)
		}
	}()
	errc := make(chan error, len(run))
	for _, x := range run {
		log.Info(x.name, "listen", x.ln.Addr().String())
		go func() { errc <- x.srv.Serve(x.ln) }()
	}
	code := 0
	for range run {
		if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(stderr, err)
			code = 1
			cancel()
		}
	}
	return code
}
