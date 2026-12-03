package controller

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/kernelupdate"
)

// Command 经外部命令控制内核：不带 shell，把 reload 或 restart 作为唯一的参数交给命令，退出码非 0 算失败。
// status 时命令在标准输出打印“ActiveState SubState”（如 active running）；不支持就当作这个环境不提供状态。
// 给测试和不使用 systemd 的环境用；正式部署用 Systemd（native）或 s6（docker）。
type Command struct {
	Program string
	Timeout time.Duration // 单次命令的超时，默认 60 秒
}

var errNoStatus = errors.New("这个环境不提供内核服务的状态")

func (c *Command) Status(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Program, "status")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	fields := strings.Fields(string(out))
	if err != nil || len(fields) < 2 {
		return Status{}, errNoStatus
	}
	return Status{ActiveState: fields[0], SubState: fields[1]}, nil
}

func (c *Command) Reload(ctx context.Context) error { return c.run(ctx, "reload") }

func (c *Command) Restart(ctx context.Context) error { return c.run(ctx, "restart") }

// Update 让命令执行更新服务：收到 update 和实例名两个参数。
func (c *Command) Update(ctx context.Context, instance string) error {
	if _, err := kernelupdate.Parse(instance); err != nil {
		return err
	}
	return c.run(ctx, "update", instance)
}

func (c *Command) run(ctx context.Context, args ...string) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Program, args...)
	// 命令被超时终止后，它留下的子进程可能还占着输出管道；等一小会儿就放手，不无限期等下去
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("经 %s %s 控制内核失败：%w：%s", c.Program, strings.Join(args, " "), err, out)
	}
	return nil
}
