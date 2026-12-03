package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/probe"
)

// fakeProbeKernel 支持出口地区探测：NodeDialers 返回预设的拨号函数。
type fakeProbeKernel struct {
	fakeKernel
	dials map[string]kernel.Dial
	err   error
}

func (k *fakeProbeKernel) NodeDialers(context.Context, model.Snapshot, string) (map[string]kernel.Dial, error) {
	return k.dials, k.err
}

func dialAddr(addr string) kernel.Dial {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}

// countryDial 连到一个总是回答 country 的假探测接口。
func countryDial(t *testing.T, country string) kernel.Dial {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"ip":"1.2.3.4","country":%q}`, country)
	}))
	t.Cleanup(srv.Close)
	return dialAddr(strings.TrimPrefix(srv.URL, "http://"))
}

var deadDial = kernel.Dial(func(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("socks connect: refused")
})

// probeSSE 发一次出口地区探测请求，读完事件流。
func (r *ruleEnv) probeSSE(subID, ver string) (int, []sseEvent, string) {
	r.t.Helper()
	req, _ := http.NewRequest("POST", r.srv.URL+"/api/probe-regions", bytes.NewReader([]byte(fmt.Sprintf(`{"subscriptionId":%q}`, subID))))
	req.Header.Set("If-Match", ver)
	resp, err := r.c.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	var evs []sseEvent
	var raw strings.Builder
	sc := bufio.NewScanner(resp.Body)
	cur := sseEvent{}
	for sc.Scan() {
		line := sc.Text()
		raw.WriteString(line + "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			cur.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.data = strings.TrimPrefix(line, "data: ")
		case line == "" && cur.name != "":
			evs = append(evs, cur)
			cur = sseEvent{}
		}
	}
	if resp.Header.Get("Content-Type") == "application/json; charset=utf-8" {
		return resp.StatusCode, nil, raw.String()
	}
	return resp.StatusCode, evs, ""
}

func resultOf(t *testing.T, evs []sseEvent) probeResult {
	t.Helper()
	last := evs[len(evs)-1]
	if last.name != "result" {
		t.Fatalf("最后一条事件应是 result，得到 %s", last.name)
	}
	var out probeResult
	if err := json.Unmarshal([]byte(last.data), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestProbeRegions(t *testing.T) {
	withProbe := func(t *testing.T, k kernel.Adapter) *ruleEnv {
		t.Helper()
		r := newEnvFor(t, k, snap(), func(s *Server) { s.ProbeURL = "http://ipinfo.test/json" })
		r.login()
		return r
	}

	t.Run("探测成功：逐个推送节点结果，最后把结果和地区分组写进工作副本", func(t *testing.T) {
		k := &fakeProbeKernel{dials: map[string]kernel.Dial{"b": countryDial(t, "HK"), "a": countryDial(t, "HK"), "c": countryDial(t, "JP"), "d": deadDial}}
		r := withProbe(t, k)
		code, evs, raw := r.probeSSE("s1", "1")
		if code != 200 || raw != "" {
			t.Fatalf("HTTP %d %s", code, raw)
		}
		// 先一条 start，然后每个节点一条 node 事件（谁先探测完谁先到），最后一条是 result
		if len(evs) != 6 || evs[0].name != "start" || evs[0].data != `{"total":4}` {
			t.Fatalf("事件不对：%v", evs)
		}
		got := []string{}
		for _, e := range evs[1:5] {
			if e.name != "node" {
				t.Fatalf("事件不对：%v", evs)
			}
			got = append(got, e.data)
		}
		slices.Sort(got)
		wantEvents := []string{`{"name":"a","country":"HK","region":"香港"}`, `{"name":"b","country":"HK","region":"香港"}`, `{"name":"c","country":"JP","region":"日本"}`, `{"name":"d","country":"","region":"未知","error":"socks connect: refused"}`}
		if !reflect.DeepEqual(got, wantEvents) {
			t.Fatalf("节点事件不对：\n得到 %v\n应为 %v", got, wantEvents)
		}
		res := resultOf(t, evs)
		want := probeResult{OK: true, Version: 2, Report: &probe.Report{Groups: []string{"机场-香港", "机场-日本", "机场-未分类"}, Unknown: []string{"d"}}}
		if !reflect.DeepEqual(res, want) {
			t.Errorf("结果不对：\n得到 %+v\n应为 %+v", res, want)
		}
		wk, _ := r.st.Working(context.Background())
		names := []string{}
		for _, g := range wk.Snapshot.Groups {
			names = append(names, g.Name)
		}
		if wk.Version != 2 || !reflect.DeepEqual(names, []string{"代理", "机场-香港", "机场-日本", "机场-未分类"}) || len(wk.Snapshot.NodeRegions) != 3 {
			t.Errorf("工作副本不对：版本 %d，分组 %v", wk.Version, names)
		}
	})

	t.Run("一个节点都没探测到：说明原因，不改动配置", func(t *testing.T) {
		r := withProbe(t, &fakeProbeKernel{dials: map[string]kernel.Dial{"a": deadDial}})
		_, evs, _ := r.probeSSE("s1", "1")
		if res := resultOf(t, evs); res.OK || res.Code != "nothing" || !strings.Contains(res.Message, "没有一个节点探测成功") {
			t.Errorf("结果不对：%+v", res)
		}
		if wk, _ := r.st.Working(context.Background()); wk.Version != 1 || len(wk.Snapshot.NodeRegions) != 0 || len(wk.Snapshot.Groups) != 1 {
			t.Errorf("配置不应被改动：%+v", wk)
		}
	})

	t.Run("探测期间配置被别的页面改了：不写入，提示刷新后重新探测", func(t *testing.T) {
		r := newEnvFor(t, &fakeProbeKernel{}, snap(), func(s *Server) { s.ProbeURL = "http://ipinfo.test/json" })
		r.login()
		k := &fakeProbeKernel{dials: map[string]kernel.Dial{"a": func(ctx context.Context, network, _ string) (net.Conn, error) {
			wk, _ := r.st.Working(ctx)
			wk.Snapshot.Groups[0].Name = "改名了"
			r.st.SaveWorking(ctx, wk.Snapshot, wk.Version)
			return countryDial(t, "HK")(ctx, network, "")
		}}}
		r.applier.Kernel = k
		_, evs, _ := r.probeSSE("s1", "1")
		if res := resultOf(t, evs); res.OK || res.Code != "conflict" {
			t.Errorf("结果不对：%+v", res)
		}
		if wk, _ := r.st.Working(context.Background()); wk.Version != 2 || len(wk.Snapshot.NodeRegions) != 0 || len(wk.Snapshot.Groups) != 1 {
			t.Errorf("探测结果不应写入：%+v", wk.Snapshot.Groups)
		}
	})

	t.Run("同一个订阅同时只能探测一个", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		k := &fakeProbeKernel{dials: map[string]kernel.Dial{"a": func(ctx context.Context, network, _ string) (net.Conn, error) {
			once.Do(func() { close(started) }) // 后面的探测不再发“已开始”信号
			<-release
			return nil, errors.New("released")
		}}}
		r := withProbe(t, k)
		done := make(chan int, 1)
		go func() { code, _, _ := r.probeSSE("s1", "1"); done <- code }()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("探测没有开始")
		}
		if code, _, raw := r.probeSSE("s1", "1"); code != 423 || !strings.Contains(raw, "正在探测中") {
			t.Errorf("并发探测应 423，得到 %d %s", code, raw)
		}
		close(release)
		if code := <-done; code != 200 {
			t.Errorf("第一个探测应正常结束，得到 %d", code)
		}
		// 结束后可以再次探测
		if code, _, _ := r.probeSSE("s1", "1"); code != 200 {
			t.Errorf("探测结束后应能再次探测，得到 %d", code)
		}
	})

	t.Run("版本不一致、缺少版本号、订阅不存在、内核不支持、没有缓存：直接返回错误", func(t *testing.T) {
		r := withProbe(t, &fakeProbeKernel{dials: map[string]kernel.Dial{}})
		if code, _, raw := r.probeSSE("s1", "9"); code != 409 || !strings.Contains(raw, "conflict") {
			t.Errorf("版本不一致应 409，得到 %d %s", code, raw)
		}
		if code, b := r.do("POST", "/api/probe-regions", map[string]string{"subscriptionId": "s1"}); code != 400 || !strings.Contains(string(b), "缺少 If-Match") {
			t.Errorf("缺少版本号应 400，得到 %d %s", code, b)
		}
		if code, _, raw := r.probeSSE("nope", "1"); code != 404 {
			t.Errorf("订阅不存在应 404，得到 %d %s", code, raw)
		}
		if code, _, raw := r.probeSSE("s1", "1"); code != 200 {
			t.Errorf("没有节点时也应返回事件流（结果是没探测到），得到 %d %s", code, raw)
		}
		noCache := withProbe(t, &fakeProbeKernel{err: errors.New("订阅「机场」还没有节点缓存：应用一次之后才能探测")})
		if code, _, raw := noCache.probeSSE("s1", "1"); code != 422 || !strings.Contains(raw, "应用一次之后才能探测") {
			t.Errorf("没有缓存应 422 并说明原因，得到 %d %s", code, raw)
		}
		plain := withProbe(t, &fakeKernel{cacheDir: t.TempDir()})
		if code, _, raw := plain.probeSSE("s1", "1"); code != 422 || !strings.Contains(raw, "不支持出口地区探测") {
			t.Errorf("内核不支持应 422，得到 %d %s", code, raw)
		}
		noURL := newEnvFor(t, &fakeProbeKernel{}, snap(), nil)
		noURL.login()
		if code, _, raw := noURL.probeSSE("s1", "1"); code != 422 {
			t.Errorf("没有探测地址应 422，得到 %d %s", code, raw)
		}
	})

	t.Run("需要登录", func(t *testing.T) {
		r := newEnvFor(t, &fakeProbeKernel{}, snap(), func(s *Server) { s.ProbeURL = "http://ipinfo.test/json" })
		if code, _, _ := r.probeSSE("s1", "1"); code != 401 {
			t.Errorf("未登录应 401，得到 %d", code)
		}
	})
}
