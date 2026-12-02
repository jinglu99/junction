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
