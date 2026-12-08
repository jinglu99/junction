package mihomo

import (
	"bytes"
	"cmp"
	"net/url"
	"time"

	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/jinglu99/junction/internal/kernel"
)

// Client 调用本机 mihomo 的 Clash 兼容 API（只监听 127.0.0.1，不经 TUN）。
type Client struct {
	BaseURL string // 如 http://127.0.0.1:9090
	Secret  string
	HTTP    *http.Client
}

func (c *Client) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接内核 API %s：请确认内核正在运行：%w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("内核 API 拒绝访问：secret 与内核配置不一致")
	}
	if resp.StatusCode >= 300 {
		var e struct{ Message string }
		if resp.StatusCode == http.StatusNotFound {
			json.Unmarshal(data, &e)
			return nil, fmt.Errorf("%w（HTTP 404）：%s", errNotFound, cmp.Or(e.Message, strings.TrimSpace(string(data))))
		}
		if json.Unmarshal(data, &e) == nil && e.Message != "" {
			return nil, fmt.Errorf("内核返回错误（HTTP %d）：%s", resp.StatusCode, e.Message)
		}
		return nil, fmt.Errorf("内核返回错误（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

// Reload 让内核热加载 path 处的配置文件（PUT /configs?force=true）。
func (c *Client) Reload(ctx context.Context, path string) error {
	if _, err := c.do(ctx, http.MethodPut, "/configs?force=true", map[string]string{"path": path}); err != nil {
		return fmt.Errorf("热加载失败：%w", err)
	}
	return nil
}

func (c *Client) Version(ctx context.Context) (string, error) {
	data, err := c.do(ctx, http.MethodGet, "/version", nil)
	if err != nil {
		return "", err
	}
	var v struct{ Version string }
	if err := json.Unmarshal(data, &v); err != nil {
		return "", fmt.Errorf("解析内核版本：%w", err)
	}
	return v.Version, nil
}

// RefreshProvider 让内核立即重新拉取订阅（PUT /providers/proxies/{name}）。
func (c *Client) RefreshProvider(ctx context.Context, name string) error {
	_, err := c.do(ctx, http.MethodPut, "/providers/proxies/"+url.PathEscape(name), nil)
	return err
}

// Providers 读取各订阅的节点数、更新时间和流量信息（GET /providers/proxies）。
func (c *Client) Providers(ctx context.Context) (map[string]kernel.SubscriptionInfo, error) {
	data, err := c.do(ctx, http.MethodGet, "/providers/proxies", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Providers map[string]struct {
			VehicleType      string
			UpdatedAt        time.Time
			Proxies          []json.RawMessage
			SubscriptionInfo *struct{ Upload, Download, Total, Expire int64 }
		}
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析订阅状态：%w", err)
	}
	out := map[string]kernel.SubscriptionInfo{}
	for name, p := range resp.Providers {
		if p.VehicleType == "Compatible" {
			continue
		}
		info := kernel.SubscriptionInfo{Nodes: len(p.Proxies)}
		if !p.UpdatedAt.IsZero() && p.UpdatedAt.Year() > 1 {
			info.UpdatedAt = p.UpdatedAt.UnixMilli()
		}
		if si := p.SubscriptionInfo; si != nil {
			info.Upload, info.Download, info.Total, info.Expire = si.Upload, si.Download, si.Total, si.Expire
		}
		out[name] = info
	}
	return out, nil
}

// RuntimeConfig 是内核当前的运行参数里管理服务用得到的部分。
type RuntimeConfig struct {
	MixedPort int    `json:"mixed-port"`
	Mode      string `json:"mode"`
	LogLevel  string `json:"log-level"`
}

// Configs 读取内核当前的运行参数（GET /configs）。
func (c *Client) Configs(ctx context.Context) (RuntimeConfig, error) {
	data, err := c.do(ctx, http.MethodGet, "/configs", nil)
	if err != nil {
		return RuntimeConfig{}, err
	}
	var cfg RuntimeConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return RuntimeConfig{}, fmt.Errorf("解析内核运行参数：%w", err)
	}
	return cfg, nil
}

// Connection 是内核登记的一条连接里，命中测试和流量统计用得到的字段。
type Connection struct {
	ID       string `json:"id"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
	Metadata struct {
		Network         string `json:"network"`
		SourceIP        string `json:"sourceIP"`
		SourcePort      string `json:"sourcePort"`
		Host            string `json:"host"`
		DestinationIP   string `json:"destinationIP"`
		DestinationPort string `json:"destinationPort"`
	} `json:"metadata"`
	Rule        string   `json:"rule"`
	RulePayload string   `json:"rulePayload"`
	Chains      []string `json:"chains"`
}

// Connections 读取内核当前登记的连接（GET /connections）。
func (c *Client) Connections(ctx context.Context) ([]Connection, error) {
	data, err := c.do(ctx, http.MethodGet, "/connections", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Connections []Connection `json:"connections"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析内核的连接列表：%w", err)
	}
	return resp.Connections, nil
}

// Logs 订阅内核日志（WebSocket /logs?level=），返回日志正文的通道和关闭函数；连接断开时通道关闭。
func (c *Client) Logs(ctx context.Context, level string) (<-chan string, func(), error) {
	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + "/logs?level=" + level)
	if err != nil {
		return nil, nil, err
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	ws, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: hc, HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Secret}}})
	if err != nil {
		return nil, nil, fmt.Errorf("订阅内核日志失败：%w", err)
	}
	ch := make(chan string, 256)
	go func() {
		defer close(ch)
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var e struct {
				Payload string `json:"payload"`
			}
			if json.Unmarshal(data, &e) != nil {
				continue
			}
			select {
			case ch <- e.Payload:
			default: // 读得慢时丢掉旧日志，只留最近的
			}
		}
	}()
	// 直接断开，不等对方回关闭帧（最多要等 5 秒）；读的协程会跟着退出，通道随之关闭
	return ch, func() { ws.CloseNow() }, nil
}

// RefreshRuleProvider 让内核立即重新拉取规则集（PUT /providers/rules/{name}）。
func (c *Client) RefreshRuleProvider(ctx context.Context, name string) error {
	_, err := c.do(ctx, http.MethodPut, "/providers/rules/"+url.PathEscape(name), nil)
	return err
}

// RuleProviders 读取各规则集的条目数和更新时间（GET /providers/rules）。
func (c *Client) RuleProviders(ctx context.Context) (map[string]kernel.RuleSetInfo, error) {
	data, err := c.do(ctx, http.MethodGet, "/providers/rules", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Providers map[string]struct {
			RuleCount int
			UpdatedAt time.Time
		}
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("解析规则集状态：%w", err)
	}
	out := map[string]kernel.RuleSetInfo{}
	for name, p := range resp.Providers {
		info := kernel.RuleSetInfo{Rules: p.RuleCount}
		if p.UpdatedAt.Year() > 1 {
			info.UpdatedAt = p.UpdatedAt.UnixMilli()
		}
		out[name] = info
	}
	return out, nil
}
