package store

import (
	"context"
	"testing"
)

func TestKernelUpdates(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if got, err := s.KernelUpdates(ctx, 10); err != nil || len(got) != 0 || got == nil {
		t.Fatalf("还没有历史时 = %+v（%v），期望空列表", got, err)
	}
	var last int64
	for i, u := range []KernelUpdate{
		{CreatedAt: 1000, Kernel: "mihomo", From: "v1.19.34", To: "v1.19.35", Result: UpdateUpdated, Message: "v1.19.34 → v1.19.35", DurationMS: 4200},
		{CreatedAt: 2000, Kernel: "mihomo", From: "v1.19.35", To: "v1.19.36", Result: UpdateRolledBack, Message: "新版本启动后不正常", DurationMS: 31000},
		{CreatedAt: 3000, Kernel: "mihomo", From: "v1.19.35", To: "v1.19.37", Result: UpdateFailed, Message: "sha256 不一致", DurationMS: 900},
	} {
		id, err := s.RecordKernelUpdate(ctx, u)
		if err != nil || id != int64(i+1) {
			t.Fatalf("记录第 %d 条：id = %d（%v）", i+1, id, err)
		}
		last = id
	}
	got, err := s.KernelUpdates(ctx, 10)
	if err != nil || len(got) != 3 || got[0].ID != last || got[0].Result != UpdateFailed || got[2].ID != 1 || got[1].DurationMS != 31000 || got[2].Message != "v1.19.34 → v1.19.35" {
		t.Errorf("KernelUpdates = %+v（%v）", got, err)
	}
	if got[0].Source != SourceManual {
		t.Errorf("没写来源时按手动记：%q", got[0].Source)
	}
	if got, _ := s.KernelUpdates(ctx, 2); len(got) != 2 || got[0].ID != 3 {
		t.Errorf("limit = 2 时 = %+v", got)
	}
	s.Close()
	if _, err := s.AutoUpdateFailed(ctx, "mihomo", "v1.19.36"); err == nil {
		t.Error("数据库关掉后查询应当报错")
	}
	if _, err := s.KernelUpdates(ctx, 10); err == nil {
		t.Error("数据库关掉后应当报错")
	}
	if _, err := s.RecordKernelUpdate(ctx, KernelUpdate{}); err == nil {
		t.Error("数据库关掉后记录应当报错")
	}
}

func TestAutoUpdateFailed(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	for _, u := range []KernelUpdate{
		{Kernel: "mihomo", To: "v1.19.36", Result: UpdateRolledBack, Source: SourceAuto},
		{Kernel: "mihomo", To: "v1.19.37", Result: UpdateFailed, Source: SourceManual},
		{Kernel: "mihomo", To: "v1.19.38", Result: UpdateUpdated, Source: SourceAuto},
		{Kernel: "singbox", To: "1.14.8", Result: UpdateFailed, Source: SourceAuto},
	} {
		if _, err := s.RecordKernelUpdate(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		kernel, to string
		want       bool
	}{
		{"mihomo", "v1.19.36", true},  // 自动更新被切回
		{"mihomo", "v1.19.37", false}, // 手动更新失败不拦自动更新
		{"mihomo", "v1.19.38", false}, // 成功过
		{"mihomo", "1.14.8", false},   // 别的内核
		{"singbox", "1.14.8", true},
		{"mihomo", "v1.19.99", false},
	} {
		if got, err := s.AutoUpdateFailed(ctx, c.kernel, c.to); err != nil || got != c.want {
			t.Errorf("%s %s = %v（%v），期望 %v", c.kernel, c.to, got, err, c.want)
		}
	}
	if got, _ := s.KernelUpdates(ctx, 1); got[0].Source != SourceAuto {
		t.Errorf("来源 = %q", got[0].Source)
	}
}
