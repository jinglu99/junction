package controller

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// Command 经外部命令控制内核：不带 shell，把 reload 或 restart 作为唯一的参数交给命令，退出码非 0 算失败。
// 给测试和不使用 systemd 的环境用；正式部署用 Systemd（native）或 s6（docker）。
type Command struct {
	Program string
	Timeout time.Duration // 单次命令的超时，默认 60 秒
}

var errNoStatus = errors.New("这个环境不提供内核服务的状态")

func (c *Command) Status(context.Context) (Status, error) {
	return Status{}, errNoStatus
}

func (c *Command) Reload(ctx context.Context) error { return c.run(ctx, "reload") }

func (c *Command) Restart(ctx context.Context) error { return c.run(ctx, "restart") }

func (c *Command) run(ctx context.Context, verb string) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Program, verb)
	// 命令被超时终止后，它留下的子进程可能还占着输出管道；等一小会儿就放手，不无限期等下去
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("经 %s %s 控制内核失败：%w：%s", c.Program, verb, err, out)
	}
	return nil
}
