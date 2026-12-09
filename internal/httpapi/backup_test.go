package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

// backupEnv 准备一个已登录、订阅地址指向本机假服务器的环境（导入时要重新拉取内核缓存里没有的订阅）。
func backupEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	sub := subServer(t)
	w, _ := e.st.Working(context.Background())
	s := w.Snapshot
	s.Subscriptions[0].URL = sub.URL
	if _, err := e.st.SaveWorking(context.Background(), s, w.Version); err != nil {
		t.Fatal(err)
	}
	e.login()
	if code, _, evs := e.applySSE(""); code != 200 || !lastResult(t, evs).OK {
		t.Fatalf("首次应用：%d %v", code, evs)
	}
	return e
}

func (e *env) download(t *testing.T) []byte {
	t.Helper()
	resp, err := e.c.Get(e.srv.URL + "/api/backup")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("下载备份：%d", resp.StatusCode)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="junction-backup-`) || !strings.HasSuffix(cd, `.db"`) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	b := new(bytes.Buffer)
	b.ReadFrom(resp.Body)
	if n := resp.Header.Get("Content-Length"); n != strconv.Itoa(b.Len()) {
		t.Errorf("Content-Length = %q，实际 %d", n, b.Len())
	}
	return b.Bytes()
}

// upload 以 multipart 上传备份文件。响应是事件流时返回它的状态码和事件；否则把响应体当作一条名为 body 的事件返回。
func (e *env) upload(t *testing.T, data []byte) (int, []sseEvent) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	f, _ := mw.CreateFormFile("file", "junction-backup.db")
	f.Write(data)
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/backup/restore", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		b := new(bytes.Buffer)
		b.ReadFrom(resp.Body)
		return resp.StatusCode, []sseEvent{{name: "body", data: b.String()}}
	}
	_, evs := readSSE(resp.Body)
	return resp.StatusCode, evs
}

// stepsOf 返回事件流里出现过的步骤（只数“开始”，不数“完成”）。
func stepsOf(evs []sseEvent) []string {
	var out []string
	for _, e := range evs {
		if e.name != "step" {
			continue
		}
		var x struct {
			Step string
			Done bool
		}
		json.Unmarshal([]byte(e.data), &x)
		if !x.Done {
			out = append(out, x.Step)
		}
	}
	return out
}

// writeBackup 把一份数据写成备份文件的内容。
func writeBackup(t *testing.T, b store.Backup) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "backup.db")
	st, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Replace(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	st.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (e *env) config(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.k.cacheDir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// withExtraRule 在 MATCH 之前多加一条规则（之后要应用，制造出“备份之后又改过配置”）。
func withExtraRule(s model.Snapshot) []model.Rule {
	rules := append([]model.Rule{}, s.Rules[:len(s.Rules)-1]...)
	rules = append(rules, model.Rule{ID: "r9", Type: model.RuleDomain, Value: "later.com", Target: "DIRECT", Enabled: true}, s.Rules[len(s.Rules)-1])
	for i := range rules {
		rules[i].Order = i + 1
	}
	return rules
}

func TestBackupExport(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	if code, _ := e.do("GET", "/api/backup", nil); code != 401 {
		t.Fatalf("未登录：%d，期望 401", code)
	}
	if code, _ := e.do("POST", "/api/backup/restore", nil); code != 401 {
		t.Fatalf("未登录导入：%d，期望 401", code)
	}
	e.login()
	e.st.SetSetting(ctx, store.KernelSecretKey, "kernel-secret")

	data := e.download(t)
	if bytes.Contains(data, []byte("kernel-secret")) {
		t.Error("备份里带了内核 secret")
	}

	// 备份能读出来，内容与数据库一致（减去本机的密码和内核 secret）
	path := filepath.Join(t.TempDir(), "download.db")
	os.WriteFile(path, data, 0o600)
	got, err := store.ReadBackup(ctx, path)
	if err != nil {
		t.Fatalf("读备份：%v", err)
	}
	want, _ := e.st.Dump(ctx)
	want.Settings = map[string]string{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("备份内容 = %+v\n期望 %+v", got, want)
	}
}

func TestBackupRestore(t *testing.T) {
	ctx := context.Background()
	e := backupEnv(t)
	before, _ := e.st.Dump(ctx)
	backup := e.download(t)

	// 备份之后又改过配置并应用：版本 #2
	if code, b := e.putRules("2", withExtraRule(before.Working.Snapshot)); code != 200 {
		t.Fatalf("保存：%d %s", code, b)
	}
	if code, _, evs := e.applySSE(""); code != 200 || lastResult(t, evs).Revision.ID != 2 {
		t.Fatalf("第二次应用：%d", code)
	}

	code, evs := e.upload(t, backup)
	res := lastResult(t, evs)
	if code != 200 || !res.OK || res.Revision == nil || res.Revision.ID != 1 {
		t.Fatalf("导入：status = %d，result = %+v", code, res)
	}
	// 步骤同应用，但没有“记录版本”
	if want := []string{"render", "validate", "write-cache", "write", "reload"}; !reflect.DeepEqual(stepsOf(evs), want) {
		t.Errorf("步骤 = %v，期望 %v", stepsOf(evs), want)
	}

	// 配置草稿、历史、状态都回到备份时的样子；工作副本的版本号往前走，别的页面里拿着旧版本号的保存会冲突
	after, err := e.st.Dump(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := before
	want.Working.Version = before.Working.Version + 2
	if !reflect.DeepEqual(after, want) {
		t.Errorf("导入后 = %+v\n期望 %+v", after, want)
	}
	if st, _ := e.st.State(ctx); st.AppliedRevisionID != 1 {
		t.Errorf("已应用版本 = %d，期望 1", st.AppliedRevisionID)
	}
	// 登录密码是本机的，导入后照常可用
	if hash, _ := e.st.Setting(ctx, store.PasswordKey); bcrypt.CompareHashAndPassword([]byte(hash), []byte("secret-pw")) != nil {
		t.Error("导入后原密码不能用了")
	}
}

func TestBackupRestoreLoadsBackupConfig(t *testing.T) {
	ctx := context.Background()
	e := backupEnv(t)
	before, _ := e.st.Dump(ctx)
	backup := e.download(t)
	// 备份之后又改过配置并应用，并且删掉订阅缓存（相当于换了一台机器）
	if code, b := e.putRules("2", withExtraRule(before.Working.Snapshot)); code != 200 {
		t.Fatalf("保存：%d %s", code, b)
	}
	if code, _, _ := e.applySSE(""); code != 200 {
		t.Fatalf("第二次应用：%d", code)
	}
	cache := e.k.SubscriptionCache("s1")
	os.Remove(cache)

	if code, evs := e.upload(t, backup); code != 200 || !lastResult(t, evs).OK {
		t.Fatalf("导入：status = %d，result = %+v", code, lastResult(t, evs))
	}
	// 内核切到了备份里已应用的版本：配置文件是它渲染出来的，加载过一次
	rendered, _ := e.k.Render(before.Revisions[0].Snapshot, kernel.RenderOptions{})
	if disk := e.config(t); disk != string(rendered.Config) {
		t.Errorf("配置文件 = %q，期望 %q", disk, rendered.Config)
	}
	// 导入前拉好的订阅内容在缓存里，内核不用在热加载时联网
	if b, err := os.ReadFile(cache); err != nil || string(b) != subYAML {
		t.Errorf("订阅缓存 = %q（%v）", b, err)
	}
	// 内核加载的顺序：a.com → later.com → 回到备份里的 a.com
	applied, _, _, _ := e.api.appliedSnapshot(ctx)
	last := e.k.loaded[len(e.k.loaded)-1]
	if want, _ := e.k.Render(applied, kernel.RenderOptions{}); last != string(want.Config) {
		t.Errorf("内核最后加载的是 %q，期望 %q", last, want.Config)
	}
}

func TestBackupRestoreChecksBeforeChangingAnything(t *testing.T) {
	ctx := context.Background()
	e := backupEnv(t)
	before, _ := e.st.Dump(ctx)
	backup := e.download(t)
	cfg := e.config(t)

	// 没有应用过的备份：没有内核可以用的版本
	fresh := filepath.Join(t.TempDir(), "fresh.db")
	st, _ := store.Open(ctx, fresh)
	st.SaveWorking(ctx, snap(), 0)
	st.Close()
	freshData, _ := os.ReadFile(fresh)
	// 来自更新版本的备份
	newer := filepath.Join(t.TempDir(), "newer.db")
	os.WriteFile(newer, backup, 0o600)
	db, _ := sql.Open("sqlite", newer)
	db.Exec("PRAGMA user_version = 99")
	db.Close()
	newerData, _ := os.ReadFile(newer)
	// 订阅地址拉不到的备份
	unreachable, _ := e.st.Dump(ctx)
	unreachable.Revisions[0].Snapshot.Subscriptions[0].URL += "/404"

	for _, c := range []struct {
		what    string
		data    []byte
		prepare func()
		code    string
		message string
		located model.ValidationError
	}{
		{"不是备份", []byte("这不是数据库"), nil, "not_backup", "不是 Junction 的备份文件", model.ValidationError{}},
		{"来自更新版本", newerData, nil, "not_backup", "备份来自更新版本的 Junction", model.ValidationError{}},
		{"没有应用过", freshData, nil, "not_backup", "从来没有应用过", model.ValidationError{}},
		{"备份里的配置在当前内核上校验不通过", backup, func() {
			e.k.validateErr = []model.ValidationError{{Entity: model.ValidateRule, ID: "r1", Message: "当前内核不支持这条规则"}}
		}, "invalid", "校验不通过，没有导入", model.ValidationError{Entity: model.ValidateRule, ID: "r1", Message: "当前内核不支持这条规则"}},
		{"订阅拉不到", writeBackup(t, unreachable), nil, "invalid", "订阅拉取失败，没有导入：订阅「机场」", model.ValidationError{Entity: model.ValidateSubscription, ID: "s1"}},
	} {
		if c.prepare != nil {
			c.prepare()
		}
		code, evs := e.upload(t, c.data)
		ae := errCode(t, []byte(evs[0].data))
		if code != 422 || ae.Code != c.code || !strings.Contains(ae.Message, c.message) {
			t.Errorf("%s：status = %d，错误 = %+v", c.what, code, ae)
		}
		if c.located.ID != "" && (len(ae.Errors) != 1 || ae.Errors[0].Entity != c.located.Entity || ae.Errors[0].ID != c.located.ID || (c.located.Message != "" && ae.Errors[0].Message != c.located.Message)) {
			t.Errorf("%s：定位 = %+v", c.what, ae.Errors)
		}
		if c.what == "订阅拉不到" && len(ae.Errors) == 1 && !strings.Contains(ae.Errors[0].Message, "404") {
			t.Errorf("%s：原因 = %q，期望提到 HTTP 404", c.what, ae.Errors[0].Message)
		}
		// 检查不通过时什么都不改
		if after, _ := e.st.Dump(ctx); !reflect.DeepEqual(after, before) {
			t.Errorf("%s：数据被改动了", c.what)
		}
		if e.config(t) != cfg || len(e.k.loaded) != 1 {
			t.Errorf("%s：内核的配置被改动了：%q，加载 %d 次", c.what, e.config(t), len(e.k.loaded))
		}
		e.k.validateErr = nil
	}
	// 上传的不是 multipart 表单：400
	if code, _ := e.do("POST", "/api/backup/restore", map[string]string{"file": "x"}); code != 400 {
		t.Errorf("非 multipart 上传：%d，期望 400", code)
	}
}

func TestBackupRestoreRollsBackWhenLoadFails(t *testing.T) {
	ctx := context.Background()
	e := backupEnv(t)
	before, _ := e.st.Dump(ctx)
	backup := e.download(t)
	// 备份之后又改过配置并应用
	if code, b := e.putRules("2", withExtraRule(before.Working.Snapshot)); code != 200 {
		t.Fatalf("保存：%d %s", code, b)
	}
	if code, _, _ := e.applySSE(""); code != 200 {
		t.Fatalf("第二次应用：%d", code)
	}
	changed, _ := e.st.Dump(ctx)
	cfg := e.config(t)

	e.k.applyErr = errors.New("热加载失败")
	code, evs := e.upload(t, backup)
	res := lastResult(t, evs)
	if code != 200 || res.OK || !strings.Contains(res.Errors[0].Message, "已恢复上一版配置") {
		t.Fatalf("status = %d，result = %+v", code, res)
	}
	// 数据库原样恢复（连工作副本的版本号都不变），内核还在跑导入前的配置
	if after, err := e.st.Dump(ctx); err != nil || !reflect.DeepEqual(after, changed) {
		t.Errorf("导入失败后数据没有恢复：%v", err)
	}
	if e.config(t) != cfg {
		t.Errorf("配置文件 = %q，期望 %q", e.config(t), cfg)
	}
	if _, err := os.Stat(e.k.SubscriptionCache("s1")); !os.IsNotExist(err) {
		t.Errorf("留下了为导入准备的订阅缓存（%v）", err)
	}
	if hash, _ := e.st.Setting(ctx, store.PasswordKey); bcrypt.CompareHashAndPassword([]byte(hash), []byte("secret-pw")) != nil {
		t.Error("导入失败后原密码不能用了")
	}
}

func TestBackupRestoreBusy(t *testing.T) {
	ctx := context.Background()
	e := backupEnv(t)
	before, _ := e.st.Dump(ctx)
	backup := e.download(t)
	if code, b := e.putRules("2", withExtraRule(before.Working.Snapshot)); code != 200 {
		t.Fatalf("保存：%d %s", code, b)
	}

	// 一次应用正卡在热加载上
	e.k.entered, e.k.block = make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/apply", nil)
		u, _ := url.Parse(e.srv.URL)
		for _, c := range e.c.Jar.Cookies(u) {
			req.AddCookie(c)
		}
		if resp, err := e.c.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-e.k.entered
	code, evs := e.upload(t, backup)
	close(e.k.block)
	<-done
	if ae := errCode(t, []byte(evs[0].data)); code != 423 || ae.Code != "locked" {
		t.Errorf("正在应用时导入：status = %d，错误 = %+v", code, ae)
	}
}

func TestFetchForLoadSkipsManual(t *testing.T) {
	e := subEnv(t)
	s := snap()
	s.Subscriptions = []model.Subscription{{ID: "m1", Name: "自建", Kind: model.SubManual, Content: manualContent, Enabled: true}}
	out, written, apiErr := e.api.fetchForLoad(context.Background(), s, model.Snapshot{}, false)
	if apiErr != nil || len(out) != 0 || len(written) != 0 {
		t.Errorf("手动订阅不应拉取：%v %v %+v", out, written, apiErr)
	}
}
