package inline

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jinglu99/junction/internal/model"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name     string
		behavior model.RuleSetBehavior
		entries  []string
		want     []string // 每个问题的 “行号|关键词”
	}{
		{"domain 合法", model.BehaviorDomain, []string{"# 注释", "", "example.com", "+.example.com", "a_b.example"}, nil},
		{"domain 非法", model.BehaviorDomain, []string{"ok.com", "bad domain", "+.", "-x.com"}, []string{"2|不是合法的域名", "3|不是合法的域名", "4|不是合法的域名"}},
		{"ipcidr", model.BehaviorIPCIDR, []string{"10.0.0.0/8", "1.2.3.4", "2001:db8::/32", "::1", "300.1.1.1", "1.2.3.0/40"}, []string{"5|不是合法的 IP", "6|不是合法的网段"}},
		{"classical 合法", model.BehaviorClassical, []string{"DOMAIN-SUFFIX,a.com", "IP-CIDR,1.2.3.0/24,no-resolve", "DST-PORT,6881-6889", "DST-PORT,443", "PROCESS-NAME,Telegram", "DOMAIN-REGEX,(?i)^ads\\.", "SRC-IP-CIDR, 192.168.1.2 "}, nil},
		{"classical 非法", model.BehaviorClassical, []string{"GEOIP,CN", "DOMAIN,", "IP-CIDR,x", "DST-PORT,99999", "DST-PORT,9-1", "DOMAIN-REGEX,[a", "DOMAIN,a.com,foo", "DOMAIN,a.com,no-resolve,x"},
			[]string{"1|不支持的类型「GEOIP」", "2|缺少值", "3|不是合法的 IP", "4|端口", "5|端口", "6|不是合法的正则", "7|未知选项「foo」", "8|未知选项"}},
		{"没有有效条目", model.BehaviorDomain, []string{"# 只有注释", " "}, []string{"0|至少需要一条"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Validate(tt.behavior, tt.entries)
			if len(got) != len(tt.want) {
				t.Fatalf("问题 = %+v", got)
			}
			for i, w := range tt.want {
				ln, kw, _ := strings.Cut(w, "|")
				if strconv.Itoa(got[i].Line) != ln || !strings.Contains(got[i].Message, kw) {
					t.Errorf("第 %d 个问题 = %+v，期望 %s", i, got[i], w)
				}
				if got[i].Line > 0 && !strings.HasPrefix(got[i].Message, "第 "+ln+" 行：") {
					t.Errorf("消息应带行号：%q", got[i].Message)
				}
			}
		})
	}
}

func TestCountAndPayload(t *testing.T) {
	e := []string{"# x", "1.2.3.4", "", "  10.0.0.0/8  ", "::1"}
	if Count(e) != 3 {
		t.Errorf("Count = %d", Count(e))
	}
	if got := MihomoPayload(model.BehaviorIPCIDR, e); !reflect.DeepEqual(got, []string{"1.2.3.4/32", "10.0.0.0/8", "::1/128"}) {
		t.Errorf("ipcidr payload = %v", got)
	}
	if got := MihomoPayload(model.BehaviorDomain, []string{"+.a.com", "#c"}); !reflect.DeepEqual(got, []string{"+.a.com"}) {
		t.Errorf("domain payload = %v", got)
	}
}
