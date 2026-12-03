package store

import (
	"context"
	"testing"
)

func TestBanList(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)

	if until, err := s.BanUntil(ctx, "203.0.113.1", 1000); err != nil || until != 0 {
		t.Fatalf("未封禁：until=%d err=%v", until, err)
	}
	if err := s.Ban(ctx, "203.0.113.1", 5000, 5, 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.Ban(ctx, "203.0.113.2", 1500, 5, 1000); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		ip   string
		now  int64
		want int64
	}{
		{"203.0.113.1", 1000, 5000},
		{"203.0.113.1", 4999, 5000},
		{"203.0.113.1", 5000, 0},
		{"203.0.113.2", 1499, 1500},
		{"203.0.113.3", 1000, 0},
	}
	for _, c := range cases {
		if got, err := s.BanUntil(ctx, c.ip, c.now); err != nil || got != c.want {
			t.Errorf("BanUntil(%s, %d) = %d, %v；期望 %d", c.ip, c.now, got, err, c.want)
		}
	}

	// 再次封禁覆盖截止时间，并顺带清理已过期的记录
	if err := s.Ban(ctx, "203.0.113.1", 9000, 6, 2000); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.BanUntil(ctx, "203.0.113.1", 6000); got != 9000 {
		t.Errorf("覆盖后的截止时间 = %d，期望 9000", got)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ban_list").Scan(&n); err != nil || n != 1 {
		t.Errorf("过期记录应被清理：count=%d err=%v", n, err)
	}
}
