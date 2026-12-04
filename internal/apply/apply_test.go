package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// fakeKernel 的“配置”就是规则值拼成的文本；每次 Apply 记下当时磁盘上的配置内容。
type fakeKernel struct {
	renderErr   error
	validateErr []model.ValidationError
	applyErrs   []error // 依次返回，用完后返回 nil
	block       chan struct{}

	mu        sync.Mutex
	validated []string
	loaded    []string

	cacheDir   string
	refreshErr error
	subsErr    error
	nodes      map[string]int
	refreshed  []string
	via        kernel.Dial
	viaChain   string
	viaErr     error
	viaGroups  []string
}

func (k *fakeKernel) GroupDialer(_ context.Context, _ model.Snapshot, id string) (kernel.Dial, string, error) {
	k.mu.Lock()
	k.viaGroups = append(k.viaGroups, id)
	k.mu.Unlock()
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
	return filepath.Join(k.cacheDir, "providers", "proxy", id+".yaml")
}

func (k *fakeKernel) RefreshSubscription(_ context.Context, name string) error {
	k.refreshed = append(k.refreshed, name)
	return k.refreshErr
}

func (k *fakeKernel) Subscriptions(context.Context) (map[string]kernel.SubscriptionInfo, error) {
	out := map[string]kernel.SubscriptionInfo{}
	for n, c := range k.nodes {
		out[n] = kernel.SubscriptionInfo{Nodes: c}
	}
	return out, k.subsErr
}

func (k *fakeKernel) Render(s model.Snapshot, _ kernel.RenderOptions) (kernel.RenderResult, error) {
	if k.renderErr != nil {
		return kernel.RenderResult{}, k.renderErr
	}
	var vals []string
	for _, r := range s.Rules {
		vals = append(vals, r.Value)
	}
	return kernel.RenderResult{Config: []byte(strings.Join(vals, ","))}, nil
}

func (k *fakeKernel) Validate(_ context.Context, path string, _ []kernel.LineRef) []model.ValidationError {
	b, _ := os.ReadFile(path)
	k.mu.Lock()
	k.validated = append(k.validated, string(b))
	k.mu.Unlock()
	return k.validateErr
}

func (k *fakeKernel) Apply(ctx context.Context, path string) error {
	if k.block != nil {
		<-k.block
	}
	b, _ := os.ReadFile(path)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.loaded = append(k.loaded, string(b))
	if len(k.applyErrs) == 0 {
		return nil
	}
	err := k.applyErrs[0]
	k.applyErrs = k.applyErrs[1:]
	return err
}

type fixture struct {
	a    *Applier
	k    *fakeKernel
	st   *store.Store
	path string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "junction.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.SaveWorking(context.Background(), snap("a.com"), 0); err != nil {
		t.Fatal(err)
	}
	k := &fakeKernel{cacheDir: dir}
	path := filepath.Join(dir, "config.yaml")
	return fixture{
		a: &Applier{Store: st, Kernel: k, ConfigPath: path, ReloadTimeout: 50 * time.Millisecond,
			Now: func() time.Time { return time.UnixMilli(1000) }},
		k: k, st: st, path: path,
	}
}

func snap(value string) model.Snapshot {
	return model.Snapshot{
		Rules:        []model.Rule{{ID: "r1", Type: model.RuleDomain, Value: value, Target: "DIRECT", Enabled: true}},
		BaseSettings: model.BaseSettings{MixedPort: 7890, LogLevel: "info"},
	}
}

