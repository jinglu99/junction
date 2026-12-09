package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

func withSub(f fixture, t *testing.T, url string, enabled bool) {
	t.Helper()
	w, _ := f.st.Working(context.Background())
	s := w.Snapshot
	s.Subscriptions = []model.Subscription{{ID: "s1", Name: "机场", URL: url, Interval: 3600, Enabled: enabled}}
	if _, err := f.st.SaveWorking(context.Background(), s, w.Version); err != nil {
		t.Fatal(err)
	}
}

func stage(f fixture, t *testing.T, url, content string, n int) {
	t.Helper()
	if err := f.st.Stage(context.Background(), store.Staged{SubscriptionID: "s1", URL: url, Content: []byte(content), FilteredCount: n}); err != nil {
		t.Fatal(err)
	}
}

func cache(f fixture) string {
	b, err := os.ReadFile(f.k.SubscriptionCache("s1"))
	if err != nil {
		return "<无>"
	}
	return string(b)
}

func staged(f fixture) []string {
	m, _ := f.st.StagedAll(context.Background())
	var ids []string
	for id := range m {
		ids = append(ids, id)
	}
	return ids
}

func TestWriteCacheAndNodeCheck(t *testing.T) {
	cases := []struct {
		name       string
		nodes      int
		refreshErr error
		subsErr    error
		level      string
		title      string
		rollback   bool
	}{
		{"节点数一致", 3, nil, nil, "success", "订阅「机场」：3 个节点，与预检一致", false},
		{"节点数不一致", 2, nil, nil, "warning", "订阅「机场」：预检 3 个 / 内核 2 个", false},
		{"内核 0 个节点", 0, nil, nil, "error", "订阅「机场」：内核拿到 0 个节点", true},
		{"内核拉取失败", 3, errors.New("timeout"), nil, "warning", "订阅「机场」：内核拉取失败，当前使用的是预检内容", false},
		{"读不到节点数", 3, nil, errors.New("api down"), "warning", "订阅「机场」：无法读取内核里的节点数", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
				t.Fatal(err)
			}
			withSub(f, t, "https://sub/1", true)
			stage(f, t, "https://sub/1", "CONTENT-1", 3)
			f.k.nodes = map[string]int{"机场": c.nodes}
			f.k.refreshErr, f.k.subsErr = c.refreshErr, c.subsErr
			res, err := f.a.Apply(context.Background(), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if cache(f) != "CONTENT-1" || len(staged(f)) != 0 || !slices.Equal(f.k.refreshed, []string{"机场"}) {
				t.Errorf("缓存 %q 暂存 %v 刷新 %v", cache(f), staged(f), f.k.refreshed)
			}
			if len(res.Notices) != 1 || res.Notices[0].Level != c.level || res.Notices[0].Title != c.title || (res.Notices[0].RollbackTo == 1) != c.rollback {
				t.Errorf("提示 = %+v", res.Notices)
			}
		})
	}
}

func TestWriteCacheSkips(t *testing.T) {
	f := newFixture(t)
	withSub(f, t, "https://sub/new", true)
	stage(f, t, "https://sub/old", "X", 1) // 地址已经又改过，暂存作废
	res, err := f.a.Apply(context.Background(), "", nil)
	if err != nil || cache(f) != "<无>" || len(res.Notices) != 0 || len(f.k.refreshed) != 0 || len(staged(f)) != 1 {
		t.Fatalf("地址不一致：err=%v 缓存 %q 提示 %v", err, cache(f), res.Notices)
	}

	g := newFixture(t)
	withSub(g, t, "https://sub/1", false)
	stage(g, t, "https://sub/1", "X", 1)
	if _, err := g.a.Apply(context.Background(), "", nil); err != nil || cache(g) != "<无>" {
		t.Fatalf("停用的订阅不写缓存：%v %q", err, cache(g))
	}
}

