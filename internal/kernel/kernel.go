// Package kernel 定义内核适配器共用的类型；业务代码只面向这里，不写死某个内核的格式。
package kernel

import (
	"context"

	"github.com/jinglu99/junction/internal/model"
)

type Name string

const (
	Mihomo  Name = "mihomo"
	Singbox Name = "singbox"
)

// LineRef 把配置文件的行号映射回条目，内核校验报错时据此定位。
type LineRef struct {
	Line   int
	Entity model.ValidationEntity
	ID     string
}

type RenderOptions struct {
	Mask       bool   // 打码订阅地址和 secret（预览 / 历史）
	Controller string // 内核 API 监听地址 host:port
	Secret     string
	ManagerUID int // 管理服务自身 uid，自动加入 TUN 的 exclude-uid
}

type RenderResult struct {
	Config []byte
	Lines  []LineRef
}

// Adapter 是业务代码看到的内核：渲染、校验、应用。其余能力随用到的迭代加入。
type Adapter interface {
	Name() Name
	Render(s model.Snapshot, opt RenderOptions) (RenderResult, error)
	// Validate 返回 nil 表示通过。
	Validate(ctx context.Context, path string, lines []LineRef) []model.ValidationError
	// Apply 让运行中的内核加载 path 处的配置。
	Apply(ctx context.Context, path string) error
}
