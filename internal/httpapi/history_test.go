package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func (e *env) restoreSSE(id, version string) (int, []sseEvent) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/revisions/"+id+"/restore", nil)
	req.Header.Set("If-Match", version)
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var evs []sseEvent
	b := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	for _, block := range strings.Split(b.String(), "\n\n") {
		var ev sseEvent
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				ev.name = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				ev.data = v
			}
		}
		if ev.name != "" {
			evs = append(evs, ev)
		}
	}
	return resp.StatusCode, evs
}

func TestHistoryAndRestore(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.applySSE(`{"message":"第一版"}`)
	rules := snap().Rules
	rules[0].Value = "b.com"
	e.putRules("1", rules)
	e.applySSE(`{"message":"第二版"}`)

	_, b := e.do("GET", "/api/revisions", nil)
	var list []struct {
		ID      int64
		Message string
	}
	json.Unmarshal(b, &list)
	if len(list) != 2 || list[0].ID != 2 || list[0].Message != "第二版" {
		t.Fatalf("列表 = %s", b)
	}
	code, b := e.do("GET", "/api/revisions/1", nil)
	if code != 200 || !strings.Contains(string(b), "r1=a.com") || strings.Contains(string(b), "SECRET123456") || !strings.Contains(string(b), `"counts":{"groups":1,"rules":2,"subscriptions":1}`) {
		t.Errorf("详情：%d %s", code, b)
	}
	for _, p := range []string{"/api/revisions/99", "/api/revisions/x", "/api/revisions/2/diff?base=99"} {
		if code, _ := e.do("GET", p, nil); code != 404 {
			t.Errorf("%s：%d", p, code)
		}
	}
	if _, b := e.do("GET", "/api/revisions/2/diff?base=1", nil); !strings.Contains(string(b), `"kind":"modified"`) || !strings.Contains(string(b), `"entity":"rule"`) {
		t.Errorf("差异 = %s", b)
	}
	if _, b := e.do("GET", "/api/revisions/1/diff", nil); !strings.Contains(string(b), `"kind":"added"`) {
		t.Errorf("首个版本与空配置的差异 = %s", b)
	}

	// 回滚：缺少 / 过期的 If-Match
	if code, _ := e.restoreSSE("1", ""); code != 400 {
		t.Errorf("缺少 If-Match：%d", code)
	}
	if code, _ := e.restoreSSE("1", "1"); code != 409 {
		t.Errorf("过期版本：%d", code)
	}
	if code, _ := e.restoreSSE("9", "2"); code != 404 {
		t.Errorf("不存在的版本：%d", code)
	}
	code, evs := e.restoreSSE("1", "2")
	r := lastResult(t, evs)
	if code != 200 || !r.OK || r.Revision == nil || r.Revision.ID != 3 || r.Revision.Message != "回滚到 #1" {
		t.Fatalf("回滚：%d %+v", code, r)
	}
	w, _ := e.st.Working(context.Background())
	if w.Snapshot.Rules[0].Value != "a.com" {
		t.Errorf("回滚后工作副本应回到旧值：%+v", w.Snapshot.Rules[0])
	}

	// 回滚失败：恢复原来的草稿
	rules[0].Value = "draft.com"
	e.putRules("3", rules)
	e.k.applyErr = errors.New("内核返回错误")
	_, evs = e.restoreSSE("2", "4")
	if r := lastResult(t, evs); r.OK {
		t.Fatal("应失败")
	}
	w, _ = e.st.Working(context.Background())
	if w.Snapshot.Rules[0].Value != "draft.com" {
		t.Errorf("回滚失败后应恢复原来的草稿：%+v", w.Snapshot.Rules[0])
	}
}
