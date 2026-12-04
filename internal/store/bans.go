package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// BanUntil 返回 ip 的封禁截止时间（毫秒）；没有封禁或已过期返回 0。
func (s *Store) BanUntil(ctx context.Context, ip string, now int64) (int64, error) {
	var until int64
	err := s.db.QueryRowContext(ctx, "SELECT until FROM ban_list WHERE ip = ?", ip).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("读取封禁记录：%w", err)
	}
	if until <= now {
		return 0, nil
	}
	return until, nil
}

// Ban 封禁 ip 到 until（毫秒），同时清理已过期的记录。
func (s *Store) Ban(ctx context.Context, ip string, until int64, failCount int, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("写入封禁记录：%w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM ban_list WHERE until <= ?", now); err != nil {
		return fmt.Errorf("清理过期封禁：%w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO ban_list (ip, until, fail_count) VALUES (?, ?, ?)
		 ON CONFLICT(ip) DO UPDATE SET until = excluded.until, fail_count = excluded.fail_count`,
		ip, until, failCount); err != nil {
		return fmt.Errorf("写入封禁记录：%w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("写入封禁记录：%w", err)
	}
	return nil
}
