package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/controller"
	"github.com/jinglu99/junction/internal/dialer"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/watchdog"
)

// fakeKernel 把启用的规则拼成一行文本作为配置；值为 "bad" 的规则校验不通过。
type fakeKernel struct {
	block       chan struct{}
	entered     chan struct{}
	once        sync.Once
	applyErr    error
	validateErr []model.ValidationError // 不为空时校验一律返回它
	loaded      []string                // 每次加载时配置文件的内容
	cacheDir    string
	subs        map[string]kernel.SubscriptionInfo
	via         kernel.Dial
	viaChain    string
	viaErr      error
}

func (k *fakeKernel) GroupDialer(context.Context, model.Snapshot, string) (kernel.Dial, string, error) {
	return k.via, k.viaChain, k.viaErr
}

func (k *fakeKernel) Name() kernel.Name { return kernel.Mihomo }

func (k *fakeKernel) RefreshRuleSet(context.Context, string) error { return nil }

func (k *fakeKernel) RuleSetCache(r model.RuleSet) (string, string) {
	if r.Kind != model.KindRemote {
		return "", ""
	}
	return filepath.Join(k.cacheDir, "rule", r.ID+"."+r.Sources.Mihomo.Format), r.Sources.Mihomo.URL
}

func (k *fakeKernel) RuleSets(context.Context) (map[string]kernel.RuleSetInfo, error) {
	return map[string]kernel.RuleSetInfo{"cn": {Rules: 42}}, nil
}

func (k *fakeKernel) SubscriptionCache(id string) string {
	return filepath.Join(k.cacheDir, id+".yaml")
}

func (k *fakeKernel) RefreshSubscription(context.Context, string) error { return nil }

func (k *fakeKernel) Subscriptions(context.Context) (map[string]kernel.SubscriptionInfo, error) {
	return k.subs, nil
}

func (k *fakeKernel) Render(s model.Snapshot, opt kernel.RenderOptions) (kernel.RenderResult, error) {
	var b strings.Builder
	for _, sub := range s.Subscriptions {
		u := sub.URL
		if opt.Mask {
			u = "***"
		}
		b.WriteString(u + ";")
	}
	for _, r := range s.Rules {
		b.WriteString(r.ID + "=" + r.Value + ";")
	}
	return kernel.RenderResult{Config: []byte(b.String())}, nil
}

func (k *fakeKernel) Validate(_ context.Context, path string, _ []kernel.LineRef) []model.ValidationError {
	if k.validateErr != nil {
		return k.validateErr
	}
	b, _ := os.ReadFile(path)
	for _, part := range strings.Split(string(b), ";") {
		if id, v, ok := strings.Cut(part, "="); ok && v == "bad" {
			return []model.ValidationError{{Entity: model.ValidateRule, ID: id, Line: 1, Message: "规则值不合法"}}
		}
	}
	return nil
}

func (k *fakeKernel) Apply(_ context.Context, path string) error {
	if k.entered != nil {
		k.once.Do(func() { close(k.entered) })
	}
	if k.block != nil {
		<-k.block
	}
	b, _ := os.ReadFile(path)
	k.loaded = append(k.loaded, string(b))
	return k.applyErr
}

type env struct {
	t   *testing.T
	srv *httptest.Server
	c   *http.Client
	st  *store.Store
	k   *fakeKernel
	api *Server
}

func snap() model.Snapshot {
	return model.Snapshot{
		Subscriptions: []model.Subscription{{ID: "s1", Name: "机场", URL: "https://sub.example.com/api?token=SECRET123456", Interval: 3600, Enabled: true}},
		Groups:        []model.Group{{ID: "g1", Name: "代理", Type: model.GroupSelect, Members: []string{"DIRECT"}, Providers: []string{"s1"}}},
		Rules: []model.Rule{
			{ID: "r1", Order: 1, Type: model.RuleDomain, Value: "a.com", Target: "g1", Enabled: true},
			{ID: "r2", Order: 2, Type: model.RuleMatch, Target: "DIRECT", Enabled: true},
		},
		BaseSettings: model.BaseSettings{MixedPort: 7890, LogLevel: "info",
			DNS: model.DNS{Listen: "0.0.0.0:53", Mode: "redir-host", Nameservers: []string{"223.5.5.5"}},
			TUN: model.TUN{Stack: "system"}},
	}
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "junction.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.SaveWorking(context.Background(), snap(), 0); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword(context.Background(), st, "secret-pw"); err != nil {
		t.Fatal(err)
	}
	k := &fakeKernel{cacheDir: dir, loaded: []string{}}
	s := &Server{Store: st, Dialer: dialer.Direct(), Applier: &apply.Applier{Store: st, Kernel: k, ConfigPath: filepath.Join(dir, "config.yaml")}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &env{t: t, srv: srv, c: &http.Client{Jar: jar}, st: st, k: k, api: s}
}

