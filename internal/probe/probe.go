// Package probe 探测订阅节点的出口地区，并按结果生成地区分组（docs/design/subscriptions.md「出口地区探测」、决策 D13）。
package probe

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
)

const (
	// DefaultURL 是默认的探测地址：经节点访问它，应答里的 country 就是出口所在的国家。
	DefaultURL         = "https://ipinfo.io/json"
	DefaultConcurrency = 5
	DefaultTimeout     = 10 * time.Second
)

// Node 是一个可以经它拨号的节点。拨号函数由内核适配器提供：经节点自己的出站拨号，不经过内核。
type Node struct {
	Name string
	Dial kernel.Dial
}

// NodeResult 是一个节点的探测结果。
type NodeResult struct {
	Name    string `json:"name"`
	Country string `json:"country"`         // ISO 3166-1 两位代码；没探测到时为空
	Region  string `json:"region"`          // 地区的中文名；没探测到时是“未知”
	Error   string `json:"error,omitempty"` // 没探测到时的原因
}

func withRegion(r NodeResult) NodeResult {
	if r.Country == "" {
		r.Region = "未知"
	} else {
		r.Region = CountryName(r.Country)
	}
	return r
}

type Prober struct {
	URL         string
	Concurrency int              // 同时探测的节点数
	Timeout     time.Duration    // 每个节点的超时
	OnResult    func(NodeResult) // 每探测完一个节点调用一次（给页面报进度）
}

func New(url string) *Prober {
	return &Prober{URL: url, Concurrency: DefaultConcurrency, Timeout: DefaultTimeout}
}

// Probe 并发探测全部节点，结果顺序与输入一致。单个节点失败不影响其他节点，原因记在该节点的 Error 里。
func (p *Prober) Probe(ctx context.Context, nodes []Node) []NodeResult {
	out := make([]NodeResult, len(nodes))
	sem := make(chan struct{}, p.Concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := func(r NodeResult) {
		mu.Lock()
		defer mu.Unlock()
		if p.OnResult != nil {
			p.OnResult(r)
		}
	}
	for i, n := range nodes {
		if n.Dial == nil {
			out[i] = withRegion(NodeResult{Name: n.Name, Error: "订阅缓存里没有这个节点的配置"})
			done(out[i])
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, n Node) {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = withRegion(p.probeOne(ctx, n))
			done(out[i])
		}(i, n)
	}
	wg.Wait()
	return out
}

// probeOne 经节点请求探测地址。目标域名交给节点去解析（和内核使用这个节点时一样）。
func (p *Prober) probeOne(ctx context.Context, n Node) NodeResult {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	tr := &http.Transport{DialContext: n.Dial, DisableKeepAlives: true, TLSHandshakeTimeout: p.Timeout}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return NodeResult{Name: n.Name, Error: "探测地址不合法：" + err.Error()}
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return NodeResult{Name: n.Name, Error: requestError(ctx, err)}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return NodeResult{Name: n.Name, Error: fmt.Sprintf("探测接口返回 HTTP %d", resp.StatusCode)}
	}
	if err != nil {
		return NodeResult{Name: n.Name, Error: "读取应答失败：" + err.Error()}
	}
	var v struct {
		Country string `json:"country"`
		Code    string `json:"country_code"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return NodeResult{Name: n.Name, Error: "应答不是 JSON，可能被劫持成了网页"}
	}
	code := strings.ToUpper(strings.TrimSpace(cmp.Or(v.Country, v.Code)))
	if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
		return NodeResult{Name: n.Name, Error: "应答里没有国家代码"}
	}
	return NodeResult{Name: n.Name, Country: code}
}

// requestError 把经节点请求失败的原因翻译成给用户看的话。
func requestError(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "节点不通或太慢，超时了"
	case errors.Is(err, context.Canceled):
		return "已取消"
	}
	// http 包的错误形如 Get "https://ipinfo.io/json": <底层原因>，只留底层原因
	_, reason, found := strings.Cut(err.Error(), "\": ")
	if !found {
		return err.Error()
	}
	return strings.TrimSuffix(reason, " (net/http: TLS handshake timeout)")
}
