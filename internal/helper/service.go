package helper

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/atomicfile"
)

// State 是 helper 持久化的状态：重启（含开机）后据此恢复内核，关闭系统代理时据此恢复原设置。
type State struct {
	Kernel    bool                    `json:"kernel"`
	ProxyPort int                     `json:"proxyPort,omitempty"`
	Saved     map[string]ServiceProxy `json:"saved,omitempty"`
}

type Service struct {
	UserDir   string            // 管理服务的内核目录（只读取）
	RunDir    string            // 内核运行目录（root 所有）
	StateFile string            // State 的保存位置
	Installed map[string]string // hashes 操作报告的已安装文件：名称 → 路径
	UID       int               // 允许调用的用户（root 也允许）
	Version   string
	Kernel    *Supervisor
	Proxy     SysProxy
	Log       *slog.Logger
	// PeerUID 读取 unix socket 对端的 uid；测试里替换。
	PeerUID func(*net.UnixConn) (int, error)

	mu    sync.Mutex // 一次只处理一个请求，状态文件的读改写不交错
	state State
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// Restore 读取状态文件；上次内核是开着的就重新同步并启动（开机、helper 被 launchd 重启时）。
func (s *Service) Restore() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.StateFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.state); err != nil {
		return fmt.Errorf("状态文件损坏：%w", err)
	}
	if s.state.Kernel {
		if _, err := Sync(s.UserDir, s.RunDir, s.UID); err != nil {
			return err
		}
		return s.Kernel.Start()
	}
	return nil
}

func (s *Service) save() error {
	data, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(s.StateFile, data, 0o600)
}

// GiveUp 在内核连续启动失败时调用：关掉系统代理，避免整机因代理端口不通而断网。
func (s *Service) GiveUp(lastErr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log().Error("内核连续启动失败，已放弃并关闭系统代理", "err", lastErr)
	if s.state.ProxyPort == 0 {
		return
	}
	if err := s.Proxy.Disable(context.Background(), s.state.Saved); err != nil {
		s.log().Error("关闭系统代理失败", "err", err)
		return
	}
	s.state.ProxyPort, s.state.Saved = 0, nil
	s.save()
}

func (s *Service) Serve(ctx context.Context, ln *net.UnixListener) error {
	go func() { <-ctx.Done(); ln.Close() }()
	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.serveConn(ctx, conn)
	}
}

func (s *Service) serveConn(ctx context.Context, conn *net.UnixConn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Minute))
	reply := func(r Response) { json.NewEncoder(conn).Encode(r) }
	uid, err := s.PeerUID(conn)
	// 先读完请求再回复：没读就关连接，客户端写请求时只会得到 broken pipe
	var req Request
	decErr := json.NewDecoder(bufio.NewReader(io.LimitReader(conn, 4096))).Decode(&req)
	if err != nil || (uid != s.UID && uid != 0) {
		s.log().Warn("拒绝了其他用户的请求", "uid", uid, "err", err)
		reply(Response{Error: "无权调用 Junction helper"})
		return
	}
	if decErr != nil {
		reply(Response{Error: "请求格式错误"})
		return
	}
	reply(s.Handle(ctx, req))
}

func (s *Service) Handle(ctx context.Context, req Request) Response {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(err error) Response { return Response{Error: err.Error()} }
	ok := Response{OK: "ok", Version: s.Version}
	switch req.Op {
	case OpStatus:
		st := s.Kernel.Status()
		ok.Kernel = &st
	case OpSync, OpStart, OpRestart:
		conf, err := Sync(s.UserDir, s.RunDir, s.UID)
		if err != nil {
			return fail(err)
		}
		ok.Config = conf
		switch req.Op {
		case OpStart:
			err = s.Kernel.Start()
		case OpRestart:
			err = s.Kernel.Restart()
		}
		if err != nil {
			return fail(err)
		}
		if req.Op != OpSync && !s.state.Kernel {
			s.state.Kernel = true
			if err := s.save(); err != nil {
				return fail(err)
			}
		}
	case OpStop:
		s.Kernel.Stop()
		s.state.Kernel = false
		if err := s.save(); err != nil {
			return fail(err)
		}
	case OpProxyOn:
		if req.Port < 1 || req.Port > 65535 {
			return fail(fmt.Errorf("代理端口无效：%d", req.Port))
		}
		saved, err := s.Proxy.Enable(ctx, req.Port, s.state.Saved)
		s.state.Saved = saved
		if err == nil {
			s.state.ProxyPort = req.Port
		}
		if serr := s.save(); err == nil {
			err = serr
		}
		if err != nil {
			return fail(fmt.Errorf("开启系统代理失败：%w", err))
		}
	case OpProxyOff:
		if err := s.Proxy.Disable(ctx, s.state.Saved); err != nil {
			return fail(fmt.Errorf("关闭系统代理失败：%w", err))
		}
		s.state.ProxyPort, s.state.Saved = 0, nil
		if err := s.save(); err != nil {
			return fail(err)
		}
	case OpProxyState:
		port, err := s.Proxy.Port(ctx)
		if err != nil {
			return fail(err)
		}
		ok.Proxy = &port
	case OpHashes:
		ok.Hashes = map[string]string{}
		for name, path := range s.Installed {
			h, err := FileSHA256(path)
			if err != nil {
				return fail(err)
			}
			ok.Hashes[name] = h
		}
	default:
		return fail(fmt.Errorf("不支持的操作：%q", req.Op))
	}
	return ok
}

func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
