// Package helper 是桌面版（macOS）以 root 运行的守护进程：托管内核进程、设置系统代理。
// 管理服务（普通用户）经本机 unix socket 调用它；每个连接只处理一个请求，只接受白名单里的操作，
// 并校验对端 uid 是安装时登记的用户。参数只有端口号，路径全部在安装时固定（决策 D53）。
package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

const (
	OpStatus     = "status"
	OpStart      = "start"   // 同步配置后启动内核（已在运行则只同步）
	OpStop       = "stop"    // 停止内核，不再自动拉起
	OpRestart    = "restart" // 同步配置后重启内核
	OpSync       = "sync"    // 把管理服务写好的配置与订阅 / 规则集缓存复制到内核运行目录
	OpProxyOn    = "proxy-on"
	OpProxyOff   = "proxy-off"
	OpProxyState = "proxy-state"
	OpHashes     = "hashes" // 已安装的 helper 与内核的 sha256（壳据此判断升级后是否要重新安装）
)

type Request struct {
	Op   string `json:"op"`
	Port int    `json:"port,omitempty"` // proxy-on：内核的 mixed-port
}

type KernelStatus struct {
	ActiveState string `json:"activeState"` // active | activating | inactive | failed
	PID         int    `json:"pid,omitempty"`
	Restarts    uint32 `json:"restarts"`
	LastErr     string `json:"lastErr,omitempty"`
}

type Response struct {
	OK      string            `json:"ok,omitempty"` // 成功时为 "ok"
	Error   string            `json:"error,omitempty"`
	Kernel  *KernelStatus     `json:"kernel,omitempty"`
	Config  string            `json:"config,omitempty"` // sync / start：内核读取的配置文件路径
	Proxy   *int              `json:"proxy,omitempty"`  // proxy-state：系统代理指向的端口，0 表示没开
	Hashes  map[string]string `json:"hashes,omitempty"`
	Version string            `json:"version,omitempty"`
}

// Client 是管理服务和壳调用 helper 的客户端。
type Client struct {
	Socket  string
	Timeout time.Duration // 默认 30 秒（启动内核要等它就绪）
}

var ErrUnavailable = errors.New("helper 没有运行")

func (c *Client) Call(ctx context.Context, req Request) (Response, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return Response{}, fmt.Errorf("%w：%v", ErrUnavailable, err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, fmt.Errorf("发送请求给 helper：%w", err)
	}
	var resp Response
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&resp); err != nil {
		return Response{}, fmt.Errorf("读取 helper 的应答：%w", err)
	}
	if resp.Error != "" {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}
