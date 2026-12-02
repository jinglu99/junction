package apply

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/jinglu99/junction/internal/atomicfile"
	"github.com/jinglu99/junction/internal/model"
)

// fetchRuleSets 在热加载前把远程规则集下载进内核的缓存：内核没有缓存时会在热加载里同步下载，
// 网络不通就拖住整次应用。只下载没有缓存、或地址相对已应用版本变了的；全部下载成功才写入。
// 下载失败返回定位到规则集的错误（errs），运行中的配置不受影响。
func (a *Applier) fetchRuleSets(ctx context.Context, snap, prev model.Snapshot, hasPrev bool) (cacheBackup, []model.ValidationError, error) {
	if a.Download == nil {
		return nil, nil, nil
	}
	prevURL := map[string]string{}
	for _, r := range prev.RuleSets {
		if _, u := a.Kernel.RuleSetCache(r); u != "" {
			prevURL[r.ID] = u
		}
	}
	// 经分组拉取时请求发给正在运行的内核的代理端口（与订阅预检一致，按当前规则分流）
	port := snap.BaseSettings.MixedPort
	if hasPrev {
		port = prev.BaseSettings.MixedPort
	}
	proxyAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	type job struct {
		r         model.RuleSet
		path, url string
		body      []byte
		err       error
	}
	var jobs []*job
	for _, r := range snap.RuleSets {
		path, u := a.Kernel.RuleSetCache(r)
		if path == "" {
			continue
		}
		_, err := os.Stat(path)
		if err == nil && (prevURL[r.ID] == "" || prevURL[r.ID] == u) {
			continue
		}
		jobs = append(jobs, &job{r: r, path: path, url: u})
	}

	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			via := ""
			if j.r.ViaGroup != "" {
				via = proxyAddr
			}
			j.body, j.err = a.Download(ctx, j.url, via)
		}()
	}
	wg.Wait()

	var errs []model.ValidationError
	for _, j := range jobs {
		if j.err != nil {
			hint := ""
			if j.r.ViaGroup == "" {
				hint = "；直连不通时请在规则集里设置「经分组拉取」，或换用能访问的地址"
			}
			errs = append(errs, model.ValidationError{Entity: model.ValidateRuleSet, ID: j.r.ID,
				Message: fmt.Sprintf("规则集「%s」下载失败：%s%s", j.r.Name, j.err.Error(), hint)})
		}
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}

	var backup cacheBackup
	for _, j := range jobs {
		old, err := os.ReadFile(j.path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			backup.restore()
			return nil, nil, fmt.Errorf("读取规则集缓存 %s：%w", j.path, err)
		}
		if err := os.MkdirAll(filepath.Dir(j.path), 0o700); err != nil {
			backup.restore()
			return nil, nil, fmt.Errorf("创建规则集缓存目录：%w", err)
		}
		if err := atomicfile.WriteFile(j.path, j.body, 0o600); err != nil {
			backup.restore()
			return nil, nil, fmt.Errorf("写入规则集「%s」的缓存：%w", j.r.Name, err)
		}
		backup = append(backup, struct {
			path string
			old  []byte
		}{j.path, old})
	}
	return backup, nil, nil
}
