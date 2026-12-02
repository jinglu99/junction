//go:build integration

package main

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/jinglu99/junction/internal/kernel/mihomo"
)

// 初始配置要能通过真实 mihomo 的校验。
func TestInitializeWithRealMihomo(t *testing.T) {
	bin := os.Getenv("MIHOMO_BIN")
	if bin == "" {
		t.Skip("未设置 MIHOMO_BIN")
	}
	cfg := testConfig(t)
	var out bytes.Buffer
	if err := initialize(context.Background(), cfg, mihomo.Validator{Bin: bin, DataDir: mihomoDir(cfg)}, &out); err != nil {
		t.Fatal(err)
	}
}
