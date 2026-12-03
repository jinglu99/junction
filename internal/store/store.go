// Package store 用 SQLite 持久化工作副本、已应用版本和状态。
package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/jinglu99/junction/internal/model"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

var (
	ErrConflict = errors.New("配置已在其他页面被修改，请刷新后再保存")
	ErrNotFound = errors.New("记录不存在")
)

// settings 表里属于本机、不进备份的两项：管理密码和内核 API 的 secret。
const (
	PasswordKey     = "admin_password_hash"
	KernelSecretKey = "kernel_secret"
)

type Store struct {
	db   *sql.DB
	path string
}

// Open 打开（不存在则创建）数据库并执行未执行过的迁移。
func Open(ctx context.Context, path string) (*Store, error) {
	// 先以 600 创建文件；SQLite 生成的 -wal / -shm 文件沿用数据库文件的权限。
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("创建数据库文件：%w", err)
	}
	f.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("设置数据库文件权限：%w", err)
	}

	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库：%w", err)
	}
	// 单连接：写入量很小，串行化可避免 SQLITE_BUSY。
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Path 是数据库文件的位置。
func (s *Store) Path() string { return s.path }

func (s *Store) migrate(ctx context.Context) error {
	entries, err := migrationFiles()
	if err != nil {
		return err
	}
	current, err := s.userVersion(ctx)
	if err != nil {
		return err
	}
	for _, e := range entries {
		n := migrationNumber(e.Name())
		if n <= current {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}
		if err := s.tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", n))
			return err
		}); err != nil {
			return fmt.Errorf("执行迁移 %s：%w", e.Name(), err)
		}
	}
	return nil
}

// migrationFiles 按文件名排序返回全部迁移。
func migrationFiles() ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

// migrationNumber 取迁移文件名开头的版本号，如 003_staged_subscriptions.sql → 3。
func migrationNumber(name string) int {
	n, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
	if err != nil {
		panic("迁移文件名不合法：" + name)
	}
	return n
}

// userVersion 是数据库当前的迁移版本。
func (s *Store) userVersion(ctx context.Context) (int, error) {
	var current int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return 0, fmt.Errorf("读取数据库版本：%w", err)
	}
	return current, nil
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

type Working struct {
	Snapshot model.Snapshot
	Version  int64
}

// Working 读取工作副本；尚未初始化时返回 ErrNotFound。
func (s *Store) Working(ctx context.Context) (Working, error) {
	var raw string
	var w Working
	err := s.db.QueryRowContext(ctx, "SELECT snapshot_json, version FROM working WHERE id = 1").Scan(&raw, &w.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return Working{}, ErrNotFound
	}
	if err != nil {
		return Working{}, fmt.Errorf("读取工作副本：%w", err)
	}
	if err := json.Unmarshal([]byte(raw), &w.Snapshot); err != nil {
		return Working{}, fmt.Errorf("解析工作副本：%w", err)
	}
	return w, nil
}

// SaveWorking 在当前版本等于 ifMatch 时写入并返回新版本；ifMatch 为 0 表示首次写入。
// 版本不一致返回 ErrConflict。
func (s *Store) SaveWorking(ctx context.Context, snap model.Snapshot, ifMatch int64) (int64, error) {
	b, err := json.Marshal(snap)
	if err != nil {
		return 0, err
	}
	var res sql.Result
	if ifMatch == 0 {
		res, err = s.db.ExecContext(ctx,
			"INSERT INTO working (id, snapshot_json, version) VALUES (1, ?, 1) ON CONFLICT (id) DO NOTHING", string(b))
	} else {
		res, err = s.db.ExecContext(ctx,
			"UPDATE working SET snapshot_json = ?, version = version + 1 WHERE id = 1 AND version = ?", string(b), ifMatch)
	}
	if err != nil {
		return 0, fmt.Errorf("保存工作副本：%w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrConflict
	}
	return ifMatch + 1, nil
}

type Revision struct {
	ID             int64
	CreatedAt      int64 // 毫秒时间戳
	Message        string
	Snapshot       model.Snapshot
	SnapshotHash   string
	Kernel         string
	RenderedConfig string // 含真实订阅地址，只在服务端使用
}

// RecordApplied 插入一条已应用版本，并在同一事务里把状态指向它；返回新版本 ID。
// SnapshotHash 由快照计算，忽略入参中的值。
func (s *Store) RecordApplied(ctx context.Context, r Revision) (int64, error) {
	b, err := json.Marshal(r.Snapshot)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO revisions (created_at, message, snapshot_json, snapshot_hash, kernel, rendered_config)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			r.CreatedAt, r.Message, string(b), model.Hash(r.Snapshot), r.Kernel, r.RenderedConfig)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO state (id, applied_revision_id) VALUES (1, ?)
			 ON CONFLICT (id) DO UPDATE SET applied_revision_id = excluded.applied_revision_id`, id)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("记录已应用版本：%w", err)
	}
	return id, nil
}

func (s *Store) Revision(ctx context.Context, id int64) (Revision, error) {
	var r Revision
	var raw string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, created_at, message, snapshot_json, snapshot_hash, kernel, rendered_config
		 FROM revisions WHERE id = ?`, id).
		Scan(&r.ID, &r.CreatedAt, &r.Message, &raw, &r.SnapshotHash, &r.Kernel, &r.RenderedConfig)
	if errors.Is(err, sql.ErrNoRows) {
		return Revision{}, ErrNotFound
	}
	if err != nil {
		return Revision{}, fmt.Errorf("读取版本 #%d：%w", id, err)
	}
	if err := json.Unmarshal([]byte(raw), &r.Snapshot); err != nil {
		return Revision{}, fmt.Errorf("解析版本 #%d：%w", id, err)
	}
	return r, nil
}

