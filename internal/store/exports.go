package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ExportLinkRow 是 export_links 表的一行：token 只存哈希和加密后的密文。
type ExportLinkRow struct {
	ID               string
	Name             string
	TokenHash        string
	TokenEnc         []byte
	IncludeTUN       bool
	AllowPublic      bool
	CreatedAt        int64
	LastFetchedAt    int64
	FetchCount       int64
	PublicFetchCount int64
	LastIP           string
	LastSource       string
	ViaInbound       string // 经家里哪个入站上网（入站 ID）；空表示照常导出订阅节点
	Rules            string // 额外规则（JSON 数组），排在主规则前面
	MatchTarget      string // 兜底 MATCH 的目标；空表示沿用主规则
	WithNodes        bool   // 经家里上网时同时带上订阅节点
	OwnRules         bool   // 独立规则：不带主规则，Rules 是全部规则
}

const exportLinkCols = `id, name, token_hash, token_enc, include_tun, allow_public, created_at,
	last_fetched_at, fetch_count, public_fetch_count, last_ip, last_source, via_inbound, rules, match_target, with_nodes, own_rules`

func scanExportLink(scan func(dest ...any) error) (ExportLinkRow, error) {
	var r ExportLinkRow
	err := scan(&r.ID, &r.Name, &r.TokenHash, &r.TokenEnc, &r.IncludeTUN, &r.AllowPublic, &r.CreatedAt,
		&r.LastFetchedAt, &r.FetchCount, &r.PublicFetchCount, &r.LastIP, &r.LastSource, &r.ViaInbound, &r.Rules, &r.MatchTarget, &r.WithNodes, &r.OwnRules)
	return r, err
}

// ExportLinks 按创建时间从旧到新返回全部导出链接。
func (s *Store) ExportLinks(ctx context.Context) ([]ExportLinkRow, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+exportLinkCols+" FROM export_links ORDER BY created_at ASC, rowid ASC")
	if err != nil {
		return nil, fmt.Errorf("读取导出链接列表：%w", err)
	}
	defer rows.Close()
	out := []ExportLinkRow{}
	for rows.Next() {
		r, err := scanExportLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ExportLink 按 ID 读取一条导出链接；不存在时返回 ErrNotFound。
func (s *Store) ExportLink(ctx context.Context, id string) (ExportLinkRow, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+exportLinkCols+" FROM export_links WHERE id = ?", id)
	r, err := scanExportLink(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return ExportLinkRow{}, ErrNotFound
	}
	if err != nil {
		return ExportLinkRow{}, fmt.Errorf("读取导出链接 %s：%w", id, err)
	}
	return r, nil
}

// CreateExportLink 新建一条导出链接。
func (s *Store) CreateExportLink(ctx context.Context, x ExportLinkRow) error {
	if err := insertExportLink(ctx, s.db, x); err != nil {
		return fmt.Errorf("新建导出链接：%w", err)
	}
	return nil
}

func insertExportLink(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, x ExportLinkRow) error {
	if x.Rules == "" {
		x.Rules = "[]"
	}
	_, err := db.ExecContext(ctx,
		`INSERT INTO export_links (`+exportLinkCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		x.ID, x.Name, x.TokenHash, x.TokenEnc, x.IncludeTUN, x.AllowPublic, x.CreatedAt,
		x.LastFetchedAt, x.FetchCount, x.PublicFetchCount, x.LastIP, x.LastSource, x.ViaInbound, x.Rules, x.MatchTarget, x.WithNodes, x.OwnRules)
	return err
}

// UpdateExportLink 更新导出链接的名称和选项（ID、token、统计字段不变）；不存在时返回 ErrNotFound。
func (s *Store) UpdateExportLink(ctx context.Context, x ExportLinkRow) error {
	if x.Rules == "" {
		x.Rules = "[]"
	}
	res, err := s.db.ExecContext(ctx,
		"UPDATE export_links SET name = ?, include_tun = ?, allow_public = ?, via_inbound = ?, rules = ?, match_target = ?, with_nodes = ?, own_rules = ? WHERE id = ?",
		x.Name, x.IncludeTUN, x.AllowPublic, x.ViaInbound, x.Rules, x.MatchTarget, x.WithNodes, x.OwnRules, x.ID)
	if err != nil {
		return fmt.Errorf("更新导出链接：%w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ResetExportToken 替换导出链接的 token，并清空此前的拉取统计；不存在时返回 ErrNotFound。
func (s *Store) ResetExportToken(ctx context.Context, id, tokenHash string, tokenEnc []byte) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE export_links SET token_hash = ?, token_enc = ?,
		 last_fetched_at = 0, fetch_count = 0, public_fetch_count = 0, last_ip = '', last_source = ''
		 WHERE id = ?`, tokenHash, tokenEnc, id)
	if err != nil {
		return fmt.Errorf("重置导出链接：%w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteExportLink 删除一条导出链接；不存在时返回 ErrNotFound。
func (s *Store) DeleteExportLink(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM export_links WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("删除导出链接：%w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RecordExportFetch 记录一次订阅拉取（source 为 "lan" 或 "public"）。
func (s *Store) RecordExportFetch(ctx context.Context, id string, at int64, ip, source string) error {
	pubInc := 0
	if source == "public" {
		pubInc = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE export_links SET last_fetched_at = ?, fetch_count = fetch_count + 1,
		 public_fetch_count = public_fetch_count + ?, last_ip = ?, last_source = ? WHERE id = ?`,
		at, pubInc, ip, source, id)
	if err != nil {
		return fmt.Errorf("记录导出拉取：%w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
