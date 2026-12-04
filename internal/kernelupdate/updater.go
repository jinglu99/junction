package kernelupdate

import (
	"context"
	"fmt"
	"time"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernels"
	"github.com/jinglu99/junction/internal/store"
)

// Controller 是编排用到的内核控制（由 controller.KernelController 实现）。
type Controller interface {
	// Update 启动更新服务并等它结束；更新服务失败时也返回错误，具体原因在报告里。
	Update(ctx context.Context, instance string) error
	Restart(ctx context.Context) error
}

// History 记录更新历史（由 store.Store 实现）。
type History interface {
	RecordKernelUpdate(ctx context.Context, u store.KernelUpdate) (int64, error)
}

// 更新的步骤，页面按它显示进度。
const (
	StepUpdate   = "update"   // 更新服务：下载、校验、安装、切换
	StepRestart  = "restart"  // 重启内核
	StepHealth   = "health"   // 健康检查
	StepRollback = "rollback" // 新版本不正常，切回原来的版本
)

type Event struct {
	Step   string `json:"step"`
	Done   bool   `json:"done"`
	Failed bool   `json:"failed,omitempty"` // 这一步没有通过，Detail 是原因
	Detail string `json:"detail,omitempty"`
}

// Outcome 是一次更新的结果。
type Outcome struct {
	OK         bool   `json:"ok"`
	Result     string `json:"result"`               // 记进更新历史的结果（store.Update*）
	RolledBack bool   `json:"rolledBack,omitempty"` // 新版本启动后不正常，已切回原来的版本
	From       string `json:"from"`                 // 更新前 current 指向的版本
	To         string `json:"to"`
	Step       string `json:"step,omitempty"` // 更新服务失败时出错的步骤（download、check 等）
	Message    string `json:"message,omitempty"`
}

// Updater 是管理服务这一侧的更新编排：启动更新服务、读它的报告，重启内核并做健康检查，
// 新版本不正常时切回原来的版本，最后记一条更新历史。
type Updater struct {
	Controller Controller
	Kernels    kernels.Dir
	ReportDir  string
	History    History
	Now        func() time.Time
	// Health 在内核重启后检查它是不是在用 want 这个版本、能不能工作；不正常时返回原因。为 nil 时不检查。
	Health func(ctx context.Context, k kernel.Name, want string) error
	// UpdateTimeout 是等更新服务（含下载）的最长时间，默认 15 分钟。
	UpdateTimeout time.Duration
	// Source 记进更新历史：store.SourceManual（默认）或 store.SourceAuto。
	Source string
}

// Instance 是更新服务的参数。
func Instance(k kernel.Name, tag string, viaProxy bool) string {
	if viaProxy {
		return string(k) + "-" + tag + "-proxy"
	}
	return string(k) + "-" + tag + "-direct"
}

func (u *Updater) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

