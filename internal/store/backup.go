package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/model"
)

// Backup 是数据库里全部内容的一份副本：导出备份时写出，导入备份时写回。
type Backup struct {
	Working     Working
	Revisions   []Revision // 按从旧到新
	State       State
	HasState    bool // 还没有已应用版本时为 false
	Settings    map[string]string
	Staged      map[string]Staged
	ExportLinks []ExportLinkRow
}

var (
	ErrNotBackup   = errors.New("不是 Junction 的备份文件")
	ErrNewerBackup = errors.New("备份来自更新版本的 Junction：请先升级管理服务")
)

// schemaVersion 返回当前代码认得的最高迁移版本。
func schemaVersion() int {
	entries, err := migrationFiles()
	if err != nil {
		panic(err)
	}
	n := 0
	for _, e := range entries {
		if v := migrationNumber(e.Name()); v > n {
			n = v
		}
	}
	return n
}

// Export 把数据库复制成一份一致的备份文件（登录密码和内核 secret 是本机的，不进备份），返回文件路径，调用方用完后删除。
func (s *Store) Export(ctx context.Context) (path string, err error) {
	path = filepath.Join(filepath.Dir(s.path), fmt.Sprintf(".backup-%d-%d.db", os.Getpid(), time.Now().UnixNano()))
	// VACUUM INTO 不能放在事务里，也不接受参数；路径是自己生成的，只需处理引号
	if _, err = s.db.ExecContext(ctx, "VACUUM INTO '"+strings.ReplaceAll(path, "'", "''")+"'"); err != nil {
		return "", fmt.Errorf("生成备份：%w", err)
	}
	defer func() {
		if err != nil {
			os.Remove(path)
		}
	}()
	if err = os.Chmod(path, 0o600); err != nil {
		return "", err
	}
	c, err := sql.Open("sqlite", path)
	if err != nil {
		return "", fmt.Errorf("打开备份文件：%w", err)
	}
	defer c.Close()
	// 这几步要在同一个连接上做（secure_delete 是连接级的设置）
	c.SetMaxOpenConns(1)
	// 删除后要压缩一遍：光删掉这两行，它们的内容还留在文件的空闲页里
	for _, q := range []string{"PRAGMA journal_mode = DELETE", "PRAGMA secure_delete = ON"} {
		if _, err = c.ExecContext(ctx, q); err != nil {
			return "", fmt.Errorf("清理备份里的本机设置：%w", err)
		}
	}
	if _, err = c.ExecContext(ctx, "DELETE FROM settings WHERE key IN (?, ?)", PasswordKey, KernelSecretKey); err != nil {
		return "", fmt.Errorf("清理备份里的本机设置：%w", err)
	}
	if _, err = c.ExecContext(ctx, "VACUUM"); err != nil {
		return "", fmt.Errorf("压缩备份文件：%w", err)
	}
	return path, nil
}

// ReadBackup 打开备份文件读出全部内容。旧版本的备份会顺带迁移到当前版本，所以 path 应当是临时副本。
func ReadBackup(ctx context.Context, path string) (Backup, error) {
	st, err := Open(ctx, path)
	if err != nil {
		return Backup{}, fmt.Errorf("%w：%v", ErrNotBackup, err)
	}
	defer st.Close()
	if v, err := st.userVersion(ctx); err != nil {
		return Backup{}, err
	} else if v > schemaVersion() {
		return Backup{}, ErrNewerBackup
	}
	b, err := st.dump(ctx)
	if errors.Is(err, ErrNotFound) {
		return Backup{}, fmt.Errorf("%w：里面没有配置", ErrNotBackup)
	}
	return b, err
}

// Dump 读出当前数据库的全部内容（导入备份前留一份，失败时恢复用）。
func (s *Store) Dump(ctx context.Context) (Backup, error) {
	return s.dump(ctx)
}

