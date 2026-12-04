package mihomo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

const geoMissing = "geo 数据库缺失且下载失败：请检查网络，或在 mihomo 原始覆盖中配置 geox-url 换成镜像地址"

// Validator 用 mihomo -t 校验配置文件。报错格式以 mihomo v1.19.34 实测为准。
type Validator struct {
	Bin string
	// DataDir 与运行中的内核相同，校验时共用（并按需下载）geo 数据库。
	DataDir string
	Timeout time.Duration
	// Run 为空时直接执行二进制；单测注入假实现。
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// Validate 返回 nil 表示校验通过；错误尽量定位到条目（ID + 行号）。
func (v Validator) Validate(ctx context.Context, path string, lines []kernel.LineRef) []model.ValidationError {
	timeout := cmp.Or(v.Timeout, 30*time.Second)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run := v.Run
	if run == nil {
		run = runCommand
	}

	out, err := run(ctx, v.Bin, "-t", "-d", v.DataDir, "-f", path)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return []model.ValidationError{{Entity: model.ValidateBase,
			Message: fmt.Sprintf("内核校验超时（%s）：可能正在下载 geo 数据库，请检查网络，或在 mihomo 原始覆盖中配置 geox-url 换成镜像地址", timeout)}}
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return []model.ValidationError{{Entity: model.ValidateBase, Message: "找不到 mihomo 程序：" + v.Bin + "，请检查安装或 MIHOMO_BIN 设置"}}
		}
		return []model.ValidationError{{Entity: model.ValidateBase, Message: "无法运行 mihomo 校验：" + err.Error()}}
	}

	cfg, _ := os.ReadFile(path)
	return parseOutput(string(out), newRefIndex(string(cfg), lines))
}

// refIndex 按实体分组、按行号排序的映射，并从配置文本里读出各条目的名称。
type refIndex struct {
	cfgLines []string
	byEntity map[model.ValidationEntity][]kernel.LineRef
	names    map[kernel.LineRef]string
}

func newRefIndex(cfg string, lines []kernel.LineRef) refIndex {
	idx := refIndex{cfgLines: strings.Split(cfg, "\n"), byEntity: map[model.ValidationEntity][]kernel.LineRef{}, names: map[kernel.LineRef]string{}}
	sorted := slices.Clone(lines)
	slices.SortFunc(sorted, func(a, b kernel.LineRef) int { return a.Line - b.Line })
	for _, ref := range sorted {
		idx.byEntity[ref.Entity] = append(idx.byEntity[ref.Entity], ref)
		if ref.Line < 1 || ref.Line > len(idx.cfgLines) {
			continue
		}
		text := strings.TrimSpace(idx.cfgLines[ref.Line-1])
		switch ref.Entity {
		case model.ValidateGroup:
			idx.names[ref] = scalar(strings.TrimPrefix(text, "- name:"))
		case model.ValidateSubscription, model.ValidateRuleSet:
			idx.names[ref] = scalar(strings.TrimSuffix(text, ":"))
		}
	}
	return idx
}

func scalar(s string) string {
	var v string
	if err := yaml.Unmarshal([]byte(strings.TrimSpace(s)), &v); err != nil {
		return strings.TrimSpace(s)
	}
	return v
}

func (idx refIndex) nth(e model.ValidationEntity, i int) (kernel.LineRef, bool) {
	refs := idx.byEntity[e]
	if i < 0 || i >= len(refs) {
		return kernel.LineRef{}, false
	}
	return refs[i], true
}

func (idx refIndex) byName(e model.ValidationEntity, name string) (kernel.LineRef, bool) {
	for _, ref := range idx.byEntity[e] {
		if idx.names[ref] == name {
			return ref, true
		}
	}
	return kernel.LineRef{}, false
}

