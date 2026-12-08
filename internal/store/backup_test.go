package store

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// seedBackup 写入一份有内容的数据：两次应用、两个设置项、一条暂存。
func seedBackup(t *testing.T, s *Store, value string) {
	t.Helper()
	ctx := context.Background()
	snap := sample(value)
	s.SetSetting(ctx, KernelSecretKey, "secret-1")
	s.SetSetting(ctx, PasswordKey, "hash-1")
	s.SetSetting(ctx, "other", "keep-me")
	v, err := s.SaveWorking(ctx, snap, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{"初始化", "改规则"} {
		id, err := s.RecordApplied(ctx, Revision{CreatedAt: 1000, Message: msg, Snapshot: snap, Kernel: "mihomo", RenderedConfig: "config-" + msg})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Revision(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetAutoApply(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveWorking(ctx, sample("pending.com"), v); err != nil {
		t.Fatal(err)
	}
	if err := s.Stage(ctx, Staged{SubscriptionID: "sub-b", URL: "https://example.com/b", Content: []byte("nodes"), FilteredCount: 3, FetchedAt: 9}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateExportLink(ctx, ExportLinkRow{
		ID: "exp-" + value, Name: "手机", TokenHash: "hash-" + value, TokenEnc: []byte("enc-" + value),
		IncludeTUN: false, AllowPublic: true, CreatedAt: 1234, LastFetchedAt: 5678, FetchCount: 2, PublicFetchCount: 1, LastIP: "192.168.1.20", LastSource: "lan", ViaInbound: "in-" + value,
		Rules: `[{"type":"DOMAIN","value":"` + value + `","target":"DIRECT"}]`, MatchTarget: "REJECT", WithNodes: true, OwnRules: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestExportAndReadBackup(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	seedBackup(t, s, "a.com")
	want, err := s.Dump(ctx)
	if err != nil {
		t.Fatal(err)
	}

	path, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("备份文件权限 = %v（%v），期望 0600", info, err)
	}
	// 文件的任何地方（包括空闲页）都不该留下密码哈希和内核 secret
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("secret-1")) || bytes.Contains(raw, []byte("hash-1")) {
		t.Error("备份文件里留下了内核 secret 或密码哈希")
	}

	got, err := ReadBackup(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// 登录密码和内核 secret 是本机的，不进备份；其余内容一致
	want.Settings = map[string]string{"other": "keep-me"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("读出的备份与原数据不一致\n得到 %+v\n期望 %+v", got, want)
	}

	// 导出之后数据库还能照常读写
	if _, err := s.SaveWorking(ctx, sample("later.com"), 2); err != nil {
		t.Errorf("导出后保存：%v", err)
	}
}

func TestReadBackupOlderSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	// 构造只有第一版表结构（001_init.sql）的旧备份，确认能顺带迁移到当前最高版本
	v1SQL, err := migrations.ReadFile("migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	rawDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{string(v1SQL), "PRAGMA user_version = 1"} {
		if _, err := rawDB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	raw := `{"rules":[{"id":"r1","order":0,"type":"DOMAIN","value":"old.com","target":"g","enabled":true}]}`
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO working (id, snapshot_json, version) VALUES (1, ?, 4)", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO revisions (id, created_at, message, snapshot_json, snapshot_hash, kernel, rendered_config) VALUES (3, 5, '旧版本', ?, 'h', 'mihomo', 'c')", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, "INSERT INTO state (id, applied_revision_id) VALUES (1, 3)"); err != nil {
		t.Fatal(err)
	}
	rawDB.Close()

	b, err := ReadBackup(ctx, path)
	if err != nil {
		t.Fatalf("旧版本的备份应当能读：%v", err)
	}
	if b.Working.Version != 4 || len(b.Revisions) != 1 || b.Revisions[0].ID != 3 || b.Revisions[0].Message != "旧版本" || b.State.AppliedRevisionID != 3 || !b.HasState {
		t.Errorf("Backup = %+v", b)
	}
	// 读的时候顺带迁移到了当前版本
	again, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if v, _ := again.userVersion(ctx); v != schemaVersion() {
		t.Errorf("迁移后的版本 = %d，期望 %d", v, schemaVersion())
	}
}

func TestReadBackupRejects(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	text := filepath.Join(dir, "text.db")
	os.WriteFile(text, []byte("这不是数据库"), 0o600)
	empty := filepath.Join(t.TempDir(), "empty.db")
	os.WriteFile(empty, nil, 0o600)
	newer := filepath.Join(t.TempDir(), "newer.db")
	st, err := Open(ctx, newer)
	if err != nil {
		t.Fatal(err)
	}
	seedBackup(t, st, "a.com")
	st.db.ExecContext(ctx, "PRAGMA user_version = 99")
	st.Close()

	for _, c := range []struct {
		what, path, want string
	}{
		{"不是数据库", text, ErrNotBackup.Error()},
		{"空的数据库（里面没有配置）", empty, "里面没有配置"},
		{"来自更新版本", newer, ErrNewerBackup.Error()},
	} {
		if _, err := ReadBackup(ctx, c.path); err == nil || !strings.Contains(err.Error(), c.want) || (c.want == ErrNewerBackup.Error()) != (err == ErrNewerBackup) {
			t.Errorf("%s：err = %v，期望包含 %q", c.what, err, c.want)
		}
	}
	if _, err := ReadBackup(ctx, filepath.Join(dir, "missing.db")); err == nil {
		t.Error("文件不存在时应当报错")
	}
}

func TestReplace(t *testing.T) {
	ctx := context.Background()
	src, _ := openTemp(t)
	seedBackup(t, src, "a.com")
	b, err := src.Dump(ctx)
	if err != nil {
		t.Fatal(err)
	}

	dst, _ := openTemp(t)
	seedBackup(t, dst, "x.com")
	dst.SetSetting(ctx, KernelSecretKey, "secret-2")
	dst.SetSetting(ctx, PasswordKey, "hash-2")
	if _, err := dst.db.ExecContext(ctx, "INSERT INTO ban_list (ip, until, fail_count) VALUES ('203.0.113.9', 999999, 5)"); err != nil {
		t.Fatal(err)
	}
	if err := dst.Replace(ctx, b, KernelSecretKey, PasswordKey); err != nil {
		t.Fatal(err)
	}
	var bans int
	if err := dst.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ban_list").Scan(&bans); err != nil || bans != 0 {
		t.Errorf("导入备份后临时封禁应清空：count=%d err=%v", bans, err)
	}

	got, err := dst.Dump(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 本机的密码和内核 secret 保留，其余与备份一致
	want := b
	want.Settings[KernelSecretKey], want.Settings[PasswordKey] = "secret-2", "hash-2"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("导入后与备份不一致\n得到 %+v\n期望 %+v", got, want)
	}

	// 备份里还没有已应用版本（刚初始化、没应用过）时，导入后也没有
	fresh, _ := openTemp(t)
	fresh.SetSetting(ctx, "fresh", "1")
	if err := fresh.Replace(ctx, Backup{Working: Working{Snapshot: sample("new.com"), Version: 7}, Settings: map[string]string{"a": "b"}}, "fresh"); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.State(ctx); err != ErrNotFound {
		t.Errorf("State：err = %v，期望 ErrNotFound", err)
	}
	if v, _ := fresh.Setting(ctx, "fresh"); v != "1" {
		t.Errorf("本机设置 fresh = %q，期望保留", v)
	}
	if v, _ := fresh.Setting(ctx, "a"); v != "b" {
		t.Errorf("设置 a = %q", v)
	}
	if w, _ := fresh.Working(ctx); w.Version != 7 || w.Snapshot.Rules[0].Value != "new.com" {
		t.Errorf("Working = %+v", w)
	}
}

func TestReplaceKeepsEverythingOnFailure(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	seedBackup(t, s, "a.com")
	before, err := s.Dump(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 已应用版本指向备份里不存在的版本：违反外键，整个事务回滚
	broken := Backup{Working: before.Working, State: State{AppliedRevisionID: 42}, HasState: true}
	if err := s.Replace(ctx, broken); err == nil {
		t.Fatal("期望报错")
	}
	after, err := s.Dump(ctx)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Errorf("导入失败后数据变了：%v", err)
	}
}

func TestExportFailsCleanly(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "junction.db"))
	if err != nil {
		t.Fatal(err)
	}
	seedBackup(t, st, "a.com")
	dir := filepath.Dir(st.path)
	st.Close()
	// 数据库已经关掉：导出失败，也不留下半截文件
	if path, err := st.Export(ctx); err == nil || path != "" {
		t.Errorf("Export = %q, %v，期望报错", path, err)
	}
	for _, f := range files(dir) {
		if strings.HasPrefix(f, ".backup-") {
			t.Errorf("留下了半截备份文件：%s", f)
		}
	}
}

func files(dir string) (names []string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
