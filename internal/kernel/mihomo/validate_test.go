package mihomo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

// 校验用的快照：两个分组、一个订阅、三条启用规则（中间夹一条停用的）。
func validateSnapshot() model.Snapshot {
	return model.Snapshot{
		Subscriptions: []model.Subscription{{ID: "sub", Name: "机场 A", URL: "http://127.0.0.1:1/s", Interval: 3600, Enabled: true}},
		Groups: []model.Group{
			{ID: "ga", Name: "A 组", Type: model.GroupSelect, Members: []string{"gb"}, Order: 0},
			{ID: "gb", Name: "B", Type: model.GroupSelect, Members: []string{"ga"}, Filter: "(abc", Order: 1},
		},
		Rules: []model.Rule{
			{ID: "r1", Order: 0, Type: model.RuleIPCIDR, Value: "999.0.0.0/8", Target: "DIRECT", Enabled: true},
			{ID: "r-off", Order: 1, Type: model.RuleDomain, Value: "x.com", Target: "DIRECT"},
			{ID: "r2", Order: 2, Type: model.RuleGeoIP, Value: "CN", Target: "ga", Enabled: true},
			{ID: "r3", Order: 3, Type: model.RuleMatch, Target: "gb", Enabled: true},
		},
		BaseSettings: model.BaseSettings{MixedPort: 7890, LogLevel: "info"},
	}
}

type fixture struct {
	path  string
	lines []kernel.LineRef
	line  map[string]int // 条目 ID → 行号
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	r := render(t, validateSnapshot(), opts)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, r.Config, 0o600); err != nil {
		t.Fatal(err)
	}
	f := fixture{path: path, lines: r.Lines, line: map[string]int{}}
	for _, ref := range r.Lines {
		f.line[ref.ID] = ref.Line
	}
	return f
}

func fakeRun(out string, err error) func(context.Context, string, ...string) ([]byte, error) {
	return func(context.Context, string, ...string) ([]byte, error) { return []byte(out), err }
}

func logLine(msg string) string {
	return `time="2026-12-02T20:52:24+08:00" level=error msg="` + strings.ReplaceAll(msg, `"`, `\"`) + `"`
}

