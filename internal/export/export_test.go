package export

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

func openTestManager(t *testing.T) (*Manager, *store.Store, *time.Time) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "junction.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.UnixMilli(1700000000000)
	cache := t.TempDir()
	return &Manager{Store: st, Now: func() time.Time { return now }, SubscriptionCache: func(id string) string {
		return filepath.Join(cache, id+".yaml")
	}}, st, &now
}

// writeCache 写入订阅缓存；内容与机场常见的 base64 分享链接订阅一致。
func writeCache(t *testing.T, m *Manager, id, content string) {
	t.Helper()
	if err := os.WriteFile(m.SubscriptionCache(id), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

var b64Sub = base64.StdEncoding.EncodeToString([]byte("ss://" +
	base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:node-pass-7777")) + "@1.2.3.4:8388#香港 01\n"))

func seedApplied(t *testing.T, st *store.Store) int64 {
	t.Helper()
	ctx := context.Background()
	snap := model.Snapshot{
		Subscriptions: []model.Subscription{{
			ID: "sub-1", Name: "主机场", URL: "https://sub.example.com/api?token=real-secret-9999",
			Interval: 3600, Enabled: true,
		}},
		Groups: []model.Group{{
			ID: "g-1", Name: "代理", Type: model.GroupSelect, Members: []string{"DIRECT"}, Providers: []string{"sub-1"},
		}},
		Rules: []model.Rule{{ID: "r-1", Order: 1, Type: model.RuleMatch, Target: "g-1", Enabled: true}},
		BaseSettings: model.BaseSettings{
			MixedPort: 7890, AllowLAN: true, LogLevel: "info",
			DNS: model.DNS{
				Listen: "0.0.0.0:53", Mode: "fake-ip", FakeIPRange: "198.18.0.1/16",
				Nameservers: []string{"https://1.1.1.1/dns-query"}, BootstrapNameservers: []string{"223.5.5.5"},
			},
			TUN: model.TUN{Enable: true, Stack: "mixed", AutoRoute: true, AutoRedirect: true, ExcludeUID: []int{1000}},
		},
	}
	if _, err := st.SaveWorking(ctx, snap, 0); err != nil {
		t.Fatal(err)
	}
	id, err := st.RecordApplied(ctx, store.Revision{CreatedAt: 1000, Message: "初始应用", Snapshot: snap, Kernel: "mihomo"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateListUpdateResetDelete(t *testing.T) {
	ctx := context.Background()
	m, st, now := openTestManager(t)

	// 初始空列表
	if list, err := m.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("空列表 = %v (%v)", list, err)
	}

	// 非法名称被拒
	for _, bad := range []string{"", "   ", strings.Repeat("长", 41)} {
		if _, err := m.Create(ctx, Options{Name: bad, IncludeTUN: false, ViaInbound: ""}); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Create(%q) err = %v，期望 ErrInvalidName", bad, err)
		}
	}

	// 创建两条导出链接：验证 token 长度（32 字符 = 192 bit）且数据库中不存明文
	l1, err := m.Create(ctx, Options{Name: " 我的 iPhone ", IncludeTUN: false, ViaInbound: ""})
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	l2, err := m.Create(ctx, Options{Name: "工作笔记本", IncludeTUN: true, ViaInbound: ""})
	if err != nil {
		t.Fatal(err)
	}
	if l1.Name != "我的 iPhone" || len(l1.Token) != 32 || l1.IncludeTUN || l1.AllowPublic || !l2.IncludeTUN {
		t.Fatalf("创建结果异常：l1=%+v l2=%+v", l1, l2)
	}
	if l1.Token == l2.Token || l1.ID == l2.ID {
		t.Fatal("两次创建产出了相同的 ID 或 token")
	}

	// 数据库行中不含明文 token
	rows, _ := st.ExportLinks(ctx)
	if bytes.Contains(rows[0].TokenEnc, []byte(l1.Token)) || rows[0].TokenHash == l1.Token {
		t.Fatal("数据库存储泄露了明文 token")
	}

	// List / Get 解密一致
	list, err := m.List(ctx)
	if err != nil || len(list) != 2 || list[0].Token != l1.Token || list[1].Token != l2.Token {
		t.Fatalf("List = %+v (%v)", list, err)
	}
	if got, err := m.Get(ctx, l1.ID); err != nil || got.Token != l1.Token {
		t.Errorf("Get = %+v (%v)", got, err)
	}
	if _, err := m.Get(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get(missing) = %v", err)
	}

	// Update
	newName, tunOn, pubOn := "主力手机", true, true
	updated, err := m.Update(ctx, l1.ID, Patch{Name: &newName, IncludeTUN: &tunOn, AllowPublic: &pubOn})
	if err != nil || updated.Name != "主力手机" || !updated.IncludeTUN || !updated.AllowPublic || updated.Token != l1.Token {
		t.Fatalf("Update = %+v (%v)", updated, err)
	}
	empty := "  "
	if _, err := m.Update(ctx, l1.ID, Patch{Name: &empty}); !errors.Is(err, ErrInvalidName) {
		t.Errorf("Update 空名称：err = %v", err)
	}
	if _, err := m.Update(ctx, "missing", Patch{IncludeTUN: &tunOn}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Update 不存在：err = %v", err)
	}

	// ResetToken 生成新 token，清空统计
	_ = st.RecordExportFetch(ctx, l1.ID, 5000, "192.168.1.9", "lan")
	reset, err := m.ResetToken(ctx, l1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reset.Token == l1.Token || len(reset.Token) != 32 || reset.FetchCount != 0 || reset.LastFetchedAt != 0 || reset.LastIP != "" {
		t.Errorf("ResetToken = %+v", reset)
	}
	if _, err := m.ResetToken(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ResetToken(missing) = %v", err)
	}

	// Delete
	if err := m.Delete(ctx, l1.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, l1.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("重复 Delete = %v", err)
	}
}

func TestPreviewAndFetch(t *testing.T) {
	ctx := context.Background()
	m, st, now := openTestManager(t)

	link, err := m.Create(ctx, Options{Name: "iPhone", IncludeTUN: false, ViaInbound: ""})
	if err != nil {
		t.Fatal(err)
	}
	// 尚未应用任何配置时：Preview 报 ErrNoApplied，Fetch 返回 ok=false（统一 404）
	if _, _, err := m.Preview(ctx, link.ID, false); !errors.Is(err, ErrNoApplied) {
		t.Errorf("未应用时 Preview err = %v，期望 ErrNoApplied", err)
	}
	if _, ok, err := m.Fetch(ctx, link.Token, "192.168.1.20", "lan", false); err != nil || ok {
		t.Errorf("未应用时 Fetch = ok:%v err:%v", ok, err)
	}

	revID := seedApplied(t, st)

	// 订阅还没拉到或解析不了：Preview 报 ErrNoNodes，Fetch 报错（不导出缺节点的配置）
	if _, _, err := m.Preview(ctx, link.ID, false); !errors.Is(err, ErrNoNodes) || !strings.Contains(err.Error(), "主机场") {
		t.Errorf("没有缓存时 Preview err = %v，期望 ErrNoNodes", err)
	}
	if _, ok, err := m.Fetch(ctx, link.Token, "192.168.1.20", "lan", false); err == nil || ok {
		t.Errorf("没有缓存时 Fetch = ok:%v err:%v", ok, err)
	}
	writeCache(t, m, "sub-1", "not a subscription")
	if _, _, err := m.Preview(ctx, link.ID, false); !errors.Is(err, ErrNoNodes) || !strings.Contains(err.Error(), "无法解析") {
		t.Errorf("缓存无法解析时 Preview err = %v", err)
	}
	writeCache(t, m, "sub-1", b64Sub)

	// Preview 默认打码（节点只留名称和类型），reveal=true 显示完整节点；任何时候都不带原始订阅地址
	masked, gotRev, err := m.Preview(ctx, link.ID, false)
	if err != nil || gotRev != revID {
		t.Fatalf("Preview(masked) err=%v rev=%d", err, gotRev)
	}
	if bytes.Contains(masked, []byte("node-pass-7777")) || bytes.Contains(masked, []byte("1.2.3.4")) || !bytes.Contains(masked, []byte("name: 香港 01")) {
		t.Errorf("默认预览未打码节点：\n%s", masked)
	}
	revealed, _, err := m.Preview(ctx, link.ID, true)
	if err != nil || !bytes.Contains(revealed, []byte("node-pass-7777")) {
		t.Errorf("reveal=true 预览未显示完整节点：\n%s (%v)", revealed, err)
	}
	for _, b := range [][]byte{masked, revealed} {
		if bytes.Contains(b, []byte("sub.example.com")) || bytes.Contains(b, []byte("real-secret-9999")) {
			t.Errorf("导出不应包含原始订阅地址：\n%s", b)
		}
	}
	if _, _, err := m.Preview(ctx, "missing", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Preview(missing) = %v", err)
	}

	// Fetch：错误 token、短 token、含非法字符的 token 全部 ok=false
	tampered := link.Token[:31] + "X"
	if tampered == link.Token {
		tampered = link.Token[:31] + "Y"
	}
	for _, bad := range []string{"", "short", "invalid+chars/token==================", tampered} {
		if _, ok, err := m.Fetch(ctx, bad, "192.168.1.20", "lan", false); err != nil || ok {
			t.Errorf("Fetch(%q) 应失败：ok=%v err=%v", bad, ok, err)
		}
	}

	// 局域网正常拉取（requirePublic=false）
	*now = time.UnixMilli(1700000055000)
	body, ok, err := m.Fetch(ctx, link.Token, "192.168.1.20", "lan", false)
	if err != nil || !ok {
		t.Fatalf("局域网 Fetch 失败：ok=%v err=%v", ok, err)
	}
	for _, absent := range []string{"secret:", "external-controller", "exclude-uid", "auto-redirect", "\ntun:\n"} {
		if bytes.Contains(body, []byte(absent)) {
			t.Errorf("导出 YAML 不应包含 %q：\n%s", absent, body)
		}
	}
	if bytes.Contains(body, []byte("real-secret-9999")) || !bytes.Contains(body, []byte("type: inline")) ||
		!bytes.Contains(body, []byte("node-pass-7777")) || !bytes.Contains(body, []byte("listen: 127.0.0.1:1053")) {
		t.Errorf("导出 YAML 应以 inline 节点代替订阅地址，并带客户端 DNS：\n%s", body)
	}

	// 未开启 allowPublic 时，公网拉取（requirePublic=true）被拒
	if _, ok, err := m.Fetch(ctx, link.Token, "203.0.113.5", "public", true); err != nil || ok {
		t.Errorf("未开启 allowPublic 时公网拉取应返回 false：ok=%v err=%v", ok, err)
	}
	// 开启 allowPublic 后公网拉取成功，统计分别累加
	pubOn := true
	if _, err := m.Update(ctx, link.ID, Patch{AllowPublic: &pubOn}); err != nil {
		t.Fatal(err)
	}
	*now = time.UnixMilli(1700000099000)
	if _, ok, err := m.Fetch(ctx, link.Token, "203.0.113.5", "public", true); err != nil || !ok {
		t.Fatalf("开启 allowPublic 后公网拉取失败：ok=%v err=%v", ok, err)
	}

	after, _ := m.Get(ctx, link.ID)
	if after.FetchCount != 2 || after.PublicFetchCount != 1 || after.LastIP != "203.0.113.5" || after.LastSource != "public" || after.LastFetchedAt != 1700000099000 {
		t.Errorf("拉取统计 = %+v", after)
	}

	// 重置 token 后旧 token 立即失效，新 token 可用
	reset, err := m.ResetToken(ctx, link.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := m.Fetch(ctx, link.Token, "192.168.1.20", "lan", false); ok {
		t.Error("重置后旧 token 仍能拉取")
	}
	if _, ok, _ := m.Fetch(ctx, reset.Token, "192.168.1.20", "lan", false); !ok {
		t.Error("重置后新 token 不能拉取")
	}

	// 响应头检查
	rec := httptest.NewRecorder()
	WriteSubscriptionResponse(rec, body)
	if rec.Code != 200 || rec.Header().Get("Profile-Update-Interval") != "24" ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "Junction.yaml") {
		t.Errorf("响应头不符合预期：%d %v", rec.Code, rec.Header())
	}
}

func TestBackupPreservesExportLinks(t *testing.T) {
	ctx := context.Background()
	m1, st1, _ := openTestManager(t)
	seedApplied(t, st1)
	created, err := m1.Create(ctx, Options{Name: "平板", IncludeTUN: true, ViaInbound: ""})
	if err != nil {
		t.Fatal(err)
	}

	backupPath, err := st1.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.ReadBackup(ctx, backupPath)
	if err != nil {
		t.Fatal(err)
	}

	// 导入到全新数据库：密钥与导出链接一并恢复，原 token 可继续拉取与解密
	m2, st2, _ := openTestManager(t)
	if err := st2.Replace(ctx, b, store.KernelSecretKey, store.PasswordKey); err != nil {
		t.Fatal(err)
	}
	got, err := m2.Get(ctx, created.ID)
	if err != nil || got.Token != created.Token || !got.IncludeTUN {
		t.Fatalf("恢复备份后解密失败：got=%+v err=%v", got, err)
	}
	writeCache(t, m2, "sub-1", b64Sub)
	if body, ok, err := m2.Fetch(ctx, created.Token, "192.168.1.88", "lan", false); err != nil || !ok || !bytes.Contains(body, []byte("\ntun:\n")) {
		t.Fatalf("恢复备份后原订阅链接不可用：ok=%v err=%v", ok, err)
	}
}

func TestViaInbound(t *testing.T) {
	ctx := context.Background()
	m, st, _ := openTestManager(t)
	snap := model.Snapshot{
		Subscriptions: []model.Subscription{{ID: "sub-1", Name: "主机场", URL: "https://sub.example.com/api?token=real-secret-9999", Interval: 3600, Enabled: true}},
		Groups:        []model.Group{{ID: "g-1", Name: "代理", Type: model.GroupSelect, Members: []string{"DIRECT"}, Providers: []string{"sub-1"}}},
		Rules:         []model.Rule{{ID: "r-1", Order: 1, Type: model.RuleMatch, Target: "g-1", Enabled: true}},
		Inbounds: []model.Inbound{
			{ID: "in-1", Name: "回家", Type: model.InboundShadowsocks, Port: 8388, Enabled: true, Exit: "g-1", Cipher: "2022-blake3-aes-128-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZg=="},
			{ID: "in-2", Name: "停用", Type: model.InboundShadowsocks, Port: 8389, Enabled: false, Cipher: "2022-blake3-aes-128-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZg=="},
		},
		BaseSettings: model.BaseSettings{MixedPort: 7890, LogLevel: "info", DNS: model.DNS{Listen: "0.0.0.0:53", Mode: "redir-host"}},
	}
	if _, err := st.SaveWorking(ctx, snap, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordApplied(ctx, store.Revision{CreatedAt: 1000, Snapshot: snap, Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Create(ctx, Options{Name: "iPhone", ViaInbound: "in-1"}); !errors.Is(err, ErrRules) {
		t.Errorf("经家里不选兜底：err = %v，期望 ErrRules", err)
	}
	link, err := m.Create(ctx, Options{Name: "iPhone", IncludeTUN: false, ViaInbound: "in-1", MatchTarget: HomeTarget})
	if err != nil || link.ViaInbound != "in-1" || !link.OwnRules {
		t.Fatalf("Create = %+v (%v)", link, err)
	}
	// 还没设置对外地址
	if _, _, err := m.Preview(ctx, link.ID, false); !errors.Is(err, ErrHome) || !strings.Contains(err.Error(), "对外地址") {
		t.Errorf("没有对外地址时 Preview err = %v", err)
	}
	if err := st.SetSetting(ctx, "inbound_host", "home.example.com"); err != nil {
		t.Fatal(err)
	}
	// 订阅缓存不存在也能导出：经家里上网时不读订阅节点
	masked, _, err := m.Preview(ctx, link.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(masked, []byte("home.example.com")) || bytes.Contains(masked, []byte("MDEyMzQ1Njc4OWFiY2RlZg==")) || !bytes.Contains(masked, []byte("name: 家里（回家）")) {
		t.Errorf("预览应隐藏家里节点：\n%s", masked)
	}
	body, ok, err := m.Fetch(ctx, link.Token, "192.168.1.20", "lan", false)
	if err != nil || !ok {
		t.Fatalf("Fetch ok=%v err=%v", ok, err)
	}
	for _, want := range []string{"server: home.example.com", "password: MDEyMzQ1Njc4OWFiY2RlZg==", "rules:\n  - MATCH,家里（回家）\n"} {
		if !bytes.Contains(body, []byte(want)) {
			t.Errorf("导出缺少 %q：\n%s", want, body)
		}
	}
	if bytes.Contains(body, []byte("proxy-providers")) || bytes.Contains(body, []byte("proxy-groups")) || bytes.Contains(body, []byte("sub.example.com")) {
		t.Errorf("经家里上网时不应导出订阅：\n%s", body)
	}

	// 同时带上订阅节点：要读订阅缓存，手动选择的分组家里排最前、订阅节点照常 inline
	yes := true
	if got, err := m.Update(ctx, link.ID, Patch{WithNodes: &yes}); err != nil || !got.WithNodes {
		t.Fatalf("开启同时带上订阅节点 = %+v (%v)", got, err)
	}
	if _, _, err := m.Preview(ctx, link.ID, false); !errors.Is(err, ErrNoNodes) {
		t.Errorf("带订阅节点但没有缓存时 Preview err = %v，期望 ErrNoNodes", err)
	}
	writeCache(t, m, "sub-1", b64Sub)
	body, ok, err = m.Fetch(ctx, link.Token, "192.168.1.20", "lan", false)
	if err != nil || !ok {
		t.Fatalf("Fetch ok=%v err=%v", ok, err)
	}
	for _, want := range []string{"server: home.example.com", "proxy-providers:", "proxies: [家里（回家）, DIRECT]", "use: [主机场]"} {
		if !bytes.Contains(body, []byte(want)) {
			t.Errorf("两者都带时导出缺少 %q：\n%s", want, body)
		}
	}
	if bytes.Contains(body, []byte("sub.example.com")) {
		t.Errorf("不应导出原始订阅地址：\n%s", body)
	}

	// 选了停用或不存在的入站
	for _, id := range []string{"in-2", "in-gone"} {
		v := id
		if _, err := m.Update(ctx, link.ID, Patch{ViaInbound: &v}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := m.Preview(ctx, link.ID, false); !errors.Is(err, ErrHome) {
			t.Errorf("%s：Preview err = %v，期望 ErrHome", id, err)
		}
	}
	// 改回照常导出订阅节点
	empty := ""
	if _, err := m.Update(ctx, link.ID, Patch{ViaInbound: &empty}); !errors.Is(err, ErrRules) {
		t.Errorf("改回订阅节点但兜底还是家里：err = %v", err)
	}
	direct := "DIRECT"
	got, err := m.Update(ctx, link.ID, Patch{ViaInbound: &empty, MatchTarget: &direct})
	if err != nil || got.ViaInbound != "" || got.WithNodes || !got.OwnRules {
		t.Fatalf("改回订阅节点后不再经家里，也不再记“同时带上订阅节点”：%+v (%v)", got, err)
	}
	if _, _, err := m.Preview(ctx, link.ID, false); err != nil {
		t.Errorf("改回后应按订阅导出：err = %v", err)
	}
	// 不经家里时新建也不记“同时带上订阅节点”
	if l, err := m.Create(ctx, Options{Name: "平板", WithNodes: true}); err != nil || l.WithNodes {
		t.Errorf("不经家里新建 = %+v (%v)", l, err)
	}
}