type State struct {
	AppliedRevisionID int64
	AutoApply         bool
	KernelActive      string
}

// State 读取状态；还没有任何已应用版本时返回 ErrNotFound。
func (s *Store) State(ctx context.Context) (State, error) {
	var st State
	err := s.db.QueryRowContext(ctx,
		"SELECT applied_revision_id, auto_apply, kernel_active FROM state WHERE id = 1").
		Scan(&st.AppliedRevisionID, &st.AutoApply, &st.KernelActive)
	if errors.Is(err, sql.ErrNoRows) {
		return State{}, ErrNotFound
	}
	if err != nil {
		return State{}, fmt.Errorf("读取状态：%w", err)
	}
	return st, nil
}

// Setting 读取一个设置项；不存在时返回 ErrNotFound。
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("读取设置 %s：%w", key, err)
	}
	return v, nil
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
	if err != nil {
		return fmt.Errorf("保存设置 %s：%w", key, err)
	}
	return nil
}

// SetAutoApply 修改“保存即应用”；还没有已应用版本时返回 ErrNotFound。
func (s *Store) SetAutoApply(ctx context.Context, on bool) error {
	res, err := s.db.ExecContext(ctx, "UPDATE state SET auto_apply = ? WHERE id = 1", on)
	if err != nil {
		return fmt.Errorf("保存“保存即应用”：%w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Staged 是通过预检、等待应用的订阅内容。
type Staged struct {
	SubscriptionID string
	URL            string
	Content        []byte
	FilteredCount  int
	FetchedAt      int64 // 毫秒时间戳
}

func (s *Store) Stage(ctx context.Context, x Staged) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO staged_subscriptions (subscription_id, url, content, filtered_count, fetched_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (subscription_id) DO UPDATE SET url = excluded.url, content = excluded.content,
		 filtered_count = excluded.filtered_count, fetched_at = excluded.fetched_at`,
		x.SubscriptionID, x.URL, x.Content, x.FilteredCount, x.FetchedAt)
	if err != nil {
		return fmt.Errorf("暂存订阅内容：%w", err)
	}
	return nil
}

// StagedAll 返回全部暂存内容，按订阅 ID 索引。
func (s *Store) StagedAll(ctx context.Context) (map[string]Staged, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT subscription_id, url, content, filtered_count, fetched_at FROM staged_subscriptions")
	if err != nil {
		return nil, fmt.Errorf("读取暂存订阅：%w", err)
	}
	defer rows.Close()
	out := map[string]Staged{}
	for rows.Next() {
		var x Staged
		if err := rows.Scan(&x.SubscriptionID, &x.URL, &x.Content, &x.FilteredCount, &x.FetchedAt); err != nil {
			return nil, err
		}
		out[x.SubscriptionID] = x
	}
	return out, rows.Err()
}

// Unstage 删除指定订阅的暂存；不传 ID 时全部删除（丢弃修改）。
func (s *Store) Unstage(ctx context.Context, ids ...string) error {
	var err error
	if len(ids) == 0 {
		_, err = s.db.ExecContext(ctx, "DELETE FROM staged_subscriptions")
	} else {
		for _, id := range ids {
			if _, err = s.db.ExecContext(ctx, "DELETE FROM staged_subscriptions WHERE subscription_id = ?", id); err != nil {
				break
			}
		}
	}
	if err != nil {
		return fmt.Errorf("删除暂存订阅：%w", err)
	}
	return nil
}

// RevisionInfo 是版本列表的一行（不含快照和配置）。
type RevisionInfo struct {
	ID        int64  `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	Message   string `json:"message"`
	Kernel    string `json:"kernel"`
}

// Revisions 按新到旧返回最近 limit 个版本。
func (s *Store) Revisions(ctx context.Context, limit int) ([]RevisionInfo, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, created_at, message, kernel FROM revisions ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, fmt.Errorf("读取版本列表：%w", err)
	}
	defer rows.Close()
	out := []RevisionInfo{}
	for rows.Next() {
		var r RevisionInfo
		if err := rows.Scan(&r.ID, &r.CreatedAt, &r.Message, &r.Kernel); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
