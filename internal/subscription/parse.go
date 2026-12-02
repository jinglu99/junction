// Package subscription 做订阅预检：按内核的方式拉取并解析订阅，统计节点。
package subscription

import (
	"fmt"
	"strings"

	"github.com/dlclark/regexp2"
	"github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/common/convert"
	"gopkg.in/yaml.v3"
)

type Node struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type Parsed struct {
	Nodes    []Node // 订阅里的全部节点
	Filtered []Node // 应用订阅 filter 后的节点（内核实际使用的）
}

// Protocols 按协议统计应用 filter 后的节点数。
func (p Parsed) Protocols() map[string]int {
	m := map[string]int{}
	for _, n := range p.Filtered {
		m[n.Type]++
	}
	return m
}

// Proxies 按内核的方式把订阅内容解成节点配置：先按 Clash YAML，再按 base64 / 分享链接。
func Proxies(content []byte) ([]map[string]any, error) {
	var schema struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(content, &schema); err != nil || schema.Proxies == nil {
		proxies, err1 := convert.ConvertsV2Ray(content)
		if err1 != nil || len(proxies) == 0 {
			return nil, fmt.Errorf("无法解析：既不是 Clash 配置（缺少 proxies），也不是 base64 或分享链接")
		}
		return proxies, nil
	}
	return schema.Proxies, nil
}

// Parse 与 mihomo v1.19.34 的 proxy-provider 解析一致：先按 Clash YAML，失败再按 base64 / 分享链接；
// filter 用反引号分隔多条正则，节点名命中任一条即保留；任何一个节点无法解析，内核就会拒绝整份订阅。
func Parse(content []byte, filter string) (Parsed, error) {
	proxies, err := Proxies(content)
	if err != nil {
		return Parsed{}, err
	}
	schema := struct{ Proxies []map[string]any }{proxies}

	var regs []*regexp2.Regexp
	for _, f := range strings.Split(filter, "`") {
		r, err := regexp2.Compile(f, regexp2.None)
		if err != nil {
			return Parsed{}, fmt.Errorf("filter 不是合法的正则：%w", err)
		}
		regs = append(regs, r)
	}

	var p Parsed
	for _, m := range schema.Proxies {
		if name, _ := m["name"].(string); name != "" {
			t, _ := m["type"].(string)
			p.Nodes = append(p.Nodes, Node{Name: name, Type: strings.ToLower(t)})
		}
	}
	seen := map[string]bool{}
	for _, r := range regs {
		for i, m := range schema.Proxies {
			name, _ := m["name"].(string)
			if name == "" || seen[name] {
				continue
			}
			if filter != "" {
				if ok, _ := r.MatchString(name); !ok {
					continue
				}
			}
			proxy, err := adapter.ParseProxy(m)
			if err != nil {
				return Parsed{}, fmt.Errorf("第 %d 个节点「%s」无法解析（内核会拒绝整份订阅）：%v", i+1, name, err)
			}
			seen[name] = true
			p.Filtered = append(p.Filtered, Node{Name: name, Type: strings.ToLower(proxy.Type().String())})
		}
	}
	return p, nil
}
