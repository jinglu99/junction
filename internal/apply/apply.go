// Package apply 把工作副本应用到内核：渲染 → 校验 → 写配置 → 热加载 → 记录版本。
// 任何一步失败，工作副本不变，运行中的配置也不受影响。
package apply

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jinglu99/junction/internal/atomicfile"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

type Step string

const (
	StepRender     Step = "render"
	StepValidate   Step = "validate"
	StepWriteCache Step = "write-cache"
	StepWrite      Step = "write"
	StepReload     Step = "reload"
	StepRecord     Step = "record"
)

// Event 是应用进度：每步开始时发一次（Done=false），结束时再发一次（Done=true）。
type Event struct {
	Step   Step                    `json:"step"`
	Done   bool                    `json:"done"`
	Errors []model.ValidationError `json:"errors,omitempty"`
}

type Result struct {
	Unchanged bool
	Revision  *store.Revision
	Notices   []Notice
}

// Notice 是应用成功后的提示（订阅节点数核对等），不影响应用结果。
type Notice struct {
	Level      string `json:"level"` // success | warning | error | info
	Title      string `json:"title"`
	Detail     string `json:"detail,omitempty"`
	RollbackTo int64  `json:"rollbackTo,omitempty"`
}

var ErrBusy = errors.New("正在应用中，请稍候")

// InvalidError 表示渲染或校验没通过，Errors 已尽量定位到条目。
type InvalidError struct {
	Errors []model.ValidationError
}

func (e *InvalidError) Error() string {
	if len(e.Errors) == 0 {
		return "配置校验失败"
	}
	return "配置校验失败：" + e.Errors[0].Message
}

// ErrTUNUnsupported 是部署方式不能建 TUN 时开着 TUN 的校验错误。
var ErrTUNUnsupported = model.ValidationError{Entity: model.ValidateBase,
	Message: "docker 部署不支持 TUN（透明代理）：请在「高级 › 通用设置」关闭 TUN 后再应用；需要透明代理请改用 native 部署"}

type Applier struct {
	Store  *store.Store
	Kernel kernel.Adapter
	// ConfigPath 是内核读取的正式配置文件；校验用的临时文件放在同一目录。
	ConfigPath string
	Render     kernel.RenderOptions
	// NoTUN 表示部署方式不能建 TUN（docker 模式，决策 D43）：开着 TUN 的配置一律校验失败。
	NoTUN bool
	// ReloadTimeout 是单次热加载的超时，默认 15 秒。
	ReloadTimeout time.Duration
	// Download 下载远程规则集（via 为 nil 表示直连），热加载前写进内核缓存；为 nil 时不预下载。
	Download func(ctx context.Context, rawURL string, via kernel.Dial) ([]byte, error)
	Now      func() time.Time

	mu sync.Mutex
}

// Apply 应用当前工作副本。正在应用时返回 ErrBusy；校验失败返回 *InvalidError。
func (a *Applier) Apply(ctx context.Context, message string, emit func(Event)) (Result, error) {
	if !a.mu.TryLock() {
		return Result{}, ErrBusy
	}
	defer a.mu.Unlock()
	if emit == nil {
		emit = func(Event) {}
	}

	w, err := a.Store.Working(ctx)
	if err != nil {
		return Result{}, err
	}
	snap := w.Snapshot
	prev, hasPrev, err := a.applied(ctx)
	if err != nil {
		return Result{}, err
	}
	if hasPrev && prev.SnapshotHash == model.Hash(snap) {
		return Result{Unchanged: true}, nil
	}

	staged, config, err := a.put(ctx, snap, prev.Snapshot, hasPrev, nil, emit)
	if err != nil {
		return Result{}, err
	}

	emit(Event{Step: StepRecord})
	rev := store.Revision{
		CreatedAt:      a.now().UnixMilli(),
		Message:        cmp.Or(message, "更新配置"),
		Snapshot:       snap,
		SnapshotHash:   model.Hash(snap),
		Kernel:         string(a.Kernel.Name()),
		RenderedConfig: string(config),
	}
	if rev.ID, err = a.Store.RecordApplied(ctx, rev); err != nil {
		// 内核已经在用新配置，只是没记下来；下次应用会重新记录。
		return Result{}, fmt.Errorf("配置已生效，但记录版本失败：%w", err)
	}
	emit(Event{Step: StepRecord, Done: true})

	res := Result{Revision: &rev}
	a.cleanup(ctx, prev.Snapshot, hasPrev, snap, staged)
	res.Notices = a.checkSubscriptions(ctx, snap, staged, prev.Snapshot, prev.ID, hasPrev)
	return res, nil
}

