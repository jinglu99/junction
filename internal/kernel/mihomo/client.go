package mihomo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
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