func (f fixture) edit(t *testing.T, value string) {
	t.Helper()
	w, err := f.st.Working(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.SaveWorking(context.Background(), snap(value), w.Version); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) disk(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f fixture) appliedValue(t *testing.T) string {
	t.Helper()
	st, err := f.st.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.st.Revision(context.Background(), st.AppliedRevisionID)
	if err != nil {
		t.Fatal(err)
	}
	return r.Snapshot.Rules[0].Value
}

func record(evs *[]Event) func(Event) {
	return func(e Event) { *evs = append(*evs, e) }
}

func steps(evs []Event) []string {
	var out []string
	for _, e := range evs {
		s := string(e.Step)
		if e.Done {
			s += "✓"
		}
		out = append(out, s)
	}
	return out
}

func TestApplySuccess(t *testing.T) {
	f := newFixture(t)
	var evs []Event
	res, err := f.a.Apply(context.Background(), "", record(&evs))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"render", "render✓", "validate", "validate✓", "write-cache", "write-cache✓", "write", "write✓", "reload", "reload✓", "record", "record✓"}
	if got := steps(evs); !slices.Equal(got, want) {
		t.Errorf("事件 = %v，期望 %v", got, want)
	}
	if res.Unchanged || res.Revision == nil || res.Revision.ID != 1 || res.Revision.Message != "更新配置" ||
		res.Revision.Kernel != "mihomo" || res.Revision.CreatedAt != 1000 || res.Revision.RenderedConfig != "a.com" {
		t.Errorf("结果 = %+v", res)
	}
	if f.disk(t) != "a.com" || !slices.Equal(f.k.loaded, []string{"a.com"}) || !slices.Equal(f.k.validated, []string{"a.com"}) {
		t.Errorf("磁盘 %q，加载 %v，校验 %v", f.disk(t), f.k.loaded, f.k.validated)
	}
	if fi, _ := os.Stat(f.path); fi.Mode().Perm() != 0o600 {
		t.Errorf("配置文件权限 %o", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(f.path))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("留下了临时文件 %s", e.Name())
		}
	}

	f.edit(t, "b.com")
	res, err = f.a.Apply(context.Background(), "改规则", nil)
	if err != nil || res.Revision.ID != 2 || res.Revision.Message != "改规则" || f.appliedValue(t) != "b.com" {
		t.Fatalf("第二次应用：%+v %v", res, err)
	}
}

func TestApplyUnchanged(t *testing.T) {
	f := newFixture(t)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	// 改了再改回来，哈希不变
	f.edit(t, "x.com")
	f.edit(t, "a.com")
	var evs []Event
	res, err := f.a.Apply(context.Background(), "", record(&evs))
	if err != nil || !res.Unchanged || res.Revision != nil || len(evs) != 0 || len(f.k.loaded) != 1 {
		t.Fatalf("res=%+v err=%v 事件=%v 加载=%v", res, err, evs, f.k.loaded)
	}
}

func TestApplyInvalid(t *testing.T) {
	ruleErr := model.ValidationError{Entity: model.ValidateRule, ID: "r1", Line: 3, Message: "规则值不合法"}
	cases := []struct {
		name     string
		setup    func(*fakeKernel)
		step     Step
		wantMsg  string
		validate int
	}{
		{"渲染失败", func(k *fakeKernel) { k.renderErr = errors.New("生成 mihomo 配置：坏了") }, StepRender, "生成 mihomo 配置：坏了", 0},
		{"校验失败", func(k *fakeKernel) { k.validateErr = []model.ValidationError{ruleErr} }, StepValidate, "规则值不合法", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
				t.Fatal(err)
			}
			f.edit(t, "bad")
			c.setup(f.k)
			var evs []Event
			_, err := f.a.Apply(context.Background(), "", record(&evs))
			var inv *InvalidError
			if !errors.As(err, &inv) || len(inv.Errors) != 1 || inv.Errors[0].Message != c.wantMsg {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(err.Error(), c.wantMsg) {
				t.Errorf("Error() = %q", err.Error())
			}
			last := evs[len(evs)-1]
			if last.Step != c.step || !last.Done || len(last.Errors) != 1 {
				t.Errorf("最后一个事件 = %+v", last)
			}
			if f.disk(t) != "a.com" || len(f.k.loaded) != 1 || f.appliedValue(t) != "a.com" {
				t.Errorf("失败后不应影响运行中的配置：磁盘 %q 加载 %v", f.disk(t), f.k.loaded)
			}
			if w, _ := f.st.Working(context.Background()); w.Snapshot.Rules[0].Value != "bad" {
				t.Error("工作副本应保留")
			}
		})
	}
	if (&InvalidError{}).Error() != "配置校验失败" {
		t.Error("空错误的 Error()")
	}
}

