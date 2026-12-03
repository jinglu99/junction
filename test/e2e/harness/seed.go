package harness

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/httpapi"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// Password 是端到端环境里的管理密码。
const Password = "e2e-password"

// KernelSecretKey 与 cmd/junction 中的同名常量一致。
const KernelSecretKey = store.KernelSecretKey

func (e *Env) DBPath() string { return filepath.Join(e.Dir, "junction.db") }

// BaseSnapshot 是每个用例的初始工作副本：只监听本机、不访问外网。
func (e *Env) BaseSnapshot() (model.Snapshot, error) {
	_, port, _ := net.SplitHostPort(e.MixedAddr)
	mixed, _ := strconv.Atoi(port)
	dns, err := freePort()
	if err != nil {
		return model.Snapshot{}, err
	}
	return model.Snapshot{
		Rules: []model.Rule{
			{ID: "r-lan", Order: 1, Type: model.RuleIPCIDR, Value: "10.255.0.0/16", Target: model.Direct, NoResolve: true, Enabled: true, Note: "局域网"},
			{ID: "r-match", Order: 2, Type: model.RuleMatch, Target: model.Direct, Enabled: true},
		},
		BaseSettings: model.BaseSettings{
			MixedPort: mixed, LogLevel: "info",
			DNS: model.DNS{Listen: net.JoinHostPort("127.0.0.1", strconv.Itoa(dns)), Mode: "redir-host",
				Nameservers: []string{"127.0.0.1"}, BootstrapNameservers: []string{"127.0.0.1"}},
			TUN: model.TUN{Stack: "system"},
		},
	}, nil
}

// Applier 返回与生产组装方式一致的应用流程（真实 mihomo 校验与热加载）。
func (e *Env) Applier(st *store.Store, mihomoBin string) *apply.Applier {
	u, _ := url.Parse(e.KernelAPI)
	return &apply.Applier{
		Store: st,
		Kernel: &mihomo.Adapter{
			Validator: mihomo.Validator{Bin: mihomoBin, DataDir: e.MihomoDir},
			Client:    &mihomo.Client{BaseURL: e.KernelAPI, Secret: e.KernelSecret},
		},
		ConfigPath: e.ConfigPath,
		Render:     kernel.RenderOptions{Controller: u.Host, Secret: e.KernelSecret, ManagerUID: os.Getuid()},
	}
}

// Seed 重建数据库：写入密码、内核 secret 和初始工作副本，并应用一次得到版本 #1。
func (e *Env) Seed(ctx context.Context, mihomoBin string) error {
	for _, p := range []string{e.DBPath(), e.DBPath() + "-wal", e.DBPath() + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	st, err := store.Open(ctx, e.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	if err := httpapi.SetPassword(ctx, st, Password); err != nil {
		return err
	}
	if err := st.SetSetting(ctx, KernelSecretKey, e.KernelSecret); err != nil {
		return err
	}
	snap, err := e.BaseSnapshot()
	if err != nil {
		return err
	}
	if _, err := st.SaveWorking(ctx, snap, 0); err != nil {
		return err
	}
	if _, err := e.Applier(st, mihomoBin).Apply(ctx, "初始配置", nil); err != nil {
		return fmt.Errorf("初始应用失败：%w", err)
	}
	return nil
}