func TestWriteCacheRestoredOnFailure(t *testing.T) {
	f := newFixture(t)
	withSub(f, t, "https://sub/1", true)
	stage(f, t, "https://sub/1", "OLD", 1)
	f.k.nodes = map[string]int{"机场": 1}
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}

	withSub(f, t, "https://sub/2", true)
	stage(f, t, "https://sub/2", "NEW", 1)
	f.k.applyErrs = []error{errors.New("内核返回错误")}
	if _, err := f.a.Apply(context.Background(), "", nil); err == nil {
		t.Fatal("应失败")
	}
	if cache(f) != "OLD" || len(staged(f)) != 1 {
		t.Errorf("热加载失败后缓存应恢复：%q，暂存应保留：%v", cache(f), staged(f))
	}

	// 第一次写缓存时原来没有文件：失败后删掉
	g := newFixture(t)
	withSub(g, t, "https://sub/1", true)
	stage(g, t, "https://sub/1", "NEW", 1)
	g.k.applyErrs = []error{errors.New("x")}
	g.a.Apply(context.Background(), "", nil)
	if cache(g) != "<无>" {
		t.Errorf("失败后应删除新写的缓存：%q", cache(g))
	}

	// 校验失败：根本不写缓存
	h := newFixture(t)
	withSub(h, t, "https://sub/1", true)
	stage(h, t, "https://sub/1", "NEW", 1)
	h.k.validateErr = []model.ValidationError{{Entity: model.ValidateBase, Message: "坏"}}
	h.a.Apply(context.Background(), "", nil)
	if cache(h) != "<无>" {
		t.Errorf("校验失败不应写缓存：%q", cache(h))
	}
}

func TestRemovedSubscriptionCacheDeleted(t *testing.T) {
	f := newFixture(t)
	withSub(f, t, "https://sub/1", true)
	stage(f, t, "https://sub/1", "C", 1)
	f.k.nodes = map[string]int{"机场": 1}
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	w, _ := f.st.Working(context.Background())
	w.Snapshot.Subscriptions = nil
	f.st.SaveWorking(context.Background(), w.Snapshot, w.Version)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	if cache(f) != "<无>" {
		t.Errorf("删除订阅后缓存应清理：%q", cache(f))
	}
}

func TestWriteCacheErrors(t *testing.T) {
	f := newFixture(t)
	withSub(f, t, "https://sub/1", true)
	stage(f, t, "https://sub/1", "C", 1)
	// 缓存目录的位置被一个普通文件占住
	blocker := filepath.Join(f.k.cacheDir, "providers")
	os.WriteFile(blocker, nil, 0o600)
	if _, err := f.a.Apply(context.Background(), "", nil); err == nil || !strings.Contains(err.Error(), "订阅缓存") {
		t.Errorf("err = %v", err)
	}
	os.Remove(blocker)
	// 缓存路径是目录：读取失败
	os.MkdirAll(f.k.SubscriptionCache("s1"), 0o700)
	if _, err := f.a.Apply(context.Background(), "", nil); err == nil || !strings.Contains(err.Error(), "读取订阅缓存") {
		t.Errorf("err = %v", err)
	}
}

func TestRemovedRuleSetCacheDeleted(t *testing.T) {
	f := newFixture(t)
	w, _ := f.st.Working(context.Background())
	s := w.Snapshot
	rs := model.RuleSet{ID: "r1", Name: "cn", Behavior: model.BehaviorDomain, Kind: model.KindRemote,
		Sources: model.RuleSetSources{Mihomo: &model.RuleSetSource{URL: "https://x/cn.mrs", Format: "mrs"}}}
	s.RuleSets = []model.RuleSet{rs}
	f.st.SaveWorking(context.Background(), s, w.Version)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	old, _ := f.k.RuleSetCache(rs)
	os.MkdirAll(filepath.Dir(old), 0o700)
	os.WriteFile(old, []byte("x"), 0o600)

	// 换格式：旧扩展名的缓存删掉
	w, _ = f.st.Working(context.Background())
	s = w.Snapshot
	s.RuleSets[0].Sources.Mihomo = &model.RuleSetSource{URL: "https://x/cn.yaml", Format: "yaml"}
	f.st.SaveWorking(context.Background(), s, w.Version)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("换格式后旧缓存应删除")
	}
	cur, _ := f.k.RuleSetCache(s.RuleSets[0])
	os.WriteFile(cur, []byte("y"), 0o600)

	// 删除规则集
	w, _ = f.st.Working(context.Background())
	s = w.Snapshot
	s.RuleSets = nil
	f.st.SaveWorking(context.Background(), s, w.Version)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cur); !os.IsNotExist(err) {
		t.Error("删除规则集后缓存应删除")
	}
}

// 回滚等情况：地址变回旧值但没有预检内容，旧缓存要删掉，让内核按新地址重新拉取；失败时恢复。
func TestStaleCacheRemovedWhenURLChangesWithoutStage(t *testing.T) {
	f := newFixture(t)
	withSub(f, t, "https://sub/new", true)
	stage(f, t, "https://sub/new", "NEW", 1)
	f.k.nodes = map[string]int{"机场": 1}
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	withSub(f, t, "https://sub/old", true)
	f.k.applyErrs = []error{errors.New("x")}
	f.a.Apply(context.Background(), "", nil)
	if cache(f) != "NEW" {
		t.Errorf("应用失败时缓存应恢复：%q", cache(f))
	}
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	if cache(f) != "<无>" {
		t.Errorf("地址变了又没有预检内容，旧缓存应删除：%q", cache(f))
	}
}

