// Package kernelproxy 把 /kernel/* 按白名单反代到内核的 Clash 兼容 API（docs/design/runtime.md「/kernel/* 白名单」）。
// 浏览器不接触 secret：由这里注入；浏览器的 Cookie 不转发给内核。
package kernelproxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strconv"
)

type rule struct {
	method string
	path   *regexp.Regexp
}

func r(method, pattern string) rule {
	return rule{method, regexp.MustCompile("^" + pattern + "$")}
}

// 路径按转义后的形式匹配，分组名里的 “/” 保持为 %2F，不会越过一级。
var whitelist = []rule{
	r("GET", `/version`),
	r("GET", `/configs`),
	r("GET", `/proxies(/[^/]+(/delay)?)?`),
	r("GET", `/group(/[^/]+(/delay)?)?`),
	r("GET", `/providers/(proxies|rules)(/[^/]+(/healthcheck|/[^/]+/healthcheck)?)?`),
	r("GET", `/rules`),
	r("GET", `/connections`),
	r("GET", `/dns/query`),
	r("GET", `/traffic`),
	r("GET", `/memory`),
	r("GET", `/logs`),
	r("PUT", `/proxies/[^/]+`),
	r("DELETE", `/proxies/[^/]+`),
	r("PUT", `/providers/(proxies|rules)/[^/]+`),
	r("DELETE", `/connections(/[^/]+)?`),
	r("PATCH", `/configs`),
	r("POST", `/configs/geo`),
	r("POST", `/cache/(fakeip|dns)/flush`),
	r("POST", `/restart`),
}

// PATCH /configs 只允许改这些字段（临时生效，重启后恢复）。
var patchable = map[string][]string{
	"mode":      {"rule", "global", "direct"},
	"log-level": {"debug", "info", "warning", "error", "silent"},
}

func allowed(method, path string) bool {
	return slices.ContainsFunc(whitelist, func(x rule) bool { return x.method == method && x.path.MatchString(path) })
}

func deny(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"code": code, "message": msg})
}

// filterPatch 校验 PATCH /configs 的请求体，只保留允许的字段和取值。
func filterPatch(body []byte) ([]byte, error) {
	var in map[string]json.RawMessage
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("请求内容不是 JSON 对象")
	}
	out := map[string]string{}
	for k, raw := range in {
		vals, ok := patchable[k]
		if !ok {
			return nil, fmt.Errorf("不允许临时修改 %s：只能改 mode 和 log-level，其他设置请在配置页修改并应用", k)
		}
		var v string
		if json.Unmarshal(raw, &v) != nil || !slices.Contains(vals, v) {
			return nil, fmt.Errorf("%s 的取值 %s 不合法", k, raw)
		}
		out[k] = v
	}
	return json.Marshal(out)
}

// New 返回挂在 /kernel 之下（调用方去掉前缀）的反代。target 是内核 API 地址，如 http://127.0.0.1:9090。
func New(target *url.URL, secret string) http.Handler {
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Set("Authorization", "Bearer "+secret)
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			deny(w, http.StatusBadGateway, "kernel_unreachable", "无法连接内核 API：内核可能没有运行（"+err.Error()+"）")
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path := req.URL.EscapedPath()
		if !allowed(req.Method, path) {
			deny(w, http.StatusForbidden, "forbidden", fmt.Sprintf("不允许经管理页面调用内核接口 %s %s：重载配置请用“应用”，升级内核请用设置里的内核更新", req.Method, path))
			return
		}
		if req.Method == http.MethodPatch {
			body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 64<<10))
			if err == nil {
				body, err = filterPatch(body)
			}
			if err != nil {
				deny(w, http.StatusForbidden, "forbidden", err.Error())
				return
			}
			req.Body = io.NopCloser(bytes.NewReader(body))
			req.ContentLength = int64(len(body))
			req.Header.Set("Content-Length", strconv.Itoa(len(body)))
		}
		rp.ServeHTTP(w, req)
	})
}
