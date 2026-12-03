package store

import (
	"cmp"
	"context"
	"fmt"
)

// 一次内核更新的结果。
const (
	UpdateUpdated    = "updated"     // 已切换到新版本，内核在运行
	UpdateRolledBack = "rolled_back" // 新版本启动后不正常，已切回原来的版本
	UpdateFailed     = "failed"      // 中途失败，什么都没变
	UpdateInstalled  = "installed"   // 只下载安装了这个内核的版本（它当时没在运行）
)

// 更新是怎么发起的。
const (
	SourceManual = "manual"
	SourceAuto   = "auto"
)

// KernelUpdate 是更新历史里的一条。
type KernelUpdate struct {
	ID         int64  `json:"id"`
	CreatedAt  int64  `json:"createdAt"` // 毫秒时间戳
	Kernel     string `json:"kernel"`
	From       string `json:"from"`
	To         string `json:"to"`
	Result     string `json:"result"`
	Message    string `json:"message"`
	DurationMS int64  `json:"durationMs"`
	Source     string `json:"source"` // manual | auto；为空按 manual 记
}

// RecordKernelUpdate 记一条更新历史，返回它的 ID。
func (s *Store) RecordKernelUpdate(ctx context.Context, u KernelUpdate) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO kernel_updates (created_at, kernel, from_version, to_version, result, message, duration_ms, source)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		u.CreatedAt, u.Kernel, u.From, u.To, u.Result, u.Message, u.DurationMS, cmp.Or(u.Source, SourceManual))
	if err != nil {
		return 0, fmt.Errorf("记录内核更新历史：%w", err)
	}
	return res.LastInsertId()
}

// KernelUpdates 按新到旧返回最近 limit 条更新历史。
func (s *Store) KernelUpdates(ctx context.Context, limit int) ([]KernelUpdate, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, created_at, kernel, from_version, to_version, result, message, duration_ms, source
		 FROM kernel_updates ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("读取内核更新历史：%w", err)
	}
	defer rows.Close()
	out := []KernelUpdate{}
	for rows.Next() {
		var u KernelUpdate
		if err := rows.Scan(&u.ID, &u.CreatedAt, &u.Kernel, &u.From, &u.To, &u.Result, &u.Message, &u.DurationMS, &u.Source); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// AutoUpdateFailed 判断自动更新到某个版本是不是没成功过（失败或被切回）：这样的版本不再自动重试。
func (s *Store) AutoUpdateFailed(ctx context.Context, kernel, to string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM kernel_updates WHERE kernel = ? AND to_version = ? AND source = ? AND result IN (?, ?)`,
		kernel, to, SourceAuto, UpdateFailed, UpdateRolledBack).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("读取内核更新历史：%w", err)
	}
	return n > 0, nil
}