func TestRegionHintAfterURLChange(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.a.Apply(ctx, "", nil)
	withSub(f, t, "https://sub/1", true)
	stage(f, t, "https://sub/1", "CONTENT-1", 3)
	f.k.nodes = map[string]int{"机场": 3}
	res, err := f.a.Apply(ctx, "", nil) // 新增订阅：还没有地区分组，不提示
	if err != nil || len(res.Notices) != 1 {
		t.Fatalf("新增订阅时不应有重新探测的提示：%v %v", err, res.Notices)
	}

	// 有地区分组后换地址
	w, _ := f.st.Working(ctx)
	s := w.Snapshot
	s.Subscriptions[0].URL = "https://sub/2"
	s.Groups = append(s.Groups, model.Group{ID: "g1", Name: "机场-香港", Type: model.GroupURLTest, Providers: []string{"s1"}, Auto: "region"})
	if _, err := f.st.SaveWorking(ctx, s, w.Version); err != nil {
		t.Fatal(err)
	}
	stage(f, t, "https://sub/2", "CONTENT-2", 2)
	f.k.nodes = map[string]int{"机场": 2}
	res, err = f.a.Apply(ctx, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	last := res.Notices[len(res.Notices)-1]
	if len(res.Notices) != 2 || last.Level != "info" || !strings.Contains(last.Title, "建议重新探测出口地区") || !strings.Contains(last.Detail, "探测出口地区") {
		t.Errorf("换地址后应提示重新探测出口地区：%+v", res.Notices)
	}

	// 地址不变只是改了别的（比如间隔）再应用：不提示
	res, err = f.a.Apply(ctx, "", nil)
	if err != nil || len(res.Notices) != 0 {
		t.Errorf("地址没变时不应提示：%v %v", err, res.Notices)
	}
}

func withManual(f fixture, t *testing.T, content string, enabled bool) {
	t.Helper()
	w, _ := f.st.Working(context.Background())
	s := w.Snapshot
	s.Subscriptions = []model.Subscription{{ID: "s1", Name: "自建", Kind: model.SubManual, Content: content, Enabled: enabled}}
	if _, err := f.st.SaveWorking(context.Background(), s, w.Version); err != nil {
		t.Fatal(err)
	}
}

func TestManualSubscriptionCache(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	withManual(f, t, "A", true)
	res, err := f.a.Apply(ctx, "", nil)
	if err != nil || cache(f) != "A" || len(f.k.refreshed) != 0 || len(res.Notices) != 0 {
		t.Fatalf("手动订阅应写入缓存且不让内核拉取：err=%v 缓存 %q 刷新 %v 提示 %v", err, cache(f), f.k.refreshed, res.Notices)
	}

	// 内容没变：不重写文件
	old := time.Now().Add(-time.Hour)
	os.Chtimes(f.k.SubscriptionCache("s1"), old, old)
	if _, err := f.a.Apply(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(f.k.SubscriptionCache("s1")); !st.ModTime().Equal(old) {
		t.Errorf("内容没变时不应重写缓存")
	}

	withManual(f, t, "B", true)
	f.k.applyErrs = []error{errors.New("x")}
	f.a.Apply(ctx, "", nil)
	if cache(f) != "A" {
		t.Errorf("应用失败时缓存应恢复：%q", cache(f))
	}
	if _, err := f.a.Apply(ctx, "", nil); err != nil || cache(f) != "B" {
		t.Fatalf("改内容后应用：%v %q", err, cache(f))
	}

	// 改回远程订阅却没有预检内容（例如回滚）：手动内容不能留给远程地址用
	withSub(f, t, "https://sub/1", true)
	if _, err := f.a.Apply(ctx, "", nil); err != nil || cache(f) != "<无>" {
		t.Errorf("手动改远程后应删除旧缓存：%v %q", err, cache(f))
	}

	// 远程改手动：覆盖为手动内容
	g := newFixture(t)
	withSub(g, t, "https://sub/1", true)
	stage(g, t, "https://sub/1", "REMOTE", 1)
	g.k.nodes = map[string]int{"机场": 1}
	if _, err := g.a.Apply(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	withManual(g, t, "M", true)
	if _, err := g.a.Apply(ctx, "", nil); err != nil || cache(g) != "M" {
		t.Errorf("远程改手动：%v %q", err, cache(g))
	}

	h := newFixture(t)
	withManual(h, t, "A", false)
	if _, err := h.a.Apply(ctx, "", nil); err != nil || cache(h) != "<无>" {
		t.Errorf("停用的手动订阅不写缓存：%v %q", err, cache(h))
	}
}
