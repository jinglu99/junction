// e2e-env 为页面级端到端测试启动完整环境：假服务器、真实 mihomo、真实 junction serve。
// 另开一个控制端口给 Playwright 用：POST /reset 重建数据并重启 junction；GET /probe 经代理访问假目标网站；
// POST /hold 经代理建立一条保持打开的连接，GET /hold 查询它是否还开着（用于连接页断开测试）；
// POST /kernel/stop 结束内核进程，POST /kernel/start 用同样的配置再启动（用于看门狗告警测试），
// POST /kernel/freeze 暂停内核进程（进程在但不响应，用于自动重启测试），GET /kernel/status 是内核服务的状态。
//
// 管理服务以 CONTROLLER=command、KERNEL_CONTROL_CMD=本程序 运行：带参数启动时是客户端模式，
// e2e-env restart 停掉内核再启动，e2e-env update <实例> 运行更新服务，管理服务把它当成“监管内核的服务”
// （看门狗的重启、内核在线更新都走这里）。
//
// 环境变量：MIHOMO_BIN、JUNCTION_BIN（必填），E2E_PORT（junction 端口，默认 4173），E2E_CONTROL_PORT（默认 4174）。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jinglu99/junction/test/e2e/harness"
)

type runner struct {
	env       *harness.Env
	mihomoBin string
	bin       string
	addr      string

	mu  sync.Mutex
	cmd *exec.Cmd

	held atomic.Bool
	// noTUN 为真时以 docker 部署的方式（TUN_SUPPORTED=false）启动 junction，由 /reset?tun=off 设置
	noTUN bool
	// desktop 为真时以桌面版的方式（DESKTOP=true，用 DesktopToken 认证）启动 junction，由 /reset?mode=desktop 设置
	desktop bool
}

// DesktopToken 是端到端测试里桌面版的 token（与 specs/helpers.ts 一致）。
const DesktopToken = "e2e-desktop-token-0123456789abcdef"

