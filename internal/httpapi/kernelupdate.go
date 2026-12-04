package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/kernelupdate"
	"github.com/jinglu99/junction/internal/store"
)

const (
	defaultHealthTimeout = 30 * time.Second
	listKernelUpdates    = 20
)

type kernelUpdateReq struct {
	Kernel   string `json:"kernel"`  // 默认是当前内核
	Version  string `json:"version"` // 发布标签（更新）或已安装的版本（切回）
	ViaProxy bool   `json:"viaProxy"`
}

// kernelUpdate 把内核更新到指定版本：以事件流推送步骤（event: step），最后是结果（event: result）。
func (s *Server) kernelUpdate(w http.ResponseWriter, r *http.Request) {
	s.runKernelUpdate(w, r, false)
}

// kernelRollback 切回一个已安装的版本，流程与更新相同，只是不用下载。
func (s *Server) kernelRollback(w http.ResponseWriter, r *http.Request) {
	s.runKernelUpdate(w, r, true)
}

func (s *Server) runKernelUpdate(w http.ResponseWriter, r *http.Request, rollback bool) {
	var body kernelUpdateReq
	if !decode(w, r, &body) {
		return
	}
	if s.Controller == nil {
		writeError(w, http.StatusUnprocessableEntity, "unsupported", "当前环境没有监管内核的服务，不能在线更新内核", nil)
		return
	}
	active := s.Applier.Kernel.Name()
	k := active
	if body.Kernel != "" {
		k = kernel.Name(body.Kernel)
	}
	if rollback {
		body.ViaProxy = false
	}
	if _, err := kernelupdate.Parse(kernelupdate.Instance(k, body.Version, body.ViaProxy)); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "内核或版本号不合法："+err.Error(), nil)
		return
	}
	switch to := kernels.DirVersion(k, body.Version); {
	case to == s.Kernels.Current(k):
		writeError(w, http.StatusUnprocessableEntity, "invalid", "已经在用 "+to+" 了", nil)
		return
	case rollback && !s.Kernels.Installed(k, body.Version):
		writeError(w, http.StatusUnprocessableEntity, "invalid", to+" 没有安装，不能切回；请从可用版本里更新到它", nil)
		return
	}
	if !body.ViaProxy && !rollback {
		if p, err := s.updatePolicy(r.Context()); err == nil {
			body.ViaProxy = p.ViaProxy
		}
	}
	if !s.updating.TryLock() {
		writeError(w, http.StatusLocked, "locked", "正在更新内核，请等这一次完成", nil)
		return
	}
	// 解锁之后再让自动更新重新检查：手动更新过，原来的“新版本”可能已经不新了
	defer s.recheckAutoUpdate(r.Context())
	defer s.updating.Unlock()

	up := s.updater(store.SourceManual)
	stream := newEventStream(w)
	// 页面断开也要把这次更新做完：停在重启和回滚中间，内核可能就起不来了
	ctx := context.WithoutCancel(r.Context())
	out := up.Update(ctx, k, body.Version, body.ViaProxy, k == active, func(e kernelupdate.Event) { stream.send("step", e) })
	if s.Watchdog != nil {
		s.Watchdog.Check(ctx)
	}
	if s.Log != nil {
		s.Log.Info("内核更新", "kernel", k, "from", out.From, "to", out.To, "result", out.Result, "message", out.Message)
	}
	stream.send("result", out)
}

func (s *Server) updater(source string) *kernelupdate.Updater {
	return &kernelupdate.Updater{Controller: s.Controller, Kernels: s.Kernels, ReportDir: s.ReportDir, History: s.Store,
		Now: s.now, Health: s.kernelHealth, Source: source}
}

func (s *Server) recheckAutoUpdate(ctx context.Context) {
	if s.autoUpdate != nil {
		s.autoUpdate.Recheck()
		s.autoUpdate.Kick(ctx)
	}
}

// kernelUpdates 返回最近的更新历史（新的在前）。
func (s *Server) kernelUpdates(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.KernelUpdates(r.Context(), listKernelUpdates)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// wrongVersionError 表示内核已经起来了，但跑的不是要的版本：再等也不会变，不用等到超时。
type wrongVersionError struct{ got, want string }

func (e *wrongVersionError) Error() string {
	return fmt.Sprintf("内核报的版本是 %s，不是 %s", e.got, e.want)
}

// kernelHealth 在内核重启后等它恢复：API 读得到版本、版本是 want、代理端口连得上。HealthTimeout（默认 30 秒）内不通过算失败。
func (s *Server) kernelHealth(ctx context.Context, _ kernel.Name, want string) error {
	timeout := s.HealthTimeout
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		err := s.healthOnce(ctx, want)
		var wrong *wrongVersionError
		if err == nil || errors.As(err, &wrong) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s 内没有恢复：%v", timeout, err)
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (s *Server) healthOnce(ctx context.Context, want string) error {
	if s.KernelVersion == nil || s.MixedPort == nil || s.Dialer == nil {
		return errors.New("这个环境读不到内核的状态")
	}
	got, err := s.KernelVersion(ctx)
	if err != nil {
		return fmt.Errorf("内核 API 没有响应：%w", err)
	}
	// sing-box 的版本目录不带 v，内核报的可能带
	if strings.TrimPrefix(got, "v") != strings.TrimPrefix(want, "v") {
		return &wrongVersionError{got, want}
	}
	port, err := s.MixedPort(ctx)
	if err != nil {
		return fmt.Errorf("读不到代理端口：%w", err)
	}
	if port <= 0 {
		return errors.New("内核没有开代理端口")
	}
	dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := s.Dialer.DialContext(dctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("代理端口 %d 连不上：%w", port, err)
	}
	conn.Close()
	return nil
}
