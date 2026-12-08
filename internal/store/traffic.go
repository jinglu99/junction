package store

import (
	"context"
	"database/sql"
	"fmt"
)

// GroupTraffic 是某一天一个分组累计的流量；Day 形如 2026-12-05（服务器时区）。
type GroupTraffic struct {
	Day      string
	Key      string
	Name     string
	Upload   int64
	Download int64
}

// AddGroupTraffic 把增量加到对应的天和分组上，名称按这次的更新。
func (s *Store) AddGroupTraffic(ctx context.Context, rows []GroupTraffic) error {
	if len(rows) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, r := range rows {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO group_traffic (day, group_key, name, upload, download) VALUES (?, ?, ?, ?, ?)
				 ON CONFLICT (day, group_key) DO UPDATE SET name = excluded.name,
				   upload = upload + excluded.upload, download = download + excluded.download`,
				r.Day, r.Key, r.Name, r.Upload, r.Download); err != nil {
				return fmt.Errorf("记录分组流量：%w", err)
			}
		}
		return nil
	})
}

// GroupTrafficSince 返回 from 这天（含）以后每天每个分组的流量。
func (s *Store) GroupTrafficSince(ctx context.Context, from string) ([]GroupTraffic, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT day, group_key, name, upload, download FROM group_traffic WHERE day >= ? ORDER BY day, group_key`, from)
	if err != nil {
		return nil, fmt.Errorf("读取分组流量：%w", err)
	}
	defer rows.Close()
	out := []GroupTraffic{}
	for rows.Next() {
		var r GroupTraffic
		if err := rows.Scan(&r.Day, &r.Key, &r.Name, &r.Upload, &r.Download); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PruneGroupTraffic 删掉 before 这天（不含）以前的记录。
func (s *Store) PruneGroupTraffic(ctx context.Context, before string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM group_traffic WHERE day < ?`, before); err != nil {
		return fmt.Errorf("清理分组流量：%w", err)
	}
	return nil
}