func TestValidateParse(t *testing.T) {
	f := newFixture(t)
	exit := &exec.ExitError{}
	rule := func(id, msg string) model.ValidationError {
		return model.ValidationError{Entity: model.ValidateRule, ID: id, Line: f.line[id], Message: msg}
	}
	group := func(id, msg string) model.ValidationError {
		return model.ValidationError{Entity: model.ValidateGroup, ID: id, Line: f.line[id], Message: msg}
	}
	geoOut := logLine(`can't initial GeoIP: can't download MMDB: Get "http://127.0.0.1:1/country.mmdb": connection refused`)
	tests := []struct {
		name string
		out  string
		want []model.ValidationError
	}{
		{"规则值不合法（序号跳过停用规则）", logLine("rules[0] [IP-CIDR,999.0.0.0/8,DIRECT] error: payloadRule error"),
			[]model.ValidationError{rule("r1", "规则「IP-CIDR,999.0.0.0/8,DIRECT」：值的格式不正确（payloadRule error）")}},
		{"目标分组不存在", logLine("rules[1] [GEOIP,CN,代理] error: proxy [代理] not found"),
			[]model.ValidationError{rule("r2", "规则「GEOIP,CN,代理」：目标分组「代理」不存在")}},
		{"规则集不存在", logLine("rules[2] [RULE-SET,nope,DIRECT] error: rule set [nope] not found"),
			[]model.ValidationError{rule("r3", "规则「RULE-SET,nope,DIRECT」：规则集「nope」不存在")}},
		{"正则", logLine("rules[0] [DOMAIN-REGEX,(abc,DIRECT] error: error parsing regexp: missing closing ) in `(abc`"),
			[]model.ValidationError{rule("r1", "规则「DOMAIN-REGEX,(abc,DIRECT」：正则表达式不合法（error parsing regexp: missing closing ) in `(abc`）")}},
		{"其他规则错误原样附上", logLine("rules[0] [DST-PORT,abc,DIRECT] error: something new"),
			[]model.ValidationError{rule("r1", "规则「DST-PORT,abc,DIRECT」：something new")}},
		{"规则序号越界", logLine("rules[9] [X] error: proxy [Y] not found"),
			[]model.ValidationError{{Entity: model.ValidateRule, Message: "规则「X」：目标分组「Y」不存在"}}},
		{"geo 下载失败定位到规则，不重复报", geoOut + "\n" + logLine(`rules[1] [GEOIP,CN,A 组] error: can't download MMDB: Get "http://127.0.0.1:1/country.mmdb": connection refused`),
			[]model.ValidationError{rule("r2", geoMissing)}},
		{"geo 下载失败但没有规则报错", geoOut,
			[]model.ValidationError{{Entity: model.ValidateBase, Message: geoMissing}}},
		{"分组没有成员", logLine("proxy group[1]: B: `use` or `proxies` missing"),
			[]model.ValidationError{group("gb", "分组「B」没有任何成员或订阅，请至少添加一个")}},
		{"分组其他错误", logLine("proxy group[0]: A 组: unsupported type"),
			[]model.ValidationError{group("ga", "分组「A 组」unsupported type")}},
		{"分组序号与位置不一致时按名称定位", logLine("proxy group[0]: B: `use` or `proxies` missing"),
			[]model.ValidationError{group("gb", "分组「B」没有任何成员或订阅，请至少添加一个")}},
		{"分组名称找不到时按序号", logLine("proxy group[1]: 已改名: bad"),
			[]model.ValidationError{group("gb", "分组「已改名」bad")}},
		{"分组序号越界", logLine("proxy group[5]: Z: bad"),
			[]model.ValidationError{{Entity: model.ValidateGroup, Message: "分组「Z」bad"}}},
		{"循环引用（名称含空格）", logLine("loop is detected in ProxyGroup, please check following ProxyGroups: [A 组 B]"),
			[]model.ValidationError{group("ga", "分组「A 组」与其他分组循环引用（A 组 B）：请调整分组成员")}},
		{"循环引用找不到分组", logLine("loop is detected in ProxyGroup, please check following ProxyGroups: [X Y]"),
			[]model.ValidationError{{Entity: model.ValidateGroup, Message: "分组之间循环引用（X Y）：请调整分组成员，去掉互相引用"}}},
		{"订阅", logLine("parse proxy provider 机场 A error: invalid filter regex: error parsing regexp: missing closing )"),
			[]model.ValidationError{{Entity: model.ValidateSubscription, ID: "sub", Line: f.line["sub"], Message: "订阅「机场 A」：filter 不是合法正则（invalid filter regex: error parsing regexp: missing closing )）"}}},
		{"订阅找不到", logLine("parse proxy provider 别的 error: boom"),
			[]model.ValidationError{{Entity: model.ValidateSubscription, Message: "订阅「别的」：boom"}}},
		{"分组 filter 导致 panic", "panic: regexp2: Compile(`(abc`): error parsing regexp: missing closing ) in `(abc`\n\ngoroutine 1 [running]:\n",
			[]model.ValidationError{group("gb", "分组「B」的 filter 不是合法正则：(abc")}},
		{"panic 找不到分组", "panic: regexp2: Compile(`zzz(`): error parsing regexp\n",
			[]model.ValidationError{{Entity: model.ValidateGroup, Message: "分组的 filter 不是合法正则：zzz("}}},
		{"其他 panic", "panic: runtime error: index out of range\n",
			[]model.ValidationError{{Entity: model.ValidateBase, Message: "内核校验时崩溃：runtime error: index out of range"}}},
		{"YAML 格式", logLine("yaml: line 6: did not find expected key"),
			[]model.ValidationError{{Entity: model.ValidateBase, Line: 6, Message: "配置文件格式错误（第 6 行）：did not find expected key"}}},
		{"DNS", logLine("DNS NameServer[0] unsupport scheme: bad"),
			[]model.ValidationError{{Entity: model.ValidateBase, Message: "DNS 设置有误：DNS NameServer[0] unsupport scheme: bad"}}},
		{"无法识别的报错", logLine("something else"),
			[]model.ValidationError{{Entity: model.ValidateBase, Message: "内核校验失败：something else"}}},
		{"没有 error 日志时取最后一行", "level=info msg=x",
			[]model.ValidationError{{Entity: model.ValidateBase, Message: "内核校验失败：configuration file x test failed"}}},
		{"重复的错误只报一次", logLine("proxy group[1]: B: `use` or `proxies` missing") + "\n" + logLine("proxy group[1]: B: `use` or `proxies` missing"),
			[]model.ValidationError{group("gb", "分组「B」没有任何成员或订阅，请至少添加一个")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := Validator{Bin: "mihomo", DataDir: "/data", Run: fakeRun(tt.out+"\nconfiguration file x test failed\n", exit)}
			got := v.Validate(context.Background(), f.path, f.lines)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Validate() =\n%+v\n期望\n%+v", got, tt.want)
			}
		})
	}
}

func TestValidateCommand(t *testing.T) {
	f := newFixture(t)
	var gotArgs []string
	v := Validator{Bin: "/opt/mihomo", DataDir: "/data/mihomo", Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		gotArgs = append([]string{name}, args...)
		return []byte("test is successful"), nil
	}}
	if errs := v.Validate(context.Background(), f.path, f.lines); errs != nil {
		t.Errorf("校验通过时应返回 nil，实际 %+v", errs)
	}
	want := []string{"/opt/mihomo", "-t", "-d", "/data/mihomo", "-f", f.path}
	if !reflect.DeepEqual(gotArgs, want) {
		t.Errorf("命令 = %v，期望 %v", gotArgs, want)
	}
}

func TestValidateFailures(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name string
		v    Validator
		want string
	}{
		{"超时", Validator{Timeout: 20 * time.Millisecond, Run: func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}, "内核校验超时（20ms）"},
		{"找不到程序", Validator{Bin: filepath.Join(t.TempDir(), "missing-mihomo")}, "找不到 mihomo 程序"},
		{"其他运行错误", Validator{Run: fakeRun("", errors.New("permission denied"))}, "无法运行 mihomo 校验：permission denied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := tt.v.Validate(context.Background(), f.path, f.lines)
			if len(errs) != 1 || !strings.Contains(errs[0].Message, tt.want) || errs[0].Entity != model.ValidateBase {
				t.Errorf("Validate() = %+v，期望一条包含 %q 的通用错误", errs, tt.want)
			}
		})
	}
}
