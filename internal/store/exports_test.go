package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestExportLinksCRUD(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)

	if list, err := s.ExportLinks(ctx); err != nil || len(list) != 0 {
		t.Fatalf("初始列表应为空：%v %v", list, err)
	}
	if _, err := s.ExportLink(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("读取不存在的链接：err=%v，期望 ErrNotFound", err)
	}

	first := ExportLinkRow{
		ID: "e1", Name: "手机", TokenHash: "h1", TokenEnc: []byte{1, 2, 3},
		IncludeTUN: false, AllowPublic: false, CreatedAt: 1000, Rules: "[]",
	}
	second := ExportLinkRow{
		ID: "e2", Name: "笔记本", TokenHash: "h2", TokenEnc: []byte{4, 5, 6},
		IncludeTUN: true, AllowPublic: true, CreatedAt: 2000, ViaInbound: "in-a",
		Rules: `[{"type":"DOMAIN","value":"a.com","target":"DIRECT"}]`, MatchTarget: "REJECT", WithNodes: true, OwnRules: true,
	}
	if err := s.CreateExportLink(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateExportLink(ctx, second); err != nil {
		t.Fatal(err)
	}
	// token_hash 唯一约束
	if err := s.CreateExportLink(ctx, ExportLinkRow{ID: "e3", Name: "重", TokenHash: "h1", TokenEnc: []byte{1}}); err == nil {
		t.Error("重复 token_hash 应报错")
	}

	list, err := s.ExportLinks(ctx)
	if err != nil || !reflect.DeepEqual(list, []ExportLinkRow{first, second}) {
		t.Fatalf("列表 = %+v (%v)", list, err)
	}
	if got, err := s.ExportLink(ctx, "e2"); err != nil || !reflect.DeepEqual(got, second) {
		t.Errorf("ExportLink(e2) = %+v (%v)", got, err)
	}

	// 更新属性
	if err := s.UpdateExportLink(ctx, ExportLinkRow{ID: "e1", Name: "我的 iPhone", IncludeTUN: true, AllowPublic: true, ViaInbound: "in-b", MatchTarget: "DIRECT", WithNodes: true, OwnRules: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateExportLink(ctx, ExportLinkRow{ID: "missing", Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("更新不存在链接：err=%v", err)
	}

	// 记录拉取（局域网 + 公网）
	if err := s.RecordExportFetch(ctx, "e1", 3000, "192.168.1.50", "lan"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordExportFetch(ctx, "e1", 4000, "203.0.113.8", "public"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordExportFetch(ctx, "missing", 4000, "1.1.1.1", "lan"); !errors.Is(err, ErrNotFound) {
		t.Errorf("不存在链接记录拉取：err=%v", err)
	}
	got, err := s.ExportLink(ctx, "e1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "我的 iPhone" || !got.IncludeTUN || !got.AllowPublic || got.ViaInbound != "in-b" || got.Rules != "[]" || got.MatchTarget != "DIRECT" || !got.WithNodes || !got.OwnRules ||
		got.LastFetchedAt != 4000 || got.FetchCount != 2 || got.PublicFetchCount != 1 ||
		got.LastIP != "203.0.113.8" || got.LastSource != "public" {
		t.Errorf("更新并拉取后 = %+v", got)
	}

	// 重置 token 清空拉取统计
	if err := s.ResetExportToken(ctx, "e1", "h1-new", []byte{9, 9}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetExportToken(ctx, "missing", "hx", []byte{1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("重置不存在链接：err=%v", err)
	}
	got, _ = s.ExportLink(ctx, "e1")
	if got.TokenHash != "h1-new" || !reflect.DeepEqual(got.TokenEnc, []byte{9, 9}) ||
		got.LastFetchedAt != 0 || got.FetchCount != 0 || got.PublicFetchCount != 0 || got.LastIP != "" || got.LastSource != "" {
		t.Errorf("重置后 = %+v", got)
	}

	// 删除
	if err := s.DeleteExportLink(ctx, "e1"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteExportLink(ctx, "e1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("重复删除：err=%v", err)
	}
	if list, _ := s.ExportLinks(ctx); len(list) != 1 || list[0].ID != "e2" {
		t.Errorf("删除后列表 = %+v", list)
	}
}