// put 把一份快照渲染、校验、写入订阅缓存和正式配置，再让内核加载。prev 是内核此刻在运行的快照，
// staged 是已经拉取好的订阅内容（nil 表示用数据库里暂存的预检内容）。任何一步失败，运行中的配置都不受影响。
func (a *Applier) put(ctx context.Context, snap, prev model.Snapshot, hasPrev bool, staged map[string]store.Staged, emit func(Event)) (map[string]store.Staged, []byte, error) {
	var err error
	if staged == nil {
		if staged, err = a.Store.StagedAll(ctx); err != nil {
			return nil, nil, err
		}
	}

	emit(Event{Step: StepRender})
	if a.NoTUN && snap.BaseSettings.TUN.Enable {
		return nil, nil, a.invalid(emit, StepRender, ErrTUNUnsupported)
	}
	rendered, err := a.Kernel.Render(snap, a.Render)
	if err != nil {
		return nil, nil, a.invalid(emit, StepRender, model.ValidationError{Entity: model.ValidateBase, Message: err.Error()})
	}
	emit(Event{Step: StepRender, Done: true})

	emit(Event{Step: StepValidate})
	if errs := a.validate(ctx, rendered); len(errs) > 0 {
		return nil, nil, a.invalid(emit, StepValidate, errs...)
	}
	emit(Event{Step: StepValidate, Done: true})

	emit(Event{Step: StepWriteCache})
	used, cached, err := writeCache(a.Kernel, snap, prev, staged)
	if err != nil {
		return nil, nil, err
	}
	rsCached, errs, err := a.fetchRuleSets(ctx, snap, prev)
	if err != nil || len(errs) > 0 {
		cached.restore()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, a.invalid(emit, StepWriteCache, errs...)
	}
	cached = append(cached, rsCached...)
	emit(Event{Step: StepWriteCache, Done: true})

	emit(Event{Step: StepWrite})
	old, err := os.ReadFile(a.ConfigPath)
	hasOld := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		cached.restore()
		return nil, nil, fmt.Errorf("读取当前配置文件：%w", err)
	}
	if err := atomicfile.WriteFile(a.ConfigPath, rendered.Config, 0o600); err != nil {
		cached.restore()
		return nil, nil, fmt.Errorf("写入配置文件：%w", err)
	}
	emit(Event{Step: StepWrite, Done: true})

	emit(Event{Step: StepReload})
	if err := a.reload(ctx); err != nil {
		// 先恢复订阅缓存再恢复配置：旧配置的订阅路径相同，否则会读到新地址的内容。
		cached.restore()
		return nil, nil, a.restore(ctx, old, hasOld, err)
	}
	emit(Event{Step: StepReload, Done: true})
	return used, rendered.Config, nil
}

// Load 用指定的快照替换内核正在运行的配置，不改动工作副本，也不记录版本。导入备份后用它让内核回到备份里已应用的版本：
// 那时数据库里记的“已应用版本”是备份里的，所以 prev 要由调用方给出内核真正在运行的快照；staged 是调用方事先拉取好的订阅内容。
// before 在拿到应用的锁之后、动任何东西之前执行（导入备份用它替换数据库），没有别的应用能穿插进来。
// 正在应用时返回 ErrBusy；失败时配置文件和订阅缓存都恢复原样。
func (a *Applier) Load(ctx context.Context, snap, prev model.Snapshot, hasPrev bool, staged map[string]store.Staged, emit func(Event), before func() error) error {
	if !a.mu.TryLock() {
		return ErrBusy
	}
	defer a.mu.Unlock()
	if emit == nil {
		emit = func(Event) {}
	}
	if before != nil {
		if err := before(); err != nil {
			return err
		}
	}
	if _, _, err := a.put(ctx, snap, prev, hasPrev, staged, emit); err != nil {
		return err
	}
	a.cleanup(ctx, prev, hasPrev, snap, nil)
	return nil
}