// Update 把内核 k 更新（或切回）到 tag。running 为 false 时这个内核没有在运行，只安装、不重启内核。
func (u *Updater) Update(ctx context.Context, k kernel.Name, tag string, viaProxy, running bool, emit func(Event)) Outcome {
	if emit == nil {
		emit = func(Event) {}
	}
	start := u.now()
	out := Outcome{From: u.Kernels.Current(k), To: kernels.DirVersion(k, tag)}
	finish := func(result string) Outcome {
		out.Result = result
		out.OK = result == store.UpdateUpdated || result == store.UpdateInstalled
		if u.History != nil {
			if _, err := u.History.RecordKernelUpdate(ctx, store.KernelUpdate{
				CreatedAt: start.UnixMilli(), Kernel: string(k), From: out.From, To: out.To,
				Result: result, Message: out.Message, DurationMS: u.now().Sub(start).Milliseconds(), Source: u.Source,
			}); err != nil {
				out.Message += fmt.Sprintf("（更新历史没有记上：%v）", err)
			}
		}
		return out
	}

	// 1. 更新服务：下载、校验、安装、切换 current。它没成功时什么都没变，内核不用动。
	detail := "下载并安装 " + tag
	if u.Kernels.Installed(k, tag) {
		detail = "切换到已安装的 " + out.To
	}
	emit(Event{Step: StepUpdate, Detail: detail})
	report, err := u.runService(ctx, Instance(k, tag, viaProxy))
	if err != nil {
		out.Message = "更新服务没有完成：" + err.Error()
		return finish(store.UpdateFailed)
	}
	if !report.OK {
		out.Step, out.Message = report.Step, report.Message
		return finish(store.UpdateFailed)
	}
	out.Message = report.Message
	emit(Event{Step: StepUpdate, Done: true, Detail: report.Message})

	// 2. 这个内核没在运行：装好就行
	if !running {
		out.Message = "已安装 " + out.To + "；这个内核没有在运行，切换到它时使用"
		return finish(store.UpdateInstalled)
	}

	// 3. 重启内核，确认它在用新版本；不行就切回原来的版本
	cause := u.restartAndCheck(ctx, k, out.To, emit)
	if cause == nil {
		return finish(store.UpdateUpdated)
	}
	out.Message = fmt.Sprintf("%s 启动后不正常：%v", out.To, cause)
	if out.From == "" || out.From == out.To {
		out.Message += "；没有可以切回的版本，请在服务器上查看内核的日志"
		return finish(store.UpdateFailed)
	}
	out.RolledBack = true
	if err := u.rollback(ctx, k, out.From, emit); err != nil {
		out.Message += "；" + err.Error()
	} else {
		out.Message += "，已自动切回 " + out.From
	}
	return finish(store.UpdateRolledBack)
}

// runService 启动更新服务、等它结束，再读回这一次的报告。更新服务失败时也以报告为准（里面有出错的步骤和原因）。
func (u *Updater) runService(ctx context.Context, instance string) (Result, error) {
	timeout := u.UpdateTimeout
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	uctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// 报告的结束时间由更新服务所在的机器记，留一点余量
	started := u.now().Add(-2 * time.Second)
	runErr := u.Controller.Update(uctx, instance)
	report, found, err := ReadReport(u.ReportDir, instance, started)
	switch {
	case err != nil:
		return Result{}, fmt.Errorf("读不到更新服务的结果：%w", err)
	case found:
		return report, nil
	case runErr != nil:
		return Result{}, runErr
	}
	return Result{}, fmt.Errorf("更新服务 %s 结束了，但没有留下结果，请查看它的日志", instance)
}

// restartAndCheck 重启内核并做健康检查，返回 nil 表示正常。
func (u *Updater) restartAndCheck(ctx context.Context, k kernel.Name, want string, emit func(Event)) error {
	emit(Event{Step: StepRestart, Detail: "换成 " + want + "，会短暂断网"})
	if err := u.Controller.Restart(ctx); err != nil {
		emit(Event{Step: StepRestart, Done: true, Failed: true, Detail: err.Error()})
		return fmt.Errorf("内核重启失败：%w", err)
	}
	emit(Event{Step: StepRestart, Done: true})
	if u.Health == nil {
		return nil
	}
	emit(Event{Step: StepHealth, Detail: "等内核恢复，确认它在用 " + want})
	if err := u.Health(ctx, k, want); err != nil {
		emit(Event{Step: StepHealth, Done: true, Failed: true, Detail: err.Error()})
		return err
	}
	emit(Event{Step: StepHealth, Done: true})
	return nil
}

// rollback 切回 from 并让内核重新跑起来。from 已经装着，更新服务不用下载。
func (u *Updater) rollback(ctx context.Context, k kernel.Name, from string, emit func(Event)) error {
	emit(Event{Step: StepRollback, Detail: "切回 " + from})
	report, err := u.runService(ctx, Instance(k, from, false))
	switch {
	case err != nil:
		return fmt.Errorf("切回 %s 失败：%v；请在服务器上检查内核", from, err)
	case !report.OK:
		return fmt.Errorf("切回 %s 失败：%s；请在服务器上检查内核", from, report.Message)
	}
	if err := u.restartAndCheck(ctx, k, from, emit); err != nil {
		return fmt.Errorf("切回 %s 后内核仍不正常：%v；请在服务器上查看内核的日志", from, err)
	}
	emit(Event{Step: StepRollback, Done: true, Detail: "已切回 " + from})
	return nil
}