func (e *env) do(method, path string, body any, header ...string) (int, []byte) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *env) login() {
	e.t.Helper()
	if code, b := e.do("POST", "/api/login", map[string]string{"password": "secret-pw"}); code != 200 {
		e.t.Fatalf("登录失败：%d %s", code, b)
	}
}

func errCode(t *testing.T, b []byte) apiError {
	t.Helper()
	var e apiError
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatalf("错误格式不对：%s", b)
	}
	return e
}

func TestLogin(t *testing.T) {
	e := newEnv(t)
	if code, b := e.do("GET", "/api/state", nil); code != 401 || errCode(t, b).Code != "unauthorized" {
		t.Errorf("未登录：%d %s", code, b)
	}
	if code, b := e.do("POST", "/api/login", map[string]string{"password": "wrong"}); code != 401 || errCode(t, b).Message != "密码错误" {
		t.Errorf("错误密码：%d %s", code, b)
	}
	if code, _ := e.do("POST", "/api/login", "not-an-object"); code != 400 {
		t.Errorf("坏请求：%d", code)
	}
	e.login()
	u, _ := http.NewRequest("GET", e.srv.URL, nil)
	cs := e.c.Jar.Cookies(u.URL)
	if len(cs) != 1 || cs[0].Name != sessionCookie || len(cs[0].Value) != 64 {
		t.Errorf("cookie = %v", cs)
	}
	if code, _ := e.do("GET", "/api/state", nil); code != 200 {
		t.Errorf("登录后：%d", code)
	}
	if code, b := e.do("GET", "/api/nope", nil); code != 404 || errCode(t, b).Code != "not_found" {
		t.Errorf("未知接口：%d %s", code, b)
	}
	e.do("POST", "/api/logout", nil)
	if code, _ := e.do("GET", "/api/state", nil); code != 401 {
		t.Errorf("退出后：%d", code)
	}
	// 伪造的会话
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/state", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: strings.Repeat("a", 64)})
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 401 {
		t.Errorf("伪造会话：%d", resp.StatusCode)
	}
}

func TestSessionExpiry(t *testing.T) {
	now := time.Unix(1000, 0)
	s := sessions{now: func() time.Time { return now }}
	tok, _, _ := s.create()
	if !s.valid(tok) {
		t.Fatal("新会话应有效")
	}
	now = now.Add(sessionTTL + time.Second)
	if s.valid(tok) {
		t.Error("过期会话应无效")
	}
	s.create()
	if len(s.m) != 1 {
		t.Errorf("过期会话应被清理：%d", len(s.m))
	}
}