func (r *runner) start() error {
	logf, err := os.OpenFile(filepath.Join(r.env.Dir, "junction.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(r.bin, "serve")
	cmd.Env = append(os.Environ(),
		"LISTEN_ADDR="+r.addr,
		"DATA_DIR="+r.env.Dir,
		"KERNEL_API="+r.env.KernelAPI,
		"MIHOMO_BIN="+r.mihomoBin,
		"KERNELS_DIR="+r.env.KernelsDir,
		"UPDATE_REPORT_DIR="+r.env.ReportDir(),
		"RELEASE_API_BASE="+r.env.ReleaseAPI(),
		"RELEASE_DOWNLOAD_BASE=http://"+r.env.FakeAddr,
		"PROBE_URL="+r.env.ProbeURL,
		"CONTROLLER=command",
		"KERNEL_CONTROL_CMD="+self,
		"TUN_SUPPORTED="+strconv.FormatBool(!r.noTUN),
		"DESKTOP="+strconv.FormatBool(r.desktop),
		"DESKTOP_TOKEN="+DesktopToken,
	)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		return err
	}
	r.cmd = cmd
	for i := 0; i < 100; i++ {
		if resp, err := http.Get("http://" + r.addr + "/"); err == nil {
			resp.Body.Close()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("junction serve 没有启动，日志见 %s：%s", logf.Name(), tail(logf.Name()))
}

// tail 是日志文件的最后几行，启动失败时直接带上，省得去翻临时目录。
func tail(path string) string {
	b, _ := os.ReadFile(path)
	if len(b) > 2000 {
		b = b[len(b)-2000:]
	}
	return strings.TrimSpace(string(b))
}

func (r *runner) stop() {
	if r.cmd != nil {
		r.cmd.Process.Signal(syscall.SIGTERM)
		r.cmd.Wait()
		r.cmd = nil
	}
}

func (r *runner) reset(ctx context.Context, noTUN, desktop bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stop()
	r.noTUN, r.desktop = noTUN, desktop
	// 上一个用例可能更新过内核：恢复安装目录，内核在用别的版本时用回真实内核
	changed, err := r.env.ResetKernels()
	if err != nil {
		return err
	}
	if changed || r.env.KernelFrozen() {
		r.env.StopKernel()
	}
	// 上一个用例可能停掉了内核：应用初始配置要靠它，先拉起来
	if !r.env.KernelRunning() {
		if err := r.env.StartKernel(ctx, r.mihomoBin); err != nil {
			return err
		}
	}
	if err := r.env.Seed(ctx, r.mihomoBin); err != nil {
		return err
	}
	return r.start()
}

func (r *runner) probe(w http.ResponseWriter, _ *http.Request) {
	pu, _ := url.Parse("http://" + r.env.MixedAddr)
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}}
	resp, err := c.Get("http://" + r.env.FakeAddr + "/")
	out := map[string]any{"ok": false, "status": 0}
	if err == nil {
		out["status"] = resp.StatusCode
		out["ok"] = resp.StatusCode == http.StatusOK
		resp.Body.Close()
	}
	json.NewEncoder(w).Encode(out)
}

// hold 经 mixed 端口 CONNECT 到假服务器并发一个请求，然后保持连接空闲，直到被内核断开。
func (r *runner) hold(w http.ResponseWriter, _ *http.Request) {
	conn, err := net.DialTimeout("tcp", r.env.MixedAddr, 3*time.Second)
	if err == nil {
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", r.env.FakeAddr, r.env.FakeAddr)
		br := bufio.NewReader(conn)
		var resp *http.Response
		if resp, err = http.ReadResponse(br, nil); err == nil && resp.StatusCode == http.StatusOK {
			fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", r.env.FakeAddr)
			if resp, err = http.ReadResponse(br, nil); err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		} else if err == nil {
			err = fmt.Errorf("CONNECT 返回 %d", resp.StatusCode)
		}
		if err != nil {
			conn.Close()
		}
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	conn.SetDeadline(time.Time{})
	r.held.Store(true)
	go func() {
		io.Copy(io.Discard, conn)
		r.held.Store(false)
		conn.Close()
	}()
	json.NewEncoder(w).Encode(map[string]string{"local": conn.LocalAddr().String()})
}

func main() {
	if len(os.Args) > 1 {
		os.Exit(control(os.Args[1:]))
	}
	mihomoBin, bin := os.Getenv("MIHOMO_BIN"), os.Getenv("JUNCTION_BIN")
	if mihomoBin == "" || bin == "" {
		log.Fatal("需要设置 MIHOMO_BIN 和 JUNCTION_BIN，请用 make e2e 运行")
	}
	port, ctlPort := envOr("E2E_PORT", "4173"), envOr("E2E_CONTROL_PORT", "4174")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	env, err := harness.Start(ctx, mihomoBin)
	if err != nil {
		log.Fatal(err)
	}
	defer env.Close()
	// 内核和管理服务都经安装目录里的 current 链接用内核，校验与在线更新切换的是同一个
	mihomoBin = env.CurrentMihomo()
	r := &runner{env: env, mihomoBin: mihomoBin, bin: bin, addr: "127.0.0.1:" + port}
	if err := r.reset(ctx, false, false); err != nil {
		log.Fatal(err)
	}
	defer r.stop()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /reset", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		if err := r.reset(req.Context(), q.Get("tun") == "off", q.Get("mode") == "desktop"); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /probe", r.probe)
	mux.HandleFunc("POST /hold", r.hold)
	mux.HandleFunc("GET /hold", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]bool{"open": r.held.Load()})
	})
	mux.HandleFunc("POST /kernel/stop", func(w http.ResponseWriter, _ *http.Request) {
		r.env.StopKernel()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /kernel/freeze", func(w http.ResponseWriter, _ *http.Request) {
		if err := r.env.FreezeKernel(); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// 内核进程在（哪怕被暂停）时报 active running，像 systemd 那样；不在时不提供状态
	mux.HandleFunc("GET /kernel/status", func(w http.ResponseWriter, _ *http.Request) {
		if !r.env.KernelRunning() {
			http.Error(w, "内核没有在运行", http.StatusNotFound)
			return
		}
		fmt.Fprintln(w, "active running")
	})
	mux.HandleFunc("POST /kernel/start", func(w http.ResponseWriter, req *http.Request) {
		if err := r.env.StartKernel(req.Context(), r.mihomoBin); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /env", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"subOK": env.SubURL("ok"), "sub404": env.SubURL("404"), "subHTML": env.SubURL("html"), "nodeHits": env.NodeHits(), "ruleSetURL": env.RuleSetURL(), "testUrl": env.TestURL(), "dnsAddr": env.DNSAddr, "subRegions": env.SubRegionsURL(), "subRegionsMoved": env.SubRegionsMovedURL(), "kernelVersion": env.KernelVersion, "previousVersion": env.PreviousVersion,
		})
	})
	ctl := &http.Server{Addr: "127.0.0.1:" + ctlPort, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go ctl.ListenAndServe()
	log.Printf("端到端环境就绪：junction http://%s，控制端口 %s，数据目录 %s", r.addr, ctlPort, env.Dir)
	<-ctx.Done()
	ctl.Close()
}

// control 是客户端模式：restart 经控制端口停掉内核再启动；reload 无事可做（内核热加载不经过控制器）；
// update <实例> 代替 root 更新服务，直接运行 junction kernel-update（环境变量继承自管理服务）；
// status 打印内核服务的状态（进程在就是 active running，被暂停也一样，像 systemd 那样）。
func control(args []string) int {
	const base = "http://127.0.0.1:"
	switch verb := args[0]; verb {
	case "status":
		c := &http.Client{Timeout: 3 * time.Second}
		resp, err := c.Get(base + envOr("E2E_CONTROL_PORT", "4174") + "/kernel/status")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return 1
		}
		io.Copy(os.Stdout, resp.Body)
		return 0
	case "update":
		if len(args) != 2 {
			break
		}
		cmd := exec.Command(os.Getenv("JUNCTION_BIN"), "kernel-update", args[1])
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "reload":
		return 0
	case "restart":
		c := &http.Client{Timeout: 30 * time.Second}
		for _, path := range []string{"/kernel/stop", "/kernel/start"} {
			resp, err := c.Post(base+envOr("E2E_CONTROL_PORT", "4174")+path, "", nil)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				fmt.Fprintf(os.Stderr, "%s 返回 %d\n", path, resp.StatusCode)
				return 1
			}
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "用法：e2e-env [reload|restart|status|update <实例>]")
	return 2
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
