package store

import (
	"context"
	"reflect"
	"testing"
)

func TestGroupTraffic(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if err := s.AddGroupTraffic(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GroupTrafficSince(ctx, "2026-01-01"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("没有记录时 = %+v（%v），期望空列表", got, err)
	}
	for _, batch := range [][]GroupTraffic{
		{{Day: "2026-12-04", Key: "g1", Name: "香港", Upload: 1, Download: 10}},
		{{Day: "2026-12-05", Key: "g1", Name: "香港", Upload: 2, Download: 20}, {Day: "2026-12-05", Key: "_none", Name: "", Download: 5}},
		{{Day: "2026-12-05", Key: "g1", Name: "香港节点", Upload: 3, Download: 30}},
	} {
		if err := s.AddGroupTraffic(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GroupTrafficSince(ctx, "2026-12-05")
	want := []GroupTraffic{
		{Day: "2026-12-05", Key: "_none", Download: 5},
		{Day: "2026-12-05", Key: "g1", Name: "香港节点", Upload: 5, Download: 50},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("同一天同一分组应累加、名称取最新：%+v（%v）", got, err)
	}
	if got, _ := s.GroupTrafficSince(ctx, "2026-12-01"); len(got) != 3 {
		t.Errorf("从 12-01 起应有 3 条：%+v", got)
	}
	if err := s.PruneGroupTraffic(ctx, "2026-12-05"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GroupTrafficSince(ctx, "2026-01-01"); len(got) != 2 || got[0].Day != "2026-12-05" {
		t.Errorf("清理后只剩 12-05：%+v", got)
	}

	s.Close()
	if err := s.AddGroupTraffic(ctx, want); err == nil {
		t.Error("数据库关掉后写入应当报错")
	}
	if _, err := s.GroupTrafficSince(ctx, "x"); err == nil {
		t.Error("数据库关掉后读取应当报错")
	}
	if err := s.PruneGroupTraffic(ctx, "x"); err == nil {
		t.Error("数据库关掉后清理应当报错")
	}
}