// 某一行所在的分组：行号不大于它的最后一个分组。
func (idx refIndex) groupAt(line int) (kernel.LineRef, bool) {
	var found kernel.LineRef
	ok := false
	for _, ref := range idx.byEntity[model.ValidateGroup] {
		if ref.Line <= line {
			found, ok = ref, true
		}
	}
	return found, ok
}

func at(ref kernel.LineRef, msg string) model.ValidationError {
	return model.ValidationError{Entity: ref.Entity, ID: ref.ID, Line: ref.Line, Message: msg}
}

var (
	reLog       = regexp.MustCompile(`level=(?:error|fatal) msg="((?:[^"\\]|\\.)*)"`)
	reRule      = regexp.MustCompile(`^rules\[(\d+)\] \[(.*)\] error: (.*)$`)
	reGroup     = regexp.MustCompile(`^proxy group\[(\d+)\]: (.*?): (.*)$`)
	reLoop      = regexp.MustCompile(`^loop is detected in ProxyGroup, please check following ProxyGroups: \[(.*)\]$`)
	reProvider  = regexp.MustCompile(`^parse proxy provider (.*?) error: (.*)$`)
	reYAML      = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)
	rePanicRe   = regexp.MustCompile("^panic: regexp2: Compile\\(`(.*)`\\): (.*)$")
	reNotFound  = regexp.MustCompile(`^proxy \[(.*)\] not found$`)
	reNoRuleSet = regexp.MustCompile(`^rule set \[(.*)\] not found$`)
)

func parseOutput(out string, idx refIndex) []model.ValidationError {
	var errs []model.ValidationError
	geoAtRule := false
	var geoBase bool
	for _, line := range strings.Split(out, "\n") {
		if m := rePanicRe.FindStringSubmatch(line); m != nil {
			errs = append(errs, panicRegexp(m[1], idx))
			continue
		}
		if strings.HasPrefix(line, "panic: ") {
			errs = append(errs, model.ValidationError{Entity: model.ValidateBase, Message: "内核校验时崩溃：" + strings.TrimPrefix(line, "panic: ")})
			continue
		}
		m := reLog.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		msg, err := strconv.Unquote(`"` + m[1] + `"`)
		if err != nil {
			msg = m[1]
		}
		if strings.HasPrefix(msg, "can't initial ") {
			geoBase = true
			continue
		}
		e := parseMessage(msg, idx)
		if e.Message == geoMissing && e.Entity == model.ValidateRule {
			geoAtRule = true
		}
		errs = append(errs, e)
	}
	// 只有 DNS 等非规则位置用到 geo 数据时，才单独报一条。
	if geoBase && !geoAtRule {
		errs = append(errs, model.ValidationError{Entity: model.ValidateBase, Message: geoMissing})
	}
	if len(errs) == 0 {
		errs = append(errs, model.ValidationError{Entity: model.ValidateBase, Message: "内核校验失败：" + lastLine(out)})
	}
	return dedupe(errs)
}