func TestPasswordNotSet(t *testing.T) {
	st, _ := store.Open(context.Background(), filepath.Join(t.TempDir(), "j.db"))
	defer st.Close()
	srv := httptest.NewServer((&Server{Store: st}).Handler())
	defer srv.Close()
	resp, _ := http.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"password":"x"}`))
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 401 || !strings.Contains(string(b), "junction password") {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
	if err := SetPassword(context.Background(), st, "123"); err == nil {
		t.Error("过短的密码应被拒绝")
	}
}

func TestStateWorkingAndMasking(t *testing.T) {
	e := newEnv(t)
	e.login()
	code, b := e.do("GET", "/api/state", nil)
	var st stateResp
	json.Unmarshal(b, &st)
	if code != 200 || st.WorkingVersion != 1 || st.AppliedRevisionID != 0 || st.Kernel != "mihomo" || len(st.Pending) == 0 {
		t.Errorf("state = %d %s", code, b)
	}
	if !st.TUNSupported {
		t.Errorf("默认应支持 TUN：%s", b)
	}
	e.api.Applier.NoTUN = true
	_, b = e.do("GET", "/api/state", nil)
	if json.Unmarshal(b, &st); st.TUNSupported {
		t.Errorf("docker 部署不支持 TUN：%s", b)
	}
	e.api.Applier.NoTUN = false
	if code, b := e.do("GET", "/api/applied", nil); code != 404 {
		t.Errorf("未应用时 applied = %d %s", code, b)
	}
	for _, path := range []string{"/api/working", "/api/diff", "/api/state", "/api/preview"} {
		_, b := e.do("GET", path, nil)
		if strings.Contains(string(b), "SECRET123456") {
			t.Errorf("%s 泄露了订阅地址：%s", path, b)
		}
	}
	_, b = e.do("GET", "/api/working", nil)
	var wk struct {
		Version  int64
		Snapshot model.Snapshot
	}
	json.Unmarshal(b, &wk)
	if wk.Version != 1 || len(wk.Snapshot.Rules) != 2 || !strings.Contains(wk.Snapshot.Subscriptions[0].URL, "sub.example.com") {
		t.Errorf("working = %s", b)
	}
	_, b = e.do("GET", "/api/preview", nil)
	if !strings.Contains(string(b), "r1=a.com") || !strings.Contains(string(b), `"kernel":"mihomo"`) {
		t.Errorf("preview = %s", b)
	}
}

func (e *env) putRules(ver string, rules []model.Rule) (int, []byte) {
	return e.do("PUT", "/api/rules", rules, "If-Match", ver)
}

func TestPutRules(t *testing.T) {
	e := newEnv(t)
	e.login()
	rules := snap().Rules
	rules[0].Value = "b.com"
	rules = append([]model.Rule{{ID: "r0", Order: 0, Type: model.RuleDomainSuffix, Value: "c.com", Target: "REJECT", Enabled: true}}, rules...)

	if code, b := e.putRules("", rules); code != 400 {
		t.Errorf("缺少 If-Match：%d %s", code, b)
	}
	code, b := e.putRules("1", rules)
	if code != 200 || string(b) != "{\"version\":2}\n" {
		t.Fatalf("保存：%d %s", code, b)
	}
	w, _ := e.st.Working(context.Background())
	if len(w.Snapshot.Rules) != 3 || w.Snapshot.Rules[0].ID != "r0" || w.Snapshot.Rules[0].Order != 1 || w.Snapshot.Rules[2].Order != 3 {
		t.Errorf("规则未按顺序重新编号：%+v", w.Snapshot.Rules)
	}

	if code, b := e.putRules("1", rules); code != 409 || errCode(t, b).Code != "conflict" {
		t.Errorf("旧版本：%d %s", code, b)
	}

	// MATCH 不在最后：新引入的结构错误被拒绝
	bad := []model.Rule{rules[2], rules[0], rules[1]}
	bad[0].Order, bad[1].Order, bad[2].Order = 0, 1, 2
	code, b = e.putRules("2", bad)
	if ae := errCode(t, b); code != 422 || ae.Code != "invalid" || len(ae.Errors) == 0 {
		t.Errorf("结构错误：%d %s", code, b)
	}
	dup := []model.Rule{rules[0], rules[0]}
	if code, b := e.putRules("2", dup); code != 422 || !strings.Contains(errCode(t, b).Message, "重复") {
		t.Errorf("重复 ID：%d %s", code, b)
	}
	if code, _ := e.do("PUT", "/api/rules", "x", "If-Match", "2"); code != 400 {
		t.Errorf("坏 JSON：%d", code)
	}
	if w, _ := e.st.Working(context.Background()); w.Version != 2 {
		t.Errorf("失败的保存不应改变版本：%d", w.Version)
	}
}

type sseEvent struct {
	name string
	data string
}

func (e *env) applySSE(body string) (int, string, []sseEvent) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/apply", strings.NewReader(body))
	if body == "" {
		req.ContentLength = 0
	}
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, evs := readSSE(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type") + "|" + raw, evs
}

// readSSE 读完一个事件流响应。
func readSSE(r io.Reader) (string, []sseEvent) {
	var evs []sseEvent
	sc := bufio.NewScanner(r)
	var cur sseEvent
	var raw strings.Builder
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
	return raw.String(), evs
}

func lastResult(t *testing.T, evs []sseEvent) applyResult {
	t.Helper()
	if len(evs) == 0 || evs[len(evs)-1].name != "result" {
		t.Fatalf("最后一条应是 result：%v", evs)
	}
	var r applyResult
	json.Unmarshal([]byte(evs[len(evs)-1].data), &r)
	return r
}

func TestApplySSE(t *testing.T) {
	e := newEnv(t)
	e.login()
	code, raw, evs := e.applySSE(`{"message":"首次应用"}`)
	if code != 200 || !strings.HasPrefix(raw, "text/event-stream") {
		t.Fatalf("%d %s", code, raw)
	}
	var steps []string
	for _, ev := range evs[:len(evs)-1] {
		var x apply.Event
		json.Unmarshal([]byte(ev.data), &x)
		if ev.name != "step" {
			t.Errorf("事件名 %q", ev.name)
		}
		s := string(x.Step)
		if x.Done {
			s += "✓"
		}
		steps = append(steps, s)
	}
	want := "render render✓ validate validate✓ write-cache write-cache✓ write write✓ reload reload✓ record record✓"
	if strings.Join(steps, " ") != want {
		t.Errorf("事件顺序 = %v", steps)
	}
	res := lastResult(t, evs)
	if !res.OK || res.Revision == nil || res.Revision.ID != 1 || res.Revision.Message != "首次应用" || res.Errors == nil || res.Notices == nil {
		t.Errorf("结果 = %+v", res)
	}
	if strings.Contains(raw, "SECRET123456") {
		t.Error("事件流泄露了订阅地址")
	}

	// 没有修改
	_, _, evs = e.applySSE("")
	if r := lastResult(t, evs); !r.OK || !r.Unchanged || len(evs) != 1 {
		t.Errorf("无修改：%+v %v", r, evs)
	}

	// 状态：已应用、没有待应用修改
	_, b := e.do("GET", "/api/state", nil)
	var st stateResp
	json.Unmarshal(b, &st)
	if st.AppliedRevisionID != 1 || len(st.Pending) != 0 {
		t.Errorf("state = %s", b)
	}
	if code, b := e.do("GET", "/api/applied", nil); code != 200 || !strings.Contains(string(b), `"revisionId":1`) {
		t.Errorf("applied = %d %s", code, b)
	}

	// 校验失败：定位到条目
	rules := snap().Rules
	rules[0].Value = "bad"
	e.putRules("1", rules)
	_, b = e.do("POST", "/api/validate", nil)
	if !strings.Contains(string(b), `"id":"r1"`) {
		t.Errorf("validate = %s", b)
	}
	_, _, evs = e.applySSE("")
	if r := lastResult(t, evs); r.OK || len(r.Errors) != 1 || r.Errors[0].ID != "r1" {
		t.Errorf("校验失败：%+v", r)
	}
	var last apply.Event
	json.Unmarshal([]byte(evs[len(evs)-2].data), &last)
	if last.Step != apply.StepValidate || len(last.Errors) != 1 {
		t.Errorf("失败步骤事件 = %+v", last)
	}

	// 热加载失败：错误进结果
	rules[0].Value = "ok.com"
	e.putRules("2", rules)
	if _, b := e.do("POST", "/api/validate", nil); string(b) != "{\"errors\":[]}\n" {
		t.Errorf("validate = %s", b)
	}
	e.k.applyErr = errors.New("内核返回错误")
	_, _, evs = e.applySSE("")
	if r := lastResult(t, evs); r.OK || !strings.Contains(r.Errors[0].Message, "内核返回错误") {
		t.Errorf("热加载失败：%+v", r)
	}
}

func TestApplyLocked(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.k.block = make(chan struct{})
	e.k.entered = make(chan struct{})
	done := make(chan []sseEvent)
	go func() {
		_, _, evs := e.applySSE("")
		done <- evs
	}()
	<-e.k.entered
	if code, b := e.do("POST", "/api/apply", nil); code != 423 || errCode(t, b).Code != "locked" {
		t.Errorf("并发应用：%d %s", code, b)
	}
	close(e.k.block)
	if r := lastResult(t, <-done); !r.OK {
		t.Errorf("第一次应用 = %+v", r)
	}
}

func TestDiscardAndAutoApply(t *testing.T) {
	e := newEnv(t)
	e.login()
	if code, b := e.do("POST", "/api/discard", nil, "If-Match", "1"); code != 422 {
		t.Errorf("未应用时丢弃：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/state/auto-apply", map[string]bool{"on": true}); code != 422 {
		t.Errorf("未应用时开自动应用：%d %s", code, b)
	}
	e.applySSE("")
	rules := snap().Rules
	rules[0].Value = "changed.com"
	e.putRules("1", rules)
	if _, b := e.do("GET", "/api/diff", nil); !strings.Contains(string(b), "modified") {
		t.Errorf("diff = %s", b)
	}
	if code, _ := e.do("POST", "/api/discard", nil); code != 400 {
		t.Error("丢弃也必须带 If-Match")
	}
	if code, b := e.do("POST", "/api/discard", nil, "If-Match", "1"); code != 409 {
		t.Errorf("旧版本丢弃：%d %s", code, b)
	}
	if code, b := e.do("POST", "/api/discard", nil, "If-Match", "2"); code != 200 || string(b) != "{\"version\":3}\n" {
		t.Errorf("丢弃：%d %s", code, b)
	}
	if _, b := e.do("GET", "/api/diff", nil); string(b) != "[]\n" {
		t.Errorf("丢弃后 diff = %s", b)
	}
	if code, _ := e.do("PUT", "/api/state/auto-apply", map[string]bool{"on": true}); code != 200 {
		t.Error("开启自动应用失败")
	}
	_, b := e.do("GET", "/api/state", nil)
	if !strings.Contains(string(b), `"autoApply":true`) {
		t.Errorf("state = %s", b)
	}
}

func TestNotInitialized(t *testing.T) {
	st, _ := store.Open(context.Background(), filepath.Join(t.TempDir(), "j.db"))
	defer st.Close()
	SetPassword(context.Background(), st, "secret-pw")
	s := &Server{Store: st, Applier: &apply.Applier{Store: st, Kernel: &fakeKernel{}, ConfigPath: filepath.Join(t.TempDir(), "c.yaml")}}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	e := &env{t: t, srv: srv, c: &http.Client{Jar: jar}, st: st}
	e.login()
	for _, p := range []string{"/api/state", "/api/working", "/api/diff", "/api/preview"} {
		if code, b := e.do("GET", p, nil); code != 503 || errCode(t, b).Code != "not_initialized" {
			t.Errorf("%s：%d %s", p, code, b)
		}
	}
	if code, _ := e.do("POST", "/api/validate", nil); code != 503 {
		t.Errorf("validate：%d", code)
	}
	_, _, evs := e.applySSE("")
	if r := lastResult(t, evs); r.OK || !strings.Contains(r.Errors[0].Message, "junction init") {
		t.Errorf("apply：%+v", r)
	}
}

func TestKernelInfo(t *testing.T) {
	e := newEnv(t)
	e.login()
	if _, b := e.do("GET", "/api/kernel", nil); string(b) != `{"active":"mihomo","controlled":false,"running":false,"version":"","since":0,"failures":0}`+"\n" {
		t.Errorf("没有看门狗：%s", b)
	}
	if _, b := e.do("POST", "/api/kernel/check", nil); string(b) != `{"active":"mihomo","controlled":false,"running":false,"version":"","since":0,"failures":0}`+"\n" {
		t.Errorf("没有看门狗时重试：%s", b)
	}

	st := e.st
	for _, c := range []struct {
		what string
		down bool
		want string
	}{
		{"内核正常", false, `{"active":"mihomo","controlled":false,"running":true,"version":"v1.19.34","since":1000,"failures":0}`},
		{"内核没有响应", true, `{"active":"mihomo","controlled":false,"running":false,"version":"","since":1000,"failures":1,"lastError":"连不上内核 API","service":{"activeState":"failed","subState":"failed","restarts":3}}`},
	} {
		t.Run(c.what, func(t *testing.T) {
			up := !c.down
			wd := watchdog.New(func(context.Context) (string, error) {
				if up {
					return "v1.19.34", nil
				}
				return "", errors.New("连不上内核 API")
			})
			wd.Service = func(context.Context) (watchdog.Service, error) {
				return watchdog.Service{ActiveState: "failed", SubState: "failed", Restarts: 3}, nil
			}
			wd.Now = func() time.Time { return time.UnixMilli(1000) }
			wd.Threshold = 1
			wd.Check(context.Background())
			s := &Server{Store: st, Applier: &apply.Applier{Store: st, Kernel: e.k}, Watchdog: wd}
			srv := httptest.NewServer(s.Handler())
			defer srv.Close()
			jar, _ := cookiejar.New(nil)
			e2 := &env{t: t, srv: srv, c: &http.Client{Jar: jar}, st: st}
			e2.login()
			if _, b := e2.do("GET", "/api/kernel", nil); string(b) != c.want+"\n" {
				t.Errorf("kernel = %s，期望 %s", b, c.want)
			}
			// 重试会立刻探测一次：内核恢复后马上反映出来
			up = !up
			wd.Check(context.Background())
			_, got := e2.do("POST", "/api/kernel/check", nil)
			var resp kernelResp
			err := json.Unmarshal(got, &resp)
			switch {
			case err != nil:
				t.Errorf("重试后 = %s（%v）", got, err)
			case up && (!resp.Running || resp.Version != "v1.19.34" || resp.Service != nil):
				t.Errorf("内核恢复后重试 = %+v", resp)
			case !up && (resp.Running || resp.Version != "" || resp.Service == nil):
				t.Errorf("内核没有响应后重试 = %+v", resp)
			}
		})
	}
}

type fakeController struct {
	restarts int
	err      error
}

func (c *fakeController) Status(context.Context) (controller.Status, error) {
	return controller.Status{}, nil
}
func (c *fakeController) Reload(context.Context) error         { return nil }
func (c *fakeController) Update(context.Context, string) error { return nil }
func (c *fakeController) Restart(context.Context) error {
	c.restarts++
	return c.err
}

func TestRestartKernel(t *testing.T) {
	e := newEnv(t)
	e.login()
	// 没有监管者：不能从网页重启，说明原因
	if code, b := e.do("POST", "/api/kernel/restart", nil); code != 422 || errCode(t, b).Code != "unsupported" {
		t.Errorf("没有监管者：%d %s", code, b)
	}

	for _, c := range []struct {
		what string
		err  error
		code int
	}{
		{"经监管者重启", nil, 200},
		{"监管者重启失败时带上原因", errors.New("没有权限控制内核服务"), 502},
	} {
		t.Run(c.what, func(t *testing.T) {
			ctl := &fakeController{err: c.err}
			s := &Server{Store: e.st, Applier: &apply.Applier{Store: e.st, Kernel: e.k}, Controller: ctl}
			srv := httptest.NewServer(s.Handler())
			defer srv.Close()
			jar, _ := cookiejar.New(nil)
			e2 := &env{t: t, srv: srv, c: &http.Client{Jar: jar}, st: e.st}
			e2.login()
			code, b := e2.do("POST", "/api/kernel/restart", nil)
			if code != c.code || ctl.restarts != 1 || (c.err != nil && !strings.Contains(string(b), c.err.Error())) {
				t.Errorf("status = %d，body = %s，重启调用 %d 次", code, b, ctl.restarts)
			}
			if _, b := e2.do("GET", "/api/kernel", nil); !strings.Contains(string(b), `"controlled":true`) {
				t.Errorf("有监管者时 /api/kernel = %s", b)
			}
		})
	}
}

func TestPutBaseSettings(t *testing.T) {
	e := newEnv(t)
	e.login()
	b := snap().BaseSettings
	b.TUN.Enable, b.TUN.AutoRoute = true, true
	if code, b := e.do("PUT", "/api/base-settings", b, "If-Match", "1"); code != 200 || string(b) != "{\"version\":2}\n" {
		t.Fatalf("保存：%d %s", code, b)
	}
	w, _ := e.st.Working(context.Background())
	if !w.Snapshot.BaseSettings.TUN.Enable || len(w.Snapshot.Rules) != 2 {
		t.Errorf("通用设置未保存或影响了规则：%+v", w.Snapshot)
	}
	b.DNS.Mode = "weird"
	code, body := e.do("PUT", "/api/base-settings", b, "If-Match", "2")
	if ae := errCode(t, body); code != 422 || ae.Errors[0].Entity != model.ValidateBase {
		t.Errorf("非法设置：%d %s", code, body)
	}
	if code, _ := e.do("PUT", "/api/base-settings", b, "If-Match", "1"); code != 409 {
		t.Errorf("旧版本：%d", code)
	}
	if code, _ := e.do("PUT", "/api/base-settings", "x", "If-Match", "2"); code != 400 {
		t.Errorf("坏请求：%d", code)
	}
}

func TestGroupsAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	g := model.Group{Name: "香港", Type: model.GroupURLTest, Providers: []string{"s1"}, Filter: "港|HK", TestURL: "https://www.gstatic.com/generate_204", TestInterval: 300}
	code, b := e.do("POST", "/api/groups", g, "If-Match", "1")
	var created struct {
		Version int64
		ID      string
	}
	json.Unmarshal(b, &created)
	if code != 200 || created.Version != 2 || !strings.HasPrefix(created.ID, "g_") {
		t.Fatalf("新建：%d %s", code, b)
	}
	w, _ := e.st.Working(context.Background())
	if len(w.Snapshot.Groups) != 2 || w.Snapshot.Groups[1].Order != 1 || w.Snapshot.Groups[1].Name != "香港" {
		t.Errorf("新建后分组 = %+v", w.Snapshot.Groups)
	}

	g.Filter = "(?<=港"
	if code, b := e.do("PUT", "/api/groups/"+created.ID, g, "If-Match", "2"); code != 422 || !strings.Contains(string(b), "节点筛选不是合法的正则") {
		t.Errorf("非法正则：%d %s", code, b)
	}
	g.Filter, g.Name = "港", "香港节点"
	if code, b := e.do("PUT", "/api/groups/"+created.ID, g, "If-Match", "2"); code != 200 {
		t.Errorf("修改：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/groups/nope", g, "If-Match", "3"); code != 404 || errCode(t, b).Code != "not_found" {
		t.Errorf("修改不存在的分组：%d %s", code, b)
	}

	if code, _ := e.do("PUT", "/api/groups/order", []string{created.ID}, "If-Match", "3"); code != 422 {
		t.Error("排序列表不完整应被拒绝")
	}
	if code, _ := e.do("PUT", "/api/groups/order", []string{created.ID, "x"}, "If-Match", "3"); code != 422 {
		t.Error("排序列表含未知 ID 应被拒绝")
	}
	if code, b := e.do("PUT", "/api/groups/order", []string{created.ID, "g1"}, "If-Match", "3"); code != 200 {
		t.Fatalf("排序：%d %s", code, b)
	}
	w, _ = e.st.Working(context.Background())
	ord := map[string]int{}
	for _, x := range w.Snapshot.Groups {
		ord[x.ID] = x.Order
	}
	if ord[created.ID] != 0 || ord["g1"] != 1 {
		t.Errorf("排序结果 = %v", ord)
	}

	// g1 被规则 r1 引用，不能删
	if code, b := e.do("DELETE", "/api/groups/g1", nil, "If-Match", "4"); code != 422 || !strings.Contains(string(b), "该分组仍被引用：规则") {
		t.Errorf("删除被引用的分组：%d %s", code, b)
	}
	if code, b := e.do("DELETE", "/api/groups/"+created.ID, nil, "If-Match", "4"); code != 200 {
		t.Errorf("删除：%d %s", code, b)
	}
	if code, _ := e.do("DELETE", "/api/groups/"+created.ID, nil, "If-Match", "5"); code != 404 {
		t.Error("重复删除应返回 404")
	}
	for _, c := range []struct{ method, path string }{{"POST", "/api/groups"}, {"PUT", "/api/groups/g1"}, {"PUT", "/api/groups/order"}} {
		if code, _ := e.do(c.method, c.path, "x", "If-Match", "5"); code != 400 {
			t.Errorf("%s %s 坏请求：%d", c.method, c.path, code)
		}
	}
}

func TestGroupRefs(t *testing.T) {
	s := snap()
	s.Groups = append(s.Groups, model.Group{ID: "g2", Name: "外层", Members: []string{"g1"}})
	s.Subscriptions[0].ViaGroup = "g1"
	s.Subscriptions[0].DialerGroup = "g1"
	s.RuleSets = []model.RuleSet{{ID: "rs", Name: "cn", ViaGroup: "g1"}}
	refs := groupRefs(s, "g1")
	want := []string{"分组「外层」", "规则 DOMAIN,a.com,代理", "订阅「机场」的拉取分组", "订阅「机场」的前置代理", "规则集「cn」的拉取分组"}
	if strings.Join(refs, ";") != strings.Join(want, ";") {
		t.Errorf("refs = %v", refs)
	}
	s.Rules = append(s.Rules, s.Rules[0], s.Rules[0])
	e := newEnv(t)
	e.login()
	e.st.SaveWorking(context.Background(), s, 1)
	if _, b := e.do("DELETE", "/api/groups/g1", nil, "If-Match", "2"); !strings.Contains(string(b), "等 7 处") {
		t.Errorf("超过 3 处引用：%s", b)
	}
}