// 部署方式不能建 TUN 时，开着 TUN 的配置在渲染前就被拒绝，运行中的配置不受影响（决策 D43）。
func TestApplyNoTUN(t *testing.T) {
	f := newFixture(t)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	f.a.NoTUN = true
	w, _ := f.st.Working(context.Background())
	sn := w.Snapshot
	sn.BaseSettings.TUN.Enable = true
	if _, err := f.st.SaveWorking(context.Background(), sn, w.Version); err != nil {
		t.Fatal(err)
	}
	var evs []Event
	_, err := f.a.Apply(context.Background(), "", record(&evs))
	var inv *InvalidError
	if !errors.As(err, &inv) || len(inv.Errors) != 1 || inv.Errors[0] != ErrTUNUnsupported {
		t.Fatalf("err = %v", err)
	}
	if got := steps(evs); !slices.Equal(got, []string{"render", "render✓"}) {
		t.Errorf("事件 = %v", got)
	}
	if len(f.k.loaded) != 1 || f.disk(t) != "a.com" {
		t.Errorf("不应影响运行中的配置：加载 %v", f.k.loaded)
	}

	// 关掉 TUN 后照常应用
	sn.BaseSettings.TUN.Enable = false
	sn.Rules[0].Value = "b.com"
	w, _ = f.st.Working(context.Background())
	if _, err := f.st.SaveWorking(context.Background(), sn, w.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string { return "i/o timeout" }
func (timeoutErr) Timeout() bool { return true }

func TestApplyReloadFailure(t *testing.T) {
	explicit := errors.New("热加载失败：内核返回错误（HTTP 400）")
	timeout := context.DeadlineExceeded
	cases := []struct {
		name       string
		errs       []error
		wantOK     bool
		wantLoaded []string
		wantDisk   string
		wantErr    string
	}{
		{"超时后重试成功", []error{timeout}, true, []string{"b.com", "b.com"}, "b.com", ""},
		{"网络超时后重试成功", []error{timeoutErr{}}, true, []string{"b.com", "b.com"}, "b.com", ""},
		{"重试仍超时则恢复上一版", []error{timeout, timeout}, false, []string{"b.com", "b.com", "a.com"}, "a.com", "已恢复上一版配置"},
		{"明确失败直接恢复上一版", []error{explicit}, false, []string{"b.com", "a.com"}, "a.com", "已恢复上一版配置"},
		{"恢复后加载也失败", []error{explicit, explicit}, false, []string{"b.com", "a.com"}, "a.com", "重新加载失败"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
				t.Fatal(err)
			}
			f.k.loaded = nil
			f.edit(t, "b.com")
			f.k.applyErrs = c.errs
			res, err := f.a.Apply(context.Background(), "", nil)
			if (err == nil) != c.wantOK {
				t.Fatalf("err = %v", err)
			}
			if err != nil && !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("err = %v，期望包含 %q", err, c.wantErr)
			}
			if !slices.Equal(f.k.loaded, c.wantLoaded) || f.disk(t) != c.wantDisk {
				t.Errorf("加载 %v 磁盘 %q", f.k.loaded, f.disk(t))
			}
			wantApplied := "a.com"
			if c.wantOK {
				wantApplied = "b.com"
				if res.Revision == nil || res.Revision.ID != 2 {
					t.Errorf("res = %+v", res)
				}
			}
			if f.appliedValue(t) != wantApplied {
				t.Errorf("已应用版本 = %q", f.appliedValue(t))
			}
		})
	}
}

