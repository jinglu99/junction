package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/jinglu99/junction/internal/model"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "junction.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func sample(value string) model.Snapshot {
	return model.Snapshot{
		Subscriptions: []model.Subscription{{ID: "sub-a", Name: "A", URL: "https://example.com/s?token=x", Interval: 3600, Enabled: true}},
		Groups:        []model.Group{{ID: "g", Name: "代理", Type: model.GroupSelect, Members: []string{"DIRECT"}, Providers: []string{"sub-a"}}},
		Rules: []model.Rule{
			{ID: "r1", Order: 0, Type: model.RuleDomain, Value: value, Target: "g", Enabled: true},
			{ID: "r2", Order: 1, Type: model.RuleMatch, Target: "DIRECT", Enabled: true},
		},
		BaseSettings: model.BaseSettings{MixedPort: 7890, LogLevel: "info"},
	}
}

func TestWorkingNotInitialized(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.Working(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v，期望 ErrNotFound", err)
	}
	if _, err := s.State(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v，期望 ErrNotFound", err)
	}
}

func TestSaveWorkingOptimisticLock(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)

	v, err := s.SaveWorking(ctx, sample("a.com"), 0)
	if err != nil || v != 1 {
		t.Fatalf("首次写入：v=%d err=%v", v, err)
	}
	if _, err := s.SaveWorking(ctx, sample("x.com"), 0); !errors.Is(err, ErrConflict) {
		t.Errorf("重复首次写入：err=%v，期望 ErrConflict", err)
	}
	v, err = s.SaveWorking(ctx, sample("b.com"), 1)
	if err != nil || v != 2 {
		t.Fatalf("按版本 1 写入：v=%d err=%v", v, err)
	}
	if _, err := s.SaveWorking(ctx, sample("c.com"), 1); !errors.Is(err, ErrConflict) {
		t.Errorf("旧版本写入：err=%v，期望 ErrConflict", err)
	}
	if _, err := s.SaveWorking(ctx, sample("c.com"), 99); !errors.Is(err, ErrConflict) {
		t.Errorf("未来版本写入：err=%v，期望 ErrConflict", err)
	}

	w, err := s.Working(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if w.Version != 2 || w.Snapshot.Rules[0].Value != "b.com" {
		t.Errorf("工作副本 = 版本 %d、规则值 %q，期望版本 2、b.com", w.Version, w.Snapshot.Rules[0].Value)
	}
}

func TestSaveWorkingConcurrent(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if _, err := s.SaveWorking(ctx, sample("a.com"), 0); err != nil {
		t.Fatal(err)
	}

	const n = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, conflict := 0, 0
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.SaveWorking(ctx, sample(string(rune('a'+i))+".com"), 1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrConflict):
				conflict++
			default:
				t.Errorf("意外错误：%v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || conflict != n-1 {
		t.Errorf("成功 %d 次、冲突 %d 次，期望 1 和 %d", ok, conflict, n-1)
	}
}

func TestRecordAppliedAndRollback(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)

	first := sample("a.com")
	id1, err := s.RecordApplied(ctx, Revision{CreatedAt: 1000, Message: "初始化", Snapshot: first, Kernel: "mihomo", RenderedConfig: "rules: []", SnapshotHash: "忽略"})
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.RecordApplied(ctx, Revision{CreatedAt: 2000, Message: "改规则", Snapshot: sample("b.com"), Kernel: "mihomo"})
	if err != nil {
		t.Fatal(err)
	}
	if id2 <= id1 {
		t.Errorf("版本号未递增：%d → %d", id1, id2)
	}

	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st != (State{AppliedRevisionID: id2, AutoApply: false, KernelActive: "mihomo"}) {
		t.Errorf("状态 = %+v", st)
	}

	// 回滚：读出旧版本快照写回工作副本，哈希应与该版本一致
	r, err := s.Revision(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	want := Revision{ID: id1, CreatedAt: 1000, Message: "初始化", Snapshot: first, SnapshotHash: model.Hash(first), Kernel: "mihomo", RenderedConfig: "rules: []"}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("Revision(%d) =\n%+v\n期望\n%+v", id1, r, want)
	}
	if _, err := s.SaveWorking(ctx, r.Snapshot, 0); err != nil {
		t.Fatal(err)
	}
	w, _ := s.Working(ctx)
	if model.Hash(w.Snapshot) != r.SnapshotHash {
		t.Error("回滚后工作副本哈希与目标版本不一致")
	}

	if _, err := s.Revision(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("不存在的版本：err=%v，期望 ErrNotFound", err)
	}
}

