package apply

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

type fakeDownload struct {
	mu    sync.Mutex
	calls []string // url|via（经分组时为 via）
	fail  map[string]error
}

func (d *fakeDownload) get(_ context.Context, url string, via kernel.Dial) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if via != nil {
		url += "|via"
	} else {
		url += "|"
	}
	d.calls = append(d.calls, url)
	url = strings.Split(url, "|")[0]
	if err := d.fail[url]; err != nil {
		return nil, err
	}
	return []byte("RULES:" + url), nil
}

func setRuleSets(f fixture, t *testing.T, sets ...model.RuleSet) model.Snapshot {
	t.Helper()
	w, _ := f.st.Working(context.Background())
	s := w.Snapshot
	s.BaseSettings.MixedPort = 7890
	s.RuleSets = sets
	if _, err := f.st.SaveWorking(context.Background(), s, w.Version); err != nil {
		t.Fatal(err)
	}
	return s
}

func remote(id, url, via string) model.RuleSet {
	return model.RuleSet{ID: id, Name: "rs-" + id, Behavior: model.BehaviorDomain, Kind: model.KindRemote, ViaGroup: via,
		Sources: model.RuleSetSources{Mihomo: &model.RuleSetSource{URL: url, Format: "mrs"}}}
}

func ruleCache(f fixture, r model.RuleSet) string {
	p, _ := f.k.RuleSetCache(r)
	b, err := os.ReadFile(p)
	if err != nil {
		return "<无>"
	}
	return string(b)
}

func TestRuleSetsDownloadedBeforeReload(t *testing.T) {
	f := newFixture(t)
	d := &fakeDownload{}
	f.a.Download = d.get
	f.k.via = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("不应被调用") }
	a, b := remote("r1", "https://x/a.mrs", ""), remote("r2", "https://x/b.mrs", "g1")
	inline := model.RuleSet{ID: "r3", Name: "manual", Behavior: model.BehaviorDomain, Kind: model.KindInline, Entries: []string{"a.com"}}
	setRuleSets(f, t, a, b, inline)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	slices.Sort(d.calls)
	if !slices.Equal(d.calls, []string{"https://x/a.mrs|", "https://x/b.mrs|via"}) || !slices.Equal(f.k.viaGroups, []string{"g1"}) {
		t.Errorf("下载 = %v，分组 = %v（直连的不经分组，经分组的用内核给的拨号）", d.calls, f.k.viaGroups)
	}
	if ruleCache(f, a) != "RULES:https://x/a.mrs" || ruleCache(f, b) != "RULES:https://x/b.mrs" {
		t.Errorf("缓存 = %q %q", ruleCache(f, a), ruleCache(f, b))
	}

	// 已有缓存且地址没变：不再下载（由内核按更新间隔在后台刷新）
	d.calls = nil
	rules := snap("b.com").Rules
	w, _ := f.st.Working(context.Background())
	s := w.Snapshot
	s.Rules = rules
	f.st.SaveWorking(context.Background(), s, w.Version)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	if len(d.calls) != 0 {
		t.Errorf("有缓存时不应下载：%v", d.calls)
	}

	// 地址变了：重新下载
	a.Sources.Mihomo.URL = "https://x/a2.mrs"
	setRuleSets(f, t, a, b, inline)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.calls, []string{"https://x/a2.mrs|"}) || ruleCache(f, a) != "RULES:https://x/a2.mrs" {
		t.Errorf("地址变化后应重新下载：%v %q", d.calls, ruleCache(f, a))
	}
}

func TestRuleSetDownloadFailureLocatesRuleSet(t *testing.T) {
	f := newFixture(t)
	if _, err := f.a.Apply(context.Background(), "", nil); err != nil {
		t.Fatal(err)
	}
	d := &fakeDownload{fail: map[string]error{"https://x/a.mrs": errors.New("请求超时（15 秒）：该地址直连不通")}}
	f.a.Download = d.get
	a, b := remote("r1", "https://x/a.mrs", ""), remote("r2", "https://x/b.mrs", "g1")
	setRuleSets(f, t, a, b)
	loaded := len(f.k.loaded)
	var events []Event
	_, err := f.a.Apply(context.Background(), "", func(e Event) { events = append(events, e) })
	var inv *InvalidError
	if !errors.As(err, &inv) || len(inv.Errors) != 1 {
		t.Fatalf("err = %v", err)
	}
	e := inv.Errors[0]
	if e.Entity != model.ValidateRuleSet || e.ID != "r1" || !strings.Contains(e.Message, "规则集「rs-r1」下载失败") || !strings.Contains(e.Message, "经分组拉取") {
		t.Errorf("错误 = %+v", e)
	}
	if last := events[len(events)-1]; last.Step != StepWriteCache || len(last.Errors) != 1 {
		t.Errorf("最后一步 = %+v", last)
	}
	if len(f.k.loaded) != loaded || ruleCache(f, b) != "<无>" {
		t.Errorf("下载失败不应加载内核、也不应写入其他规则集的缓存：loaded=%d cache=%q", len(f.k.loaded), ruleCache(f, b))
	}

	// 经分组拉取的失败说明走的链路，不再提示设置经分组拉取
	f.k.via, f.k.viaChain = func(context.Context, string, string) (net.Conn, error) { return nil, nil }, "g1 → 香港 01"
	d.fail = map[string]error{"https://x/b.mrs": errors.New("经分组拉取超时")}
	_, err = f.a.Apply(context.Background(), "", nil)
	if !errors.As(err, &inv) || inv.Errors[0].ID != "r2" || inv.Errors[0].Message != "规则集「rs-r2」经「g1 → 香港 01」下载失败：经分组拉取超时" {
		t.Errorf("err = %v", err)
	}

	// 找不到分组的出口
	d.fail = nil
	f.k.via, f.k.viaChain, f.k.viaErr = nil, "", errors.New("找不到分组「g1」当前的出口：分组「g1」里没有可用的节点")
	_, err = f.a.Apply(context.Background(), "", nil)
	if !errors.As(err, &inv) || len(inv.Errors) != 1 || inv.Errors[0].Message != "规则集「rs-r2」下载失败：找不到分组「g1」当前的出口：分组「g1」里没有可用的节点" {
		t.Errorf("err = %v", err)
	}
}

func TestRuleSetCacheRestoredWhenReloadFails(t *testing.T) {
	f := newFixture(t)
	f.a.Download = (&fakeDownload{}).get
	a := remote("r1", "https://x/a.mrs", "")
	setRuleSets(f, t, a)
	f.k.applyErrs = []error{errors.New("bad")}
	if _, err := f.a.Apply(context.Background(), "", nil); err == nil {
		t.Fatal("应失败")
	}
	if ruleCache(f, a) != "<无>" {
		t.Errorf("加载失败后新下载的缓存应撤掉：%q", ruleCache(f, a))
	}
}