func TestApplyFirstReloadFails(t *testing.T) {
	f := newFixture(t)
	f.k.applyErrs = []error{errors.New("连不上内核")}
	_, err := f.a.Apply(context.Background(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "运行中的配置未改变") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(f.path); !os.IsNotExist(err) {
		t.Error("首次应用失败后不应留下配置文件")
	}
	if _, err := f.st.State(context.Background()); !errors.Is(err, store.ErrNotFound) {
		t.Error("不应记录版本")
	}
}

func TestApplyBusy(t *testing.T) {
	f := newFixture(t)
	f.k.block = make(chan struct{})
	done := make(chan error)
	started := make(chan struct{})
	go func() {
		_, err := f.a.Apply(context.Background(), "", func(e Event) {
			if e.Step == StepReload && !e.Done {
				close(started)
			}
		})
		done <- err
	}()
	<-started
	if _, err := f.a.Apply(context.Background(), "", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("并发应用 err = %v，期望 ErrBusy", err)
	}
	close(f.k.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Errorf("完成后应能再次应用：%v", err)
	}
}

func TestApplyEditsDuringApplyStayPending(t *testing.T) {
	f := newFixture(t)
	f.k.block = make(chan struct{})
	done := make(chan error)
	started := make(chan struct{})
	go func() {
		_, err := f.a.Apply(context.Background(), "", func(e Event) {
			if e.Step == StepReload && !e.Done {
				close(started)
			}
		})
		done <- err
	}()
	<-started
	f.edit(t, "during.com")
	close(f.k.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if f.appliedValue(t) != "a.com" {
		t.Errorf("应用的应是开始时的快照，实际 %q", f.appliedValue(t))
	}
	f.k.block = nil
	res, err := f.a.Apply(context.Background(), "", nil)
	if err != nil || res.Unchanged || f.appliedValue(t) != "during.com" {
		t.Errorf("应用期间的修改应留待下次：%+v %v", res, err)
	}
}

func TestApplyStoreErrors(t *testing.T) {
	f := newFixture(t)
	f.st.Close()
	if _, err := f.a.Apply(context.Background(), "", nil); err == nil {
		t.Error("数据库不可用时应报错")
	}

	g := newFixture(t)
	g.a.ConfigPath = filepath.Join(t.TempDir(), "missing", "config.yaml")
	_, err := g.a.Apply(context.Background(), "", nil)
	var inv *InvalidError
	if !errors.As(err, &inv) || !strings.Contains(inv.Errors[0].Message, "临时文件") {
		t.Errorf("配置目录不存在时 err = %v", err)
	}
}

func TestValidateOnly(t *testing.T) {
	f := newFixture(t)
	if errs, err := f.a.Validate(context.Background()); err != nil || errs != nil || len(f.k.validated) != 1 {
		t.Fatalf("errs=%v err=%v", errs, err)
	}
	if _, err := os.Stat(f.path); !os.IsNotExist(err) || len(f.k.loaded) != 0 {
		t.Error("只校验不应写正式配置或加载")
	}
	f.k.validateErr = []model.ValidationError{{Entity: model.ValidateRule, ID: "r1", Message: "坏"}}
	if errs, _ := f.a.Validate(context.Background()); len(errs) != 1 || errs[0].ID != "r1" {
		t.Errorf("errs = %v", errs)
	}
	f.k.renderErr = errors.New("渲染失败")
	if errs, _ := f.a.Validate(context.Background()); len(errs) != 1 || errs[0].Message != "渲染失败" {
		t.Errorf("errs = %v", errs)
	}
	f.st.Close()
	if _, err := f.a.Validate(context.Background()); err == nil {
		t.Error("数据库不可用时应报错")
	}
}

func TestLoad(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.a.Apply(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	f.edit(t, "pending.com") // 工作副本里有一处没应用的修改

	var evs []Event
	if err := f.a.Load(ctx, snap("b.com"), snap("a.com"), true, nil, record(&evs), nil); err != nil {
		t.Fatalf("err = %v", err)
	}
	// 内核换成新配置；工作副本、已应用版本都不变，也没有“记录版本”这一步
	if f.disk(t) != "b.com" || !slices.Equal(f.k.loaded, []string{"a.com", "b.com"}) {
		t.Errorf("磁盘 %q，加载 %v", f.disk(t), f.k.loaded)
	}
	if w, _ := f.st.Working(ctx); w.Version != 2 || w.Snapshot.Rules[0].Value != "pending.com" {
		t.Errorf("工作副本被改动了：%+v", w)
	}
	if f.appliedValue(t) != "a.com" {
		t.Errorf("已应用版本 = %q", f.appliedValue(t))
	}
	if want := []string{"render", "render✓", "validate", "validate✓", "write-cache", "write-cache✓", "write", "write✓", "reload", "reload✓"}; !slices.Equal(steps(evs), want) {
		t.Errorf("步骤 = %v", steps(evs))
	}
}

func TestLoadCaches(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	target := snap("a.com")
	target.Subscriptions = []model.Subscription{{ID: "s1", Name: "A", URL: "https://example.com/a", Enabled: true}}
	staged := map[string]store.Staged{"s1": {SubscriptionID: "s1", URL: "https://example.com/a", Content: []byte("proxies: []"), FilteredCount: 1}}
	// 内核之前跑的配置里有另一个订阅 s2，缓存文件还在
	prev := snap("old.com")
	prev.Subscriptions = []model.Subscription{{ID: "s2", Name: "B", URL: "https://example.com/b", Enabled: true}}
	os.MkdirAll(filepath.Dir(f.k.SubscriptionCache("s2")), 0o700)
	os.WriteFile(f.k.SubscriptionCache("s2"), []byte("old"), 0o600)

	if err := f.a.Load(ctx, target, prev, true, staged, nil, nil); err != nil {
		t.Fatalf("err = %v", err)
	}
	// 事先拉取好的订阅内容写进了缓存；用不到的旧缓存被清掉；暂存表不动
	if b, err := os.ReadFile(f.k.SubscriptionCache("s1")); err != nil || string(b) != "proxies: []" {
		t.Errorf("订阅缓存 = %q（%v）", b, err)
	}
	if _, err := os.Stat(f.k.SubscriptionCache("s2")); !os.IsNotExist(err) {
		t.Errorf("s2 的旧缓存还在（%v）", err)
	}
	if all, _ := f.st.StagedAll(ctx); len(all) != 0 {
		t.Errorf("暂存被改动了：%v", all)
	}
}

func TestLoadFailures(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.a.Apply(ctx, "", nil); err != nil {
		t.Fatal(err)
	}

	// 校验不过：配置文件和内核都不动
	var invalid *InvalidError
	f.k.validateErr = []model.ValidationError{{Entity: model.ValidateRule, ID: "r1", Message: "坏"}}
	if err := f.a.Load(ctx, snap("b.com"), snap("a.com"), true, nil, nil, nil); !errors.As(err, &invalid) {
		t.Fatalf("err = %v，期望 InvalidError", err)
	}
	if f.disk(t) != "a.com" || len(f.k.loaded) != 1 {
		t.Errorf("校验失败后配置变了：磁盘 %q，加载 %v", f.disk(t), f.k.loaded)
	}

	// 热加载失败：配置文件恢复成内核正在跑的那一份
	f.k.validateErr = nil
	f.k.applyErrs = []error{errors.New("热加载失败")}
	if err := f.a.Load(ctx, snap("b.com"), snap("a.com"), true, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "已恢复上一版配置") {
		t.Fatalf("err = %v", err)
	}
	if f.disk(t) != "a.com" || !slices.Equal(f.k.loaded, []string{"a.com", "b.com", "a.com"}) {
		t.Errorf("磁盘 %q，加载 %v", f.disk(t), f.k.loaded)
	}

	// 正在应用时不能加载
	f.edit(t, "c.com")
	f.k.block = make(chan struct{})
	started, done := make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := f.a.Apply(ctx, "", func(e Event) {
			if e.Step == StepReload && !e.Done {
				close(started)
			}
		})
		done <- err
	}()
	<-started
	if err := f.a.Load(ctx, snap("b.com"), snap("a.com"), true, nil, nil, nil); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v，期望 ErrBusy", err)
	}
	close(f.k.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestValidateSnapshot(t *testing.T) {
	f := newFixture(t)
	if errs, err := f.a.ValidateSnapshot(context.Background(), snap("b.com")); err != nil || errs != nil || len(f.k.validated) != 1 || string(f.k.validated[0]) != "b.com" {
		t.Fatalf("errs=%v err=%v 校验 %v", errs, err, f.k.validated)
	}
	if _, err := os.Stat(f.path); !os.IsNotExist(err) {
		t.Error("只校验不应写正式配置")
	}
	f.k.renderErr = errors.New("渲染失败")
	if errs, _ := f.a.ValidateSnapshot(context.Background(), snap("b.com")); len(errs) != 1 || errs[0].Message != "渲染失败" {
		t.Errorf("errs = %v", errs)
	}
}

func TestLoadBefore(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.a.Apply(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	// before 失败：配置文件、内核都不动
	err := f.a.Load(ctx, snap("b.com"), snap("a.com"), true, nil, nil, func() error { return errors.New("替换数据库失败") })
	if err == nil || err.Error() != "替换数据库失败" || f.disk(t) != "a.com" || len(f.k.loaded) != 1 {
		t.Errorf("err = %v，磁盘 %q，加载 %v", err, f.disk(t), f.k.loaded)
	}
	// before 在拿到锁之后、任何步骤之前执行
	var order []string
	err = f.a.Load(ctx, snap("b.com"), snap("a.com"), true, nil, func(e Event) {
		if !e.Done {
			order = append(order, string(e.Step))
		}
	}, func() error { order = append(order, "before"); return nil })
	if err != nil || !slices.Equal(order, []string{"before", "render", "validate", "write-cache", "write", "reload"}) {
		t.Errorf("err = %v，顺序 %v", err, order)
	}
}
