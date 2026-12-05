package model

type ValidationEntity string

const (
	ValidateRule         ValidationEntity = "rule"
	ValidateGroup        ValidationEntity = "group"
	ValidateSubscription ValidationEntity = "subscription"
	ValidateRuleSet      ValidationEntity = "ruleset"
	ValidateBase         ValidationEntity = "base"
	ValidateRawMihomo    ValidationEntity = "raw-mihomo"
	ValidateRawSingbox   ValidationEntity = "raw-singbox"
	ValidateInbound      ValidationEntity = "inbound"
)

// ValidationError 定位到具体条目（ID）或配置行号，前端据此标红并跳转。
type ValidationError struct {
	Entity  ValidationEntity `json:"entity"`
	ID      string           `json:"id,omitempty"`
	Message string           `json:"message"`
	Line    int              `json:"line,omitempty"`
}
