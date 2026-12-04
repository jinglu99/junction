package mihomo

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
)

// Adapter 把渲染、mihomo -t 校验和热加载组合成 kernel.Adapter。
type Adapter struct {
	Validator Validator
	Client    *Client
}

var _ kernel.Adapter = (*Adapter)(nil)

func (a *Adapter) Name() kernel.Name { return kernel.Mihomo }

func (a *Adapter) Render(s model.Snapshot, opt kernel.RenderOptions) (kernel.RenderResult, error) {
	return Render(s, opt)
}

func (a *Adapter) Validate(ctx context.Context, path string, lines []kernel.LineRef) []model.ValidationError {
	return a.Validator.Validate(ctx, path, lines)
}

func (a *Adapter) Apply(ctx context.Context, path string) error {
	return a.Client.Reload(ctx, path)
}

func (a *Adapter) SubscriptionCache(id string) string {
	return filepath.Join(a.Validator.DataDir, "providers", "proxy", id+".yaml")
}

func (a *Adapter) RefreshSubscription(ctx context.Context, name string) error {
	if err := a.Client.RefreshProvider(ctx, name); err != nil {
		return fmt.Errorf("内核拉取订阅「%s」失败：%w", name, err)
	}
	return nil
}

func (a *Adapter) Subscriptions(ctx context.Context) (map[string]kernel.SubscriptionInfo, error) {
	return a.Client.Providers(ctx)
}

func (a *Adapter) RefreshRuleSet(ctx context.Context, name string) error {
	if err := a.Client.RefreshRuleProvider(ctx, name); err != nil {
		return fmt.Errorf("内核拉取规则集「%s」失败：%w", name, err)
	}
	return nil
}

func (a *Adapter) RuleSets(ctx context.Context) (map[string]kernel.RuleSetInfo, error) {
	return a.Client.RuleProviders(ctx)
}

func (a *Adapter) RuleSetCache(r model.RuleSet) (string, string) {
	if r.Kind != model.KindRemote || r.Sources.Mihomo == nil {
		return "", ""
	}
	return filepath.Join(a.Validator.DataDir, "providers", "rule", r.ID+"."+ruleExt[r.Sources.Mihomo.Format]), r.Sources.Mihomo.URL
}

var _ kernel.TrafficSource = (*Adapter)(nil)

func (a *Adapter) ConnectionTraffic(ctx context.Context) ([]kernel.ConnTraffic, error) {
	conns, err := a.Client.Connections(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]kernel.ConnTraffic, len(conns))
	for i, c := range conns {
		out[i] = kernel.ConnTraffic{ID: c.ID, Chains: c.Chains, Upload: c.Upload, Download: c.Download}
	}
	return out, nil
}
