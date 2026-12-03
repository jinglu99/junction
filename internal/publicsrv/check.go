package publicsrv

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"
)

// CheckResult 是公网可达检测的结论，Message 面向用户。
type CheckResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// Check 从外面访问 baseURL 两次：
// ① /sub/<一次性探测 token>：订阅端口照常回 404，但会记下“探测请求到了”，借此确认反向代理确实转到了订阅端口；
// ② /：应当是 404，如果返回了管理界面说明反向代理指错了端口。
func (s *Server) Check(ctx context.Context, client *http.Client, baseURL, listen string) CheckResult {
	var raw [24]byte
	if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
		return CheckResult{Message: "生成探测 token 失败：" + err.Error()}
	}
	nonce := base64.RawURLEncoding.EncodeToString(raw[:])
	hit := s.expectProbe(nonce)
	defer s.dropProbe(nonce)

	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	probeURL := baseURL + "/sub/<探测 token>"
	code, _, loc, err := get(ctx, &c, baseURL+"/sub/"+nonce)
	if err != nil {
		return CheckResult{Message: explain(probeURL, err)}
	}
	switch {
	case code == http.StatusNotFound && hit():
	case code == http.StatusNotFound:
		return CheckResult{Message: fmt.Sprintf("访问 %s 返回 404，但请求没有到达 Junction 的订阅端口：检查反向代理是否把 /sub/ 转发到 %s", probeURL, listen)}
	case code >= 300 && code < 400:
		return CheckResult{Message: fmt.Sprintf("访问 %s 被重定向到 %s：反向代理不要对 /sub/ 做跳转", probeURL, loc)}
	case code == http.StatusBadGateway || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout:
		return CheckResult{Message: fmt.Sprintf("访问 %s 返回 %d：反向代理连不上订阅端口，检查转发目标是否为 %s、订阅端口是否在监听", probeURL, code, listen)}
	default:
		return CheckResult{Message: fmt.Sprintf("访问 %s 返回 %d（期望 404）：反向代理可能没有转发到订阅端口 %s，而是指向了别的服务", probeURL, code, listen)}
	}

	code, body, _, err := get(ctx, &c, baseURL+"/")
	if err != nil {
		return CheckResult{Message: explain(baseURL+"/", err)}
	}
	if code == http.StatusOK && strings.Contains(body, "<title>Junction</title>") {
		return CheckResult{Message: fmt.Sprintf("危险：访问 %s/ 打开了 Junction 管理界面。反向代理指向了管理端口，管理界面暴露在公网，请立即改为只转发到订阅端口 %s", baseURL, listen)}
	}
	msg := fmt.Sprintf("公网可达：访问 %s 到达了订阅端口（返回 404 符合预期，探测 token 本就不存在）", probeURL)
	if code == http.StatusNotFound {
		msg += fmt.Sprintf("；访问 %s/ 也返回 404，管理界面没有暴露", baseURL)
	} else {
		msg += fmt.Sprintf("；访问 %s/ 返回 %d，不是 Junction 管理界面", baseURL, code)
	}
	return CheckResult{OK: true, Message: msg}
}

func get(ctx context.Context, c *http.Client, u string) (code int, body, location string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, "", "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, string(b), resp.Header.Get("Location"), nil
}

// explain 把网络错误翻译成用户能处理的说明。
func explain(u string, err error) string {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var hostErr x509.HostnameError
	var authErr x509.UnknownAuthorityError
	var netErr net.Error
	switch {
	case errors.As(err, &dnsErr):
		return fmt.Sprintf("访问 %s 失败：解析不到域名 %s。检查域名的 DNS 是否指向家里的公网 IP 或隧道", u, dnsErr.Name)
	case errors.As(err, &hostErr), errors.As(err, &authErr), errors.As(err, &certErr):
		return fmt.Sprintf("访问 %s 失败：证书校验不通过（%v）。检查反向代理的 https 证书是否有效、是否包含这个域名", u, err)
	case errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Sprintf("访问 %s 失败：连接被拒绝。检查反向代理是否在运行、端口是否开放", u)
	case errors.As(err, &netErr) && netErr.Timeout(), errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("访问 %s 超时：检查端口映射、防火墙或隧道是否正常。部分路由器不支持从家里访问自己的公网地址（NAT 回环），可以用手机流量实际试一下", u)
	}
	return fmt.Sprintf("访问 %s 失败：%v", u, err)
}

// expectProbe 登记一个一次性探测 token，返回的函数报告它是否已被请求过。
func (s *Server) expectProbe(nonce string) func() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probes == nil {
		s.probes = map[string]bool{}
	}
	s.probes[nonce] = false
	return func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.probes[nonce]
	}
}

func (s *Server) dropProbe(nonce string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.probes, nonce)
}

// takeProbe 判断请求的 token 是否为登记过的探测 token，是则记为已到达。
func (s *Server) takeProbe(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.probes[token]; !ok {
		return false
	}
	s.probes[token] = true
	return true
}

// CheckTimeout 是每次访问公网地址的超时。
const CheckTimeout = 10 * time.Second
