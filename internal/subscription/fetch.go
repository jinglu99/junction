package subscription

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/dialer"
)

const (
	maxBody     = 16 << 20
	maxDownload = 64 << 20
)

// Fetcher 按内核的方式拉取订阅：UA 与内核一致；直连经 DirectDialer（绕开 TUN），
// 设置了“经分组拉取”时经内核的代理端口（按当前规则分流，不保证严格走该分组）。
type Fetcher struct {
	Dialer    dialer.DirectDialer
	ProxyAddr string // 内核 mixed 端口，如 127.0.0.1:7890
	Timeout   time.Duration
}

type Result struct {
	OK            bool           `json:"ok"`
	Status        int            `json:"status,omitempty"`
	Reason        string         `json:"reason,omitempty"`
	Nodes         []Node         `json:"nodes"`
	Protocols     map[string]int `json:"protocols"`
	FilteredCount int            `json:"filteredCount"`
	Content       []byte         `json:"-"`
}

func fail(status int, reason string) Result {
	return Result{Status: status, Reason: reason, Nodes: []Node{}, Protocols: map[string]int{}}
}

// Probe 拉取并解析；Result.OK 为 false 时 Reason 说明原因。
func (f *Fetcher) Probe(ctx context.Context, rawURL, filter, ua string, viaProxy bool) Result {
	proxy := ""
	if viaProxy {
		proxy = f.ProxyAddr
	}
	status, body, reason := f.get(ctx, rawURL, ua, proxy, maxBody, "订阅")
	if reason != "" {
		return fail(status, reason)
	}

	p, err := Parse(body, filter)
	if err != nil {
		return fail(status, err.Error())
	}
	if p.Nodes == nil {
		p.Nodes = []Node{}
	}
	r := Result{Status: status, Nodes: p.Nodes, Protocols: p.Protocols(), FilteredCount: len(p.Filtered), Content: body}
	switch {
	case len(p.Nodes) == 0:
		r.Reason = "解析出 0 个节点"
	case len(p.Filtered) == 0:
		r.Reason = fmt.Sprintf("解析出 %d 个节点，但应用 filter 后剩 0 个", len(p.Nodes))
	default:
		r.OK = true
	}
	if !r.OK {
		r.Content = nil
	}
	return r
}

// Download 下载远程规则集等文件；proxyAddr 为空时经 DirectDialer 直连，否则经该代理端口。失败时错误信息可直接给用户看。
func (f *Fetcher) Download(ctx context.Context, rawURL, ua, proxyAddr string) ([]byte, error) {
	_, body, reason := f.get(ctx, rawURL, ua, proxyAddr, maxDownload, "规则集")
	if reason != "" {
		return nil, errors.New(reason)
	}
	if len(body) == 0 {
		return nil, errors.New("下载到的内容为空")
	}
	return body, nil
}

// get 发起请求并读取内容；reason 非空表示失败（面向用户的说明）。what 用于提示文字（订阅 / 规则集）。
func (f *Fetcher) get(ctx context.Context, rawURL, ua, proxyAddr string, limit int, what string) (status int, body []byte, reason string) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return 0, nil, what + "地址必须是 http(s) 地址"
	}
	timeout := cmp.Or(f.Timeout, 15*time.Second)
	tr := &http.Transport{DialContext: f.Dialer.DialContext, ResponseHeaderTimeout: timeout}
	if proxyAddr != "" {
		tr = &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxyAddr}), ResponseHeaderTimeout: timeout}
	}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, what + "地址不合法：" + err.Error()
	}
	req.Header.Set("User-Agent", ua)
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if proxyAddr != "" {
				return 0, nil, fmt.Sprintf("经代理拉取超时（%d 秒）：检查拉取分组里的节点是否可用", int(timeout.Seconds()))
			}
			return 0, nil, fmt.Sprintf("请求超时（%d 秒）：该地址直连不通，可以设置「经分组拉取」后重试", int(timeout.Seconds()))
		}
		return 0, nil, "无法连接" + what + "地址：" + err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, nil, fmt.Sprintf("%s服务器返回 HTTP %d", what, resp.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return resp.StatusCode, nil, "读取" + what + "内容失败：" + err.Error()
	}
	if len(body) > limit {
		return resp.StatusCode, nil, fmt.Sprintf("%s内容超过 %d MB", what, limit>>20)
	}
	head := strings.ToLower(string(bytes.TrimSpace(body[:min(len(body), 64)])))
	// 只看内容不看 Content-Type：有的机场把正常的订阅内容也标成 text/html
	if strings.HasPrefix(head, "<!doctype") || strings.HasPrefix(head, "<html") {
		if what == "订阅" {
			return resp.StatusCode, nil, "返回内容是网页（HTML），不是订阅：地址可能填错了，或订阅已过期需要重新登录获取"
		}
		return resp.StatusCode, nil, "返回内容是网页（HTML），不是" + what + "：地址可能填错了"
	}
	return resp.StatusCode, body, ""
}
