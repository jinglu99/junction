package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jinglu99/junction/internal/atomicfile"
)

const Label = "com.jinglu99.junction.helper"

// Layout 是 helper 在系统里的固定位置（都只有 root 可写）。测试时整体换到临时目录下。
type Layout struct {
	HelperBin  string // helper 自身（就是 junction 二进制，以 helper run 子命令运行）
	Root       string
	KernelBin  string
	RunDir     string // 内核运行目录
	StateFile  string
	ConfigFile string // 安装时登记的用户与其数据目录
	Plist      string
	Socket     string
	KernelLog  string
	HelperLog  string
}

func DefaultLayout() Layout { return layoutUnder("") }

func layoutUnder(prefix string) Layout {
	root := filepath.Join(prefix, "/Library/Application Support/Junction")
	return Layout{
		HelperBin:  filepath.Join(prefix, "/Library/PrivilegedHelperTools", Label),
		Root:       root,
		KernelBin:  filepath.Join(root, "bin", "mihomo"),
		RunDir:     filepath.Join(root, "mihomo"),
		StateFile:  filepath.Join(root, "helper-state.json"),
		ConfigFile: filepath.Join(root, "helper.json"),
		Plist:      filepath.Join(prefix, "/Library/LaunchDaemons", Label+".plist"),
		Socket:     filepath.Join(prefix, "/var/run", Label+".sock"),
		KernelLog:  filepath.Join(root, "kernel.log"),
		HelperLog:  filepath.Join(root, "helper.log"),
	}
}

// Registration 是安装时登记的调用方：只有这个 uid 能调用 helper，配置只从它的数据目录同步。
type Registration struct {
	UID     int    `json:"uid"`
	UserDir string `json:"userDir"` // 管理服务的内核目录（<DATA_DIR>/mihomo）
}

type InstallOptions struct {
	From string // 含 junction 与 mihomo 两个文件的目录（App 包的 Resources）
	Registration
}

// Launchctl 执行 launchctl；测试里替换。
type Launchctl func(ctx context.Context, args ...string) error

func RunLaunchctl(ctx context.Context, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/bin/launchctl", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl %s：%w：%s", args[0], err, bytes.TrimSpace(out))
	}
	return nil
}

// Install 以 root 运行：把 helper 与内核复制到 root 所有的位置，登记调用方，装好 launchd 守护进程并启动。
// 已装过时原地替换（升级），状态文件保留。
func Install(ctx context.Context, l Layout, opt InstallOptions, launchctl Launchctl) error {
	if opt.UID <= 0 {
		return fmt.Errorf("uid 无效：%d", opt.UID)
	}
	if !filepath.IsAbs(opt.UserDir) || !filepath.IsAbs(opt.From) {
		return errors.New("--from 与 --user-dir 必须是绝对路径")
	}
	for _, d := range []string{filepath.Dir(l.HelperBin), filepath.Dir(l.KernelBin), filepath.Dir(l.Plist), filepath.Dir(l.Socket)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(l.RunDir, 0o700); err != nil {
		return err
	}
	// 先停旧的，避免替换正在运行的二进制
	launchctl(ctx, "bootout", "system/"+Label)
	for src, dst := range map[string]string{filepath.Join(opt.From, "junction"): l.HelperBin, filepath.Join(opt.From, "mihomo"): l.KernelBin} {
		if err := copyExecutable(src, dst); err != nil {
			return err
		}
	}
	reg, err := json.Marshal(opt.Registration)
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(l.ConfigFile, reg, 0o644); err != nil {
		return err
	}
	if err := atomicfile.WriteFile(l.Plist, plist(l), 0o644); err != nil {
		return err
	}
	if err := launchctl(ctx, "bootstrap", "system", l.Plist); err != nil {
		return fmt.Errorf("启动 helper：%w", err)
	}
	return nil
}

func copyExecutable(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("读取 %s：%w", src, err)
	}
	if err := atomicfile.WriteFile(dst, data, 0o755); err != nil {
		return err
	}
	return os.Chmod(dst, 0o755)
}

func plist(l Layout) []byte {
	esc := func(s string) string {
		var b bytes.Buffer
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array><string>%s</string><string>helper</string><string>run</string></array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>StandardOutPath</key><string>%s</string>
	<key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, Label, esc(l.HelperBin), esc(l.HelperLog), esc(l.HelperLog))
}

// Uninstall 以 root 运行：先让 helper 关掉系统代理并停内核（尽力而为），再卸掉守护进程、删除文件。
func Uninstall(ctx context.Context, l Layout, launchctl Launchctl) error {
	c := &Client{Socket: l.Socket, Timeout: 15 * time.Second}
	c.Call(ctx, Request{Op: OpProxyOff})
	c.Call(ctx, Request{Op: OpStop})
	launchctl(ctx, "bootout", "system/"+Label)
	var errs []error
	for _, p := range []string{l.Plist, l.HelperBin, l.Socket} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if err := os.RemoveAll(l.Root); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Run 是 launchd 启动的守护进程主体。
func Run(ctx context.Context, l Layout, version string, log *slog.Logger) error {
	data, err := os.ReadFile(l.ConfigFile)
	if err != nil {
		return fmt.Errorf("读取登记信息：%w", err)
	}
	var reg Registration
	if err := json.Unmarshal(data, &reg); err != nil || reg.UID <= 0 || !filepath.IsAbs(reg.UserDir) {
		return fmt.Errorf("登记信息无效：%s", l.ConfigFile)
	}
	svc := &Service{
		UserDir: reg.UserDir, RunDir: l.RunDir, StateFile: l.StateFile, UID: reg.UID, Version: version,
		Installed: map[string]string{"junction": l.HelperBin, "mihomo": l.KernelBin},
		Proxy:     SysProxy{Run: RunNetworksetup},
		PeerUID:   PeerUID,
		Log:       log,
	}
	svc.Kernel = &Supervisor{
		Launch:   ExecLauncher(l.KernelBin, l.RunDir, filepath.Join(l.RunDir, "config.yaml"), l.KernelLog),
		OnGiveUp: svc.GiveUp,
	}
	os.Remove(l.Socket)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: l.Socket, Net: "unix"})
	if err != nil {
		return err
	}
	if err := os.Chown(l.Socket, reg.UID, -1); err != nil {
		ln.Close()
		return err
	}
	if err := os.Chmod(l.Socket, 0o600); err != nil {
		ln.Close()
		return err
	}
	if err := svc.Restore(); err != nil {
		log.Error("恢复上次状态失败", "err", err)
	}
	log.Info("helper 已启动", "version", version, "uid", reg.UID)
	err = svc.Serve(ctx, ln)
	svc.Kernel.Stop()
	return err
}
