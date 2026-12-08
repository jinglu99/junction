package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/mask"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

func workingVer(t *testing.T, e *env) string {
	t.Helper()
	_, b := e.do("GET", "/api/working", nil)
	var wk struct {
		Version  int64          `json:"version"`
		Snapshot model.Snapshot `json:"snapshot"`
	}
	json.Unmarshal(b, &wk)
	return strconv.FormatInt(wk.Version, 10)
}

func storedInbound(t *testing.T, st *store.Store, id string) model.Inbound {
	t.Helper()
	wk, err := st.Working(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := findInbound(wk.Snapshot, id)
	if i < 0 {
		t.Fatalf("入站 %s 不在工作副本里", id)
	}
	return wk.Snapshot.Inbounds[i]
}

func ssInbound(name string, port int) map[string]any {
	return map[string]any{"name": name, "type": "shadowsocks", "port": port, "enabled": true, "exit": "g1", "udp": true}
}

func TestInboundCRUD(t *testing.T) {
	e := newPublicEnv(t, "")

	code, b := e.do("POST", "/api/inbounds", ssInbound("回家", 8388), "If-Match", workingVer(t, e.env))
	if code != 200 {
		t.Fatalf("新建：%d %s", code, b)
	}
	var created struct{ ID string }
	json.Unmarshal(b, &created)
	x := storedInbound(t, e.st, created.ID)
	key, err := base64.StdEncoding.DecodeString(x.Password)
	if x.Cipher != "2022-blake3-aes-128-gcm" || err != nil || len(key) != 16 {
		t.Fatalf("新建时自动生成密钥：%+v", x)
	}

	// 页面拿到的工作副本里密钥打码
	_, b = e.do("GET", "/api/working", nil)
	if strings.Contains(string(b), x.Password) || !strings.Contains(string(b), mask.Hidden) {
		t.Errorf("工作副本没有打码：%s", b)
	}

	// 原样提交打码值：密钥不变；改成 256 位加密：密钥按新长度重新生成
	upd := ssInbound("回家", 8388)
	upd["password"] = mask.Hidden
	upd["cipher"] = x.Cipher
	if code, b := e.do("PUT", "/api/inbounds/"+x.ID, upd, "If-Match", workingVer(t, e.env)); code != 200 {
		t.Fatalf("修改：%d %s", code, b)
	}
	if y := storedInbound(t, e.st, x.ID); y.Password != x.Password {
		t.Errorf("提交打码值时密钥不应变化")
	}
	upd["cipher"] = "2022-blake3-aes-256-gcm"
	e.do("PUT", "/api/inbounds/"+x.ID, upd, "If-Match", workingVer(t, e.env))
	y := storedInbound(t, e.st, x.ID)
	if key, _ := base64.StdEncoding.DecodeString(y.Password); len(key) != 32 {
		t.Errorf("换成 256 位加密后密钥应为 32 字节：%+v", y)
	}

	// 重置密钥
	if code, _ := e.do("POST", "/api/inbounds/"+x.ID+"/reset-key", nil, "If-Match", workingVer(t, e.env)); code != 200 {
		t.Fatal("重置密钥失败")
	}
	if z := storedInbound(t, e.st, x.ID); z.Password == y.Password {
		t.Error("重置后密钥应变化")
	}

	// 被入站当出口引用的分组不能删除
	if code, b := e.do("DELETE", "/api/groups/g1", nil, "If-Match", workingVer(t, e.env)); code != 422 || !strings.Contains(string(b), "入站「回家」的出口") {
		t.Errorf("删除被入站引用的分组：%d %s", code, b)
	}

	for _, c := range []struct{ method, path string }{
		{"PUT", "/api/inbounds/gone"}, {"DELETE", "/api/inbounds/gone"}, {"POST", "/api/inbounds/gone/reset-key"},
	} {
		if code, _ := e.do(c.method, c.path, ssInbound("x", 9999), "If-Match", workingVer(t, e.env)); code != 404 {
			t.Errorf("%s %s 不存在时 = %d", c.method, c.path, code)
		}
	}
	if code, _ := e.do("DELETE", "/api/inbounds/"+x.ID, nil, "If-Match", workingVer(t, e.env)); code != 200 {
		t.Fatal("删除失败")
	}
	wk, _ := e.st.Working(context.Background())
	if len(wk.Snapshot.Inbounds) != 0 {
		t.Errorf("删除后仍有入站：%+v", wk.Snapshot.Inbounds)
	}
}

func TestInboundPorts(t *testing.T) {
	e := newPublicEnv(t, "")
	for _, c := range []struct {
		port int
		want string
	}{
		{7890, "入站「a」：端口 7890 已被代理端口占用"},
		{8080, "入站「a」：端口 8080 已被管理端口占用"},
	} {
		code, b := e.do("POST", "/api/inbounds", ssInbound("a", c.port), "If-Match", workingVer(t, e.env))
		if e := errCode(t, b); code != 422 || e.Message != c.want || len(e.Errors) != 1 || e.Errors[0].Entity != model.ValidateInbound {
			t.Errorf("端口 %d：%d %s", c.port, code, b)
		}
	}
	// 订阅端口只在开着公网访问时占用
	if code, b := e.do("POST", "/api/inbounds", ssInbound("a", 8081), "If-Match", workingVer(t, e.env)); code != 200 {
		t.Fatalf("公网访问关着时 8081 可用：%d %s", code, b)
	}
	var created struct{ ID string }
	_, b := e.do("POST", "/api/inbounds", ssInbound("b", 9000), "If-Match", workingVer(t, e.env))
	json.Unmarshal(b, &created)
	// 反过来：订阅端口不能用开着的入站的端口
	code, b := e.do("PUT", "/api/public-access", map[string]any{"enabled": true, "baseUrl": "https://sub.example.com", "listen": "127.0.0.1:9000"})
	if code != 422 || !strings.Contains(string(b), "入站「b」的端口") {
		t.Errorf("订阅端口和入站冲突：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/public-access", map[string]any{"enabled": true, "baseUrl": "https://sub.example.com", "listen": "127.0.0.1:0"}); code != 200 {
		t.Fatalf("开启公网访问：%d %s", code, b)
	}
	e.st.SetSetting(context.Background(), "public_access", `{"enabled":true,"baseUrl":"https://sub.example.com","listen":"127.0.0.1:9001"}`)
	upd := ssInbound("b", 9001)
	if code, b := e.do("PUT", "/api/inbounds/"+created.ID, upd, "If-Match", workingVer(t, e.env)); code != 422 || !strings.Contains(string(b), "已被订阅端口占用") {
		t.Errorf("改成订阅端口：%d %s", code, b)
	}
	upd["enabled"] = false
	if code, b := e.do("PUT", "/api/inbounds/"+created.ID, upd, "If-Match", workingVer(t, e.env)); code != 200 {
		t.Errorf("停用的入站不占端口：%d %s", code, b)
	}
}

func TestInboundShare(t *testing.T) {
	e := newPublicEnv(t, "")
	_, b := e.do("POST", "/api/inbounds", ssInbound("回家", 8388), "If-Match", workingVer(t, e.env))
	var created struct{ ID string }
	json.Unmarshal(b, &created)

	if code, b := e.do("GET", "/api/inbounds/"+created.ID+"/share", nil); code != 422 || !strings.Contains(string(b), "还没有设置对外地址") {
		t.Errorf("没有对外地址：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/inbound-settings", map[string]string{"host": "https://home.example.com"}); code != 422 {
		t.Errorf("对外地址带协议：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/inbound-settings", map[string]string{"host": " [2001:db8::1] "}); code != 200 || !strings.Contains(string(b), `"2001:db8::1"`) {
		t.Errorf("保存 IPv6 对外地址：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/inbound-settings", map[string]string{"host": "home.example.com"}); code != 200 {
		t.Fatalf("保存对外地址：%d %s", code, b)
	}
	if code, b := e.do("GET", "/api/inbound-settings", nil); code != 200 || !strings.Contains(string(b), "home.example.com") {
		t.Errorf("读取对外地址：%d %s", code, b)
	}

	var share inboundShareResp
	code, b := e.do("GET", "/api/inbounds/"+created.ID+"/share", nil)
	json.Unmarshal(b, &share)
	x := storedInbound(t, e.st, created.ID)
	if code != 200 || !strings.HasPrefix(share.Link, "ss://") || !strings.Contains(share.Link, "@home.example.com:8388#") || share.Password != x.Password || share.Applied {
		t.Errorf("分享（未应用）：%d %+v", code, share)
	}

	// 应用后标记为已应用
	if _, err := e.st.RecordApplied(context.Background(), store.Revision{CreatedAt: 2, Message: "入站", Snapshot: storedSnapshot(t, e.st), Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}
	_, b = e.do("GET", "/api/inbounds/"+created.ID+"/share", nil)
	json.Unmarshal(b, &share)
	if !share.Applied {
		t.Errorf("应用后应标记为已应用：%+v", share)
	}
	if code, _ := e.do("GET", "/api/inbounds/gone/share", nil); code != 404 {
		t.Errorf("不存在的入站 = %d", code)
	}
}

func storedSnapshot(t *testing.T, st *store.Store) model.Snapshot {
	wk, err := st.Working(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return wk.Snapshot
}

func TestExportViaInbound(t *testing.T) {
	e := newPublicEnv(t, "")
	_, b := e.do("POST", "/api/inbounds", ssInbound("回家", 8388), "If-Match", workingVer(t, e.env))
	var created struct{ ID string }
	json.Unmarshal(b, &created)

	if code, b := e.do("POST", "/api/exports", map[string]any{"name": "iPhone", "viaInbound": "gone"}); code != 422 || !strings.Contains(string(b), "选的入站不存在") {
		t.Errorf("选不存在的入站：%d %s", code, b)
	}
	code, b := e.do("POST", "/api/exports", map[string]any{"name": "iPhone", "viaInbound": created.ID, "matchTarget": "HOME"})
	var link struct{ ID, ViaInbound string }
	json.Unmarshal(b, &link)
	if code != 200 || link.ViaInbound != created.ID {
		t.Fatalf("新建经家里的链接：%d %s", code, b)
	}
	// 从主规则复制：只经家里时分组目标换算成默认出口，带订阅节点时保留分组；不保存
	code, b = e.do("GET", "/api/exports/main-rules?viaInbound="+created.ID, nil)
	var copied struct {
		Rules       []map[string]any
		MatchTarget string
	}
	json.Unmarshal(b, &copied)
	if code != 200 || copied.Rules == nil || copied.MatchTarget == "" {
		t.Errorf("从主规则复制：%d %s", code, b)
	}
	if code, b := e.do("GET", "/api/exports/main-rules?viaInbound="+created.ID+"&withNodes=1", nil); code != 200 || !strings.Contains(string(b), `"matchTarget"`) {
		t.Errorf("带订阅节点时从主规则复制：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/exports/"+link.ID, map[string]any{"viaInbound": "gone"}); code != 422 {
		t.Errorf("改选不存在的入站：%d %s", code, b)
	}

	// 入站还没应用、没有对外地址：预览 422 并说明原因
	if _, err := e.st.RecordApplied(context.Background(), store.Revision{CreatedAt: 1, Snapshot: model.Snapshot{}, Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}
	if code, b := e.do("GET", "/api/exports/"+link.ID+"/preview", nil); code != 422 || !strings.Contains(string(b), "已停用") {
		t.Errorf("入站未应用时预览：%d %s", code, b)
	}
	if _, err := e.st.RecordApplied(context.Background(), store.Revision{CreatedAt: 2, Snapshot: storedSnapshot(t, e.st), Kernel: "mihomo"}); err != nil {
		t.Fatal(err)
	}
	if code, b := e.do("GET", "/api/exports/"+link.ID+"/download", nil); code != 422 || !strings.Contains(string(b), "对外地址") {
		t.Errorf("没有对外地址时下载：%d %s", code, b)
	}
	e.do("PUT", "/api/inbound-settings", map[string]string{"host": "home.example.com"})
	code, b = e.do("GET", "/api/exports/"+link.ID+"/download", nil)
	if code != 200 || !strings.Contains(string(b), "server: home.example.com") || !strings.Contains(string(b), storedInbound(t, e.st, created.ID).Password) {
		t.Errorf("下载经家里的配置：%d %s", code, b)
	}

	// 被导出链接使用的入站不能删除；改回照常导出后可以删
	if code, b := e.do("DELETE", "/api/inbounds/"+created.ID, nil, "If-Match", workingVer(t, e.env)); code != 422 || !strings.Contains(string(b), "导出链接「iPhone」") {
		t.Errorf("删除被导出链接使用的入站：%d %s", code, b)
	}
	if code, b := e.do("PUT", "/api/exports/"+link.ID, map[string]any{"viaInbound": "", "matchTarget": "DIRECT"}); code != 200 {
		t.Fatalf("改回照常导出：%d %s", code, b)
	}
	if code, b := e.do("DELETE", "/api/inbounds/"+created.ID, nil, "If-Match", workingVer(t, e.env)); code != 200 {
		t.Errorf("改回后删除入站：%d %s", code, b)
	}
}