// Validate 只渲染并校验当前工作副本，不写正式配置、不加载；返回 nil 表示通过。
func (a *Applier) Validate(ctx context.Context) ([]model.ValidationError, error) {
	w, err := a.Store.Working(ctx)
	if err != nil {
		return nil, err
	}
	return a.ValidateSnapshot(ctx, w.Snapshot)
}

// ValidateSnapshot 渲染并校验一份给定的快照（导入备份前检查备份里的配置在当前内核上能不能用）。
func (a *Applier) ValidateSnapshot(ctx context.Context, snap model.Snapshot) ([]model.ValidationError, error) {
	rendered, err := a.Kernel.Render(snap, a.Render)
	if err != nil {
		return []model.ValidationError{{Entity: model.ValidateBase, Message: err.Error()}}, nil
	}
	return a.validate(ctx, rendered), nil
}

func (a *Applier) applied(ctx context.Context) (store.Revision, bool, error) {
	st, err := a.Store.State(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return store.Revision{}, false, nil
	}
	if err != nil {
		return store.Revision{}, false, err
	}
	r, err := a.Store.Revision(ctx, st.AppliedRevisionID)
	if err != nil {
		return store.Revision{}, false, err
	}
	return r, true, nil
}

func (a *Applier) invalid(emit func(Event), step Step, errs ...model.ValidationError) error {
	emit(Event{Step: step, Done: true, Errors: errs})
	return &InvalidError{Errors: errs}
}

// validate 把配置写到同目录的临时文件再交给内核校验，校验完删除。
func (a *Applier) validate(ctx context.Context, r kernel.RenderResult) []model.ValidationError {
	dir := filepath.Dir(a.ConfigPath)
	f, err := os.CreateTemp(dir, ".validate-*"+filepath.Ext(a.ConfigPath))
	if err != nil {
		return []model.ValidationError{{Entity: model.ValidateBase, Message: "创建校验用临时文件失败：" + err.Error()}}
	}
	defer os.Remove(f.Name())
	_, werr := f.Write(r.Config)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return []model.ValidationError{{Entity: model.ValidateBase, Message: "写入校验用临时文件失败：" + werr.Error()}}
	}
	return a.Kernel.Validate(ctx, f.Name(), r.Lines)
}

// reload 热加载正式配置；超时时用同一份已校验的配置重试一次（加载是幂等的）。
func (a *Applier) reload(ctx context.Context) error {
	err := a.reloadOnce(ctx)
	if err != nil && isTimeout(err) && ctx.Err() == nil {
		err = a.reloadOnce(ctx)
	}
	return err
}

func (a *Applier) reloadOnce(ctx context.Context) error {
	return a.reloadWithin(ctx, cmp.Or(a.ReloadTimeout, 15*time.Second))
}

func (a *Applier) reloadWithin(ctx context.Context, d time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return a.Kernel.Apply(ctx, a.ConfigPath)
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

// restore 把正式配置恢复成上一版并让内核再加载一次，保证内核和磁盘一致。
// 用不受调用方取消影响的 context，避免请求断开时留下新配置。
func (a *Applier) restore(ctx context.Context, old []byte, hasOld bool, cause error) error {
	ctx = context.WithoutCancel(ctx)
	if !hasOld {
		if err := os.Remove(a.ConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w；删除新写入的配置文件也失败：%v", cause, err)
		}
		return fmt.Errorf("%w；运行中的配置未改变", cause)
	}
	if err := atomicfile.WriteFile(a.ConfigPath, old, 0o600); err != nil {
		return fmt.Errorf("%w；恢复上一版配置文件也失败：%v", cause, err)
	}
	// 内核按顺序处理加载请求：前一次超时的加载可能还在进行，恢复要等它做完，所以多等一些
	if err := a.reloadWithin(ctx, 4*cmp.Or(a.ReloadTimeout, 15*time.Second)); err != nil {
		return fmt.Errorf("%w；已恢复上一版配置文件，但重新加载失败：%v", cause, err)
	}
	return fmt.Errorf("%w；已恢复上一版配置，运行中的配置未改变", cause)
}

func (a *Applier) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}