func parseMessage(msg string, idx refIndex) model.ValidationError {
	if m := reRule.FindStringSubmatch(msg); m != nil {
		i, _ := strconv.Atoi(m[1])
		text := ruleDetail(m[3])
		if text != geoMissing {
			text = fmt.Sprintf("规则「%s」：%s", m[2], text)
		}
		if ref, ok := idx.nth(model.ValidateRule, i); ok {
			return at(ref, text)
		}
		return model.ValidationError{Entity: model.ValidateRule, Message: text}
	}
	if m := reGroup.FindStringSubmatch(msg); m != nil {
		i, _ := strconv.Atoi(m[1])
		detail := m[3]
		if strings.Contains(detail, "`use` or `proxies` missing") {
			detail = "没有任何成员或订阅，请至少添加一个"
		}
		text := fmt.Sprintf("分组「%s」%s", m[2], detail)
		// 序号不一定是分组在配置里的位置（v1.19.34 实测），优先按名称定位。
		if ref, ok := idx.byName(model.ValidateGroup, m[2]); ok {
			return at(ref, text)
		}
		if ref, ok := idx.nth(model.ValidateGroup, i); ok {
			return at(ref, text)
		}
		return model.ValidationError{Entity: model.ValidateGroup, Message: text}
	}
	if m := reLoop.FindStringSubmatch(msg); m != nil {
		ref, name, ok := loopStart(m[1], idx)
		text := "分组之间循环引用（" + m[1] + "）：请调整分组成员，去掉互相引用"
		if ok {
			return at(ref, fmt.Sprintf("分组「%s」与其他分组循环引用（%s）：请调整分组成员", name, m[1]))
		}
		return model.ValidationError{Entity: model.ValidateGroup, Message: text}
	}
	if m := reProvider.FindStringSubmatch(msg); m != nil {
		text := fmt.Sprintf("订阅「%s」：%s", m[1], providerDetail(m[2]))
		if ref, ok := idx.byName(model.ValidateSubscription, m[1]); ok {
			return at(ref, text)
		}
		return model.ValidationError{Entity: model.ValidateSubscription, Message: text}
	}
	if m := reYAML.FindStringSubmatch(msg); m != nil {
		n, _ := strconv.Atoi(m[1])
		return model.ValidationError{Entity: model.ValidateBase, Line: n, Message: fmt.Sprintf("配置文件格式错误（第 %d 行）：%s", n, m[2])}
	}
	if strings.HasPrefix(msg, "DNS ") || strings.Contains(msg, "nameserver") {
		return model.ValidationError{Entity: model.ValidateBase, Message: "DNS 设置有误：" + msg}
	}
	return model.ValidationError{Entity: model.ValidateBase, Message: "内核校验失败：" + msg}
}

func ruleDetail(d string) string {
	switch {
	case strings.Contains(d, "can't download"):
		return geoMissing
	case reNotFound.MatchString(d):
		return "目标分组「" + reNotFound.FindStringSubmatch(d)[1] + "」不存在"
	case reNoRuleSet.MatchString(d):
		return "规则集「" + reNoRuleSet.FindStringSubmatch(d)[1] + "」不存在"
	case strings.Contains(d, "error parsing regexp"):
		return "正则表达式不合法（" + d + "）"
	case strings.HasPrefix(d, "payloadRule error"):
		return "值的格式不正确（" + d + "）"
	}
	return d
}

func providerDetail(d string) string {
	if strings.HasPrefix(d, "invalid filter regex") {
		return "filter 不是合法正则（" + d + "）"
	}
	return d
}

// 循环列表里的名称以空格分隔，名称本身也可能含空格，取能匹配上的最长分组名。
func loopStart(list string, idx refIndex) (kernel.LineRef, string, bool) {
	var best kernel.LineRef
	bestName := ""
	for _, ref := range idx.byEntity[model.ValidateGroup] {
		name := idx.names[ref]
		if (list == name || strings.HasPrefix(list, name+" ")) && len(name) > len(bestName) {
			best, bestName = ref, name
		}
	}
	return best, bestName, bestName != ""
}

// 分组 filter 写了非法正则时 mihomo 直接 panic，按配置里 filter 的值找回分组。
func panicRegexp(pattern string, idx refIndex) model.ValidationError {
	for i, l := range idx.cfgLines {
		t := strings.TrimSpace(l)
		for _, key := range []string{"filter:", "exclude-filter:"} {
			if strings.HasPrefix(t, key) && scalar(strings.TrimPrefix(t, key)) == pattern {
				if ref, ok := idx.groupAt(i + 1); ok {
					return at(ref, fmt.Sprintf("分组「%s」的 %s 不是合法正则：%s", idx.names[ref], strings.TrimSuffix(key, ":"), pattern))
				}
			}
		}
	}
	return model.ValidationError{Entity: model.ValidateGroup, Message: "分组的 filter 不是合法正则：" + pattern}
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func dedupe(errs []model.ValidationError) []model.ValidationError {
	var out []model.ValidationError
	for _, e := range errs {
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}