func (s *Store) dump(ctx context.Context) (Backup, error) {
	b := Backup{Settings: map[string]string{}, Staged: map[string]Staged{}, Revisions: []Revision{}, ExportLinks: []ExportLinkRow{}}
	var err error
	if b.Working, err = s.Working(ctx); err != nil {
		return b, err
	}
	if b.State, err = s.State(ctx); err == nil {
		b.HasState = true
	} else if !errors.Is(err, ErrNotFound) {
		return b, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, created_at, message, snapshot_json, snapshot_hash, kernel, rendered_config FROM revisions ORDER BY id`)
	if err != nil {
		return b, fmt.Errorf("读取版本：%w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r Revision
		var raw string
		if err := rows.Scan(&r.ID, &r.CreatedAt, &r.Message, &raw, &r.SnapshotHash, &r.Kernel, &r.RenderedConfig); err != nil {
			return b, err
		}
		if err := json.Unmarshal([]byte(raw), &r.Snapshot); err != nil {
			return b, fmt.Errorf("解析版本 #%d：%w", r.ID, err)
		}
		b.Revisions = append(b.Revisions, r)
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	if b.Settings, err = s.settings(ctx); err != nil {
		return b, err
	}
	if b.Staged, err = s.StagedAll(ctx); err != nil {
		return b, err
	}
	if b.ExportLinks, err = s.ExportLinks(ctx); err != nil {
		return b, err
	}
	return b, nil
}

func (s *Store) settings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT key, value FROM settings")
	if err != nil {
		return nil, fmt.Errorf("读取设置：%w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// Replace 用一份备份整体替换工作副本、历史、状态、设置和暂存，在一个事务里完成；失败时什么都不变。
// keep 里的设置项保留本机的值（登录密码、内核 secret）。工作副本的版本号照备份里的写，导入时要不要往前跳由调用方决定。
func (s *Store) Replace(ctx context.Context, b Backup, keep ...string) error {
	kept, keepSet := map[string]string{}, map[string]bool{}
	for _, k := range keep {
		keepSet[k] = true
		var v string
		if err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", k).Scan(&v); err == nil {
			kept[k] = v
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	working, err := json.Marshal(b.Working.Snapshot)
	if err != nil {
		return err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{"DELETE FROM state", "DELETE FROM revisions", "DELETE FROM working", "DELETE FROM staged_subscriptions", "DELETE FROM export_links", "DELETE FROM ban_list", "DELETE FROM settings"} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO working (id, snapshot_json, version) VALUES (1, ?, ?)", string(working), b.Working.Version); err != nil {
			return err
		}
		for _, r := range b.Revisions {
			snap, err := json.Marshal(r.Snapshot)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO revisions (id, created_at, message, snapshot_json, snapshot_hash, kernel, rendered_config) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				r.ID, r.CreatedAt, r.Message, string(snap), model.Hash(r.Snapshot), r.Kernel, r.RenderedConfig); err != nil {
				return err
			}
		}
		if b.HasState {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO state (id, applied_revision_id, auto_apply, kernel_active) VALUES (1, ?, ?, ?)`,
				b.State.AppliedRevisionID, b.State.AutoApply, b.State.KernelActive); err != nil {
				return err
			}
		}
		for k, v := range b.Settings {
			if keepSet[k] {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO settings (key, value) VALUES (?, ?)", k, v); err != nil {
				return err
			}
		}
		for k, v := range kept {
			if _, err := tx.ExecContext(ctx, "INSERT INTO settings (key, value) VALUES (?, ?)", k, v); err != nil {
				return err
			}
		}
		for _, x := range b.Staged {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO staged_subscriptions (subscription_id, url, content, filtered_count, fetched_at) VALUES (?, ?, ?, ?, ?)`,
				x.SubscriptionID, x.URL, x.Content, x.FilteredCount, x.FetchedAt); err != nil {
				return err
			}
		}
		for _, x := range b.ExportLinks {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO export_links (`+exportLinkCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				x.ID, x.Name, x.TokenHash, x.TokenEnc, x.IncludeTUN, x.AllowPublic, x.CreatedAt,
				x.LastFetchedAt, x.FetchCount, x.PublicFetchCount, x.LastIP, x.LastSource, x.ViaInbound); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("导入备份：%w", err)
	}
	return nil
}
