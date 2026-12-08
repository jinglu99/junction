package check

import (
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/jinglu99/junction/internal/model"
)

// MihomoManaged 是 mihomo 配置里由管理服务生成的部分，原始覆盖不能写。
var MihomoManaged = []string{"proxies", "proxy-groups", "proxy-providers", "rules", "rule-providers", "listeners"}

// ParseMihomoOverride 把 mihomo 原始覆盖解析成映射节点；空内容返回 nil。
func ParseMihomoOverride(text string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, fmt.Errorf("不是合法的 YAML：%w", err)
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("顶层必须是键值对（映射）")
	}
	return root, nil
}

func rawFindings(s model.Snapshot) []finding {
	var out []finding
	addM := func(code, msg string, line int) {
		out = append(out, finding{key: "raw-mihomo|" + code, err: model.ValidationError{Entity: model.ValidateRawMihomo, Line: line, Message: "mihomo 原始覆盖：" + msg}})
	}
	root, err := ParseMihomoOverride(s.RawOverrides.Mihomo)
	if err != nil {
		addM("parse", err.Error(), 0)
	} else if root != nil {
		for i := 0; i+1 < len(root.Content); i += 2 {
			k := root.Content[i]
			for _, m := range MihomoManaged {
				if k.Value == m {
					from := "订阅 / 分组 / 规则页面"
					if m == "listeners" {
						from = "入站页面"
					}
					addM("managed|"+m, fmt.Sprintf("不能写「%s」，它由管理服务根据%s生成", m, from), k.Line)
				}
			}
		}
	}

	addS := func(code, msg string) {
		out = append(out, finding{key: "raw-singbox|" + code, err: model.ValidationError{Entity: model.ValidateRawSingbox, Message: "sing-box 原始覆盖：" + msg}})
	}
	if text := s.RawOverrides.Singbox; text != "" {
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			addS("parse", "不是合法的 JSON 对象："+err.Error())
		} else {
			if _, ok := obj["outbounds"]; ok {
				addS("managed|outbounds", "不能写「outbounds」，它由管理服务根据订阅 / 分组生成")
			}
			if route, ok := obj["route"].(map[string]any); ok {
				for _, k := range []string{"rules", "rule_set", "final"} {
					if _, ok := route[k]; ok {
						addS("managed|route."+k, fmt.Sprintf("不能写「route.%s」，它由管理服务根据规则 / 规则集页面生成", k))
					}
				}
			}
		}
	}
	return out
}
