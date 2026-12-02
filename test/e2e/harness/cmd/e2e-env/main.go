// e2e-env 为页面级端到端测试启动完整环境：假服务器、真实 mihomo、真实 junction serve。
// 另开一个控制端口给 Playwright 用：POST /reset 重建数据并重启 junction；GET /probe 经代理访问假目标网站。
//
// 环境变量：MIHOMO_BIN、JUNCTION_BIN（必填），E2E_PORT（junction 端口，默认 4173），E2E_CONTROL_PORT（默认 4174）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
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
}

func (r *runner) start() error {
	logf, err := os.OpenFile(filepath.Join(r.env.Dir, "junction.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	cmd := exec.Command(r.bin, "serve")
	cmd.Env = append(os.Environ(),
		"LISTEN_ADDR="+r.addr,
		"DATA_DIR="+r.env.Dir,
		"KERNEL_API="+r.env.KernelAPI,
		"MIHOMO_BIN="+r.mihomoBin,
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
	return fmt.Errorf("junction serve 没有启动，日志见 %s", logf.Name())
}

func (r *runner) stop() {
	if r.cmd != nil {
		r.cmd.Process.Signal(syscall.SIGTERM)
		r.cmd.Wait()
		r.cmd = nil
	}
}

func (r *runner) reset(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stop()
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

func main() {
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
	r := &runner{env: env, mihomoBin: mihomoBin, bin: bin, addr: "127.0.0.1:" + port}
	if err := r.reset(ctx); err != nil {
		log.Fatal(err)
	}
	defer r.stop()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /reset", func(w http.ResponseWriter, req *http.Request) {
		if err := r.reset(req.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /probe", r.probe)
	mux.HandleFunc("GET /env", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"subOK": env.SubURL("ok"), "sub404": env.SubURL("404"), "subHTML": env.SubURL("html"), "nodeHits": env.NodeHits(), "ruleSetURL": env.RuleSetURL(),
		})
	})
	ctl := &http.Server{Addr: "127.0.0.1:" + ctlPort, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go ctl.ListenAndServe()
	log.Printf("端到端环境就绪：junction http://%s，控制端口 %s，数据目录 %s", r.addr, ctlPort, env.Dir)
	<-ctx.Done()
	ctl.Close()
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