func TestReopenKeepsDataAndSkipsMigrations(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "junction.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveWorking(ctx, sample("a.com"), 0); err != nil {
		t.Fatal(err)
	}
	s.Close()

	for range 2 {
		s, err = Open(ctx, path)
		if err != nil {
			t.Fatalf("重复打开：%v", err)
		}
		var v int
		if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != schemaVersion() {
			t.Errorf("user_version = %d（err=%v），期望 %d", v, err, schemaVersion())
		}
		w, err := s.Working(ctx)
		if err != nil || w.Version != 1 {
			t.Errorf("重新打开后工作副本丢失：%+v %v", w, err)
		}
		s.Close()
	}
}

func TestFilePermissions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "junction.db")
	// 已存在且权限过宽的文件会被收紧
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.SaveWorking(ctx, sample("a.com"), 0); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Errorf("%s：%v", p, err)
			continue
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("%s 权限 %o，期望 600", filepath.Base(p), perm)
		}
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(context.Background(), filepath.Join(t.TempDir(), "missing", "junction.db")); err == nil {
		t.Error("目录不存在时期望出错")
	}
	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, []byte("not a sqlite database, just text padding to look like a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), bad); err == nil {
		t.Error("文件不是数据库时期望出错")
	}
}

func TestCorruptJSON(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if _, err := s.db.Exec("INSERT INTO working (id, snapshot_json, version) VALUES (1, '{', 1)"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Working(ctx); err == nil {
		t.Error("工作副本 JSON 损坏时期望出错")
	}
	if _, err := s.db.Exec("INSERT INTO revisions (created_at, message, snapshot_json, snapshot_hash, kernel, rendered_config) VALUES (0, '', '{', '', '', '')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Revision(ctx, 1); err == nil {
		t.Error("版本 JSON 损坏时期望出错")
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if _, err := s.Setting(ctx, "k"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v，期望 ErrNotFound", err)
	}
	for _, v := range []string{"a", "b"} {
		if err := s.SetSetting(ctx, "k", v); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Setting(ctx, "k"); err != nil || got != v {
			t.Errorf("Setting = %q %v，期望 %q", got, err, v)
		}
	}
}

func TestSetAutoApply(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if err := s.SetAutoApply(ctx, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("没有已应用版本时 err = %v，期望 ErrNotFound", err)
	}
	if _, err := s.RecordApplied(ctx, Revision{Snapshot: sample("a.com")}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoApply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.State(ctx); !st.AutoApply {
		t.Error("AutoApply 未保存")
	}
}

func TestStaged(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if m, err := s.StagedAll(ctx); err != nil || len(m) != 0 {
		t.Fatalf("空：%v %v", m, err)
	}
	for _, x := range []Staged{
		{SubscriptionID: "a", URL: "https://a/1", Content: []byte("x"), FilteredCount: 1, FetchedAt: 1},
		{SubscriptionID: "a", URL: "https://a/2", Content: []byte("yy"), FilteredCount: 2, FetchedAt: 2},
		{SubscriptionID: "b", URL: "https://b", Content: []byte("z"), FilteredCount: 3, FetchedAt: 3},
	} {
		if err := s.Stage(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := s.StagedAll(ctx)
	if len(m) != 2 || m["a"].URL != "https://a/2" || string(m["a"].Content) != "yy" || m["a"].FilteredCount != 2 {
		t.Errorf("暂存 = %+v", m)
	}
	s.Unstage(ctx, "a")
	if m, _ := s.StagedAll(ctx); len(m) != 1 || m["b"].URL == "" {
		t.Errorf("删除 a 后 = %+v", m)
	}
	s.Unstage(ctx)
	if m, _ := s.StagedAll(ctx); len(m) != 0 {
		t.Errorf("全部删除后 = %+v", m)
	}
	s.Close()
	if err := s.Stage(ctx, Staged{}); err == nil {
		t.Error("数据库关闭后应报错")
	}
	if _, err := s.StagedAll(ctx); err == nil {
		t.Error("数据库关闭后应报错")
	}
	if err := s.Unstage(ctx); err == nil {
		t.Error("数据库关闭后应报错")
	}
	if err := s.Unstage(ctx, "x"); err == nil {
		t.Error("数据库关闭后应报错")
	}
}

func TestRevisions(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if list, err := s.Revisions(ctx, 10); err != nil || len(list) != 0 {
		t.Fatalf("空：%v %v", list, err)
	}
	for i := 1; i <= 3; i++ {
		s.RecordApplied(ctx, Revision{CreatedAt: int64(i), Message: fmt.Sprintf("v%d", i), Kernel: "mihomo", Snapshot: sample("a.com")})
	}
	list, err := s.Revisions(ctx, 2)
	if err != nil || len(list) != 2 || list[0].ID != 3 || list[0].Message != "v3" || list[1].ID != 2 || list[0].Kernel != "mihomo" {
		t.Errorf("列表 = %+v %v", list, err)
	}
	s.Close()
	if _, err := s.Revisions(ctx, 1); err == nil {
		t.Error("数据库关闭后应报错")
	}
}
