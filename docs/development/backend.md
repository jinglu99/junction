# 后端关键接口

```go
// internal/kernel
type KernelAdapter interface {
    Name() KernelName // "mihomo" | "singbox"
    Capabilities() Capabilities
    // 渲染：返回配置字节、行号映射、当前内核不支持的条目
    Render(s *model.Snapshot, opt RenderOptions) (RenderResult, error)
    // 校验：调用内核二进制（mihomo -t / sing-box check），错误翻译为带条目 ID 的 ValidationError
    Validate(ctx context.Context, path string, lines []LineRef) []model.ValidationError
    // 应用：mihomo 走 PUT /configs；sing-box 调 KernelController.Reload
    Apply(ctx context.Context, path string) error
    // /kernel/* 反代白名单
    RuntimeWhitelist() []Route
    // 订阅内容 → 本内核节点（sing-box 需要；mihomo 只用于预检计数）
    ConvertNodes(raw []byte) ([]Node, []Issue)
}

type RenderOptions struct {
    Mask   bool           // 打码订阅地址和 secret（预览 / 历史）
    Client *ClientProfile // 非空表示导出给客户端（只对 mihomo 有效）
    Nodes  func(subID string) []Node // sing-box 展开节点用
}

type Capabilities struct {
    Providers, HotReload, GroupFilter bool
    GroupTypes                        []string
    RuleSetFormats                    []string
    Runtime                           struct{ Providers, GeoUpdate, DNSQuery bool }
}

// 规则命中测试是可选能力（kernel.Matcher）：业务代码做类型断言，不支持的内核页面上置灰
type Matcher interface {
    // 经内核的代理端口对 target 发起一次连接，返回内核匹配的规则和出口链路，然后断开
    RuleMatch(ctx context.Context, target string, proxyPort int, dial Dial) (RuleMatch, error)
    MatchesRule(m RuleMatch, r model.Rule) bool
}

// 出口地区探测是可选能力（kernel.NodeDialer）：适配器给出订阅里每个节点的拨号函数（经节点自己拨号，不经过内核），
// 探测逻辑在 internal/probe 里与内核无关
type NodeDialer interface {
    NodeDialers(ctx context.Context, s model.Snapshot, subID string) (map[string]Dial, error)
}

// internal/controller
type KernelController interface {
    Status(ctx context.Context) (Status, error) // 监管者眼里的内核服务：ActiveState / SubState / MainPID / Restarts
    Reload(ctx context.Context) error            // mihomo 用热加载，不调这里；sing-box 用它发 HUP
    Restart(ctx context.Context) error           // 内核不响应时经监管者重启（网页上的“重启内核”）
}
// 实现：*Systemd（D-Bus，权限不够时退回 sudoers 放行的 systemctl）、*Command（执行外部命令，
// 给测试和不使用 systemd 的环境；`<命令> status` 打印“ActiveState SubState”，不支持就当作没有状态）。
// *S6（s6-svc / s6-svstat，docker 模式，见 8.2）。junction serve 按 CONTROLLER 选实现。

// internal/watchdog
type State struct {
    Running  bool     // 连续失败达到阈值（默认 2 次）才变为 false
    Version  string   // 探测成功时读到的内核版本
    Since    int64    // 最近一次在“正常 / 有失败”之间变化的时间（毫秒）
    Failures int
    LastErr  string
    Service  *Service // 没有响应时内核服务的状态，读不到为 nil
}
func New(probe func(ctx) (string, error)) *Watchdog
func (w *Watchdog) Start(ctx)            // 立即探测一次，然后按间隔（默认 5 秒）在后台继续
func (w *Watchdog) Check(ctx) State      // 立即探测一次（页面上的“重试”）

// 无响应时自动重启（决策 D42）：策略存 settings 表 watchdog_policy；httpapi.Server.StartAutoRestart 每 5 秒看一次结论
type RestartPolicy struct { Enabled bool; AfterSeconds, MinIntervalMinutes int } // 默认关、60 秒、10 分钟
func (a *AutoRestart) Consider(ctx, st State) bool // 只在服务状态 active 时、无响应够久、过了最短间隔、拿到“控制内核”的锁（与内核更新共用）时重启

// internal/dialer
type DirectDialer interface {
    // 订阅直连预检、出口探测都必须经它发出，保证绕开 TUN
    DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// internal/apply
type Step string // render | validate | write-cache | write | reload | record
type Event struct {
    Step   Step
    Done   bool
    Errors []model.ValidationError
    Notice *Notice // 订阅节点数核对、sing-box 重载提示等
}
func (a *Applier) Apply(ctx context.Context, message string, emit func(Event)) (*model.Revision, error)
// 用给定的快照替换内核正在运行的配置，不记录版本（导入备份后切到备份里已应用的版本）：
// prev 是内核此刻真正在运行的快照，staged 是事先拉取好的订阅内容，before 在应用的锁里、动任何东西之前执行
func (a *Applier) Load(ctx, snap, prev model.Snapshot, hasPrev bool, staged map[string]store.Staged, emit func(Event), before func() error) error
func (a *Applier) ValidateSnapshot(ctx, snap model.Snapshot) ([]model.ValidationError, error) // 只渲染并校验一份给定的快照

// internal/store：备份是一份数据库内容的副本
type Backup struct { Working; Revisions; State; HasState; Settings; Staged }
func (s *Store) Export(ctx) (path string, err error)          // 一致的备份文件，不含本机的密码和内核 secret
func ReadBackup(ctx, path) (Backup, error)                    // 旧版本自动迁移；不是备份 / 来自更新版本时返回 ErrNotBackup / ErrNewerBackup
func (s *Store) Dump(ctx) (Backup, error)                     // 当前数据库的内容（导入失败时恢复用）
func (s *Store) Replace(ctx, b Backup, keep ...string) error  // 一个事务里整体替换；keep 里的设置项保留本机的值

// internal/kernels：已安装的内核版本。目录布局 <根>/<内核目录>/<版本>/<二进制>，current 是相对符号链接
type Dir struct{ Root string }
func (d Dir) List(k kernel.Name) ([]Info, error)   // 新的在前；只认真正的目录，不跟符号链接
func (d Dir) Current(k kernel.Name) string         // current 指向的版本
func (d Dir) Installed(k kernel.Name, tag string) bool
func Compare(a, b string) int                     // 语义化版本的先后，忽略开头的 v
func ValidVersion(v string) bool                  // 能不能当版本目录名

// internal/release：一个内核的官方发布源
src := release.New(kernel.Mihomo, apiBase, downloadBase)
src.Platform = release.DefaultPlatform()
src.List(ctx, count, prerelease, refresh) ([]Release, error) // 结果在内存里缓存一小时
src.ByTag(ctx, tag) (Release, error)
type Release struct { Tag; Prerelease; PublishedAt; Notes; Asset *Asset } // Asset：本平台文件的下载地址和 sha256

// internal/kernelupdate：更新服务（root 运行：junction kernel-update <内核>-<版本>[-direct|proxy]）
func Parse(instance string) (Request, error)            // 只接受这一种参数形式
func Run(ctx, req Request, env Env) Result              // 下载 → 校验 → 安装 → 用新版本校验配置 → 切换 current；失败不碰 current
func WriteReport(reportDir, instance string, res Result) error
func ReadReport(reportDir, instance string, since time.Time) (Result, bool, error) // 结束时间早于 since 的是旧报告

// 管理服务这一侧的编排：更新服务 → 重启内核 → 健康检查 → 不正常时切回原来的版本 → 记更新历史
type Updater struct { Controller; Kernels kernels.Dir; ReportDir string; History; Health func(ctx, k, want) error }
func (u *Updater) Update(ctx, k kernel.Name, tag string, viaProxy, running bool, emit func(Event)) Outcome
// running 为 false（这个内核没在运行）时只安装不重启；Outcome.Result 即历史里的结果

// internal/autoupdate：自动更新的策略和调度（外部能力都注入，httpapi.Server.StartAutoUpdate 组装）
type Policy struct { Notify, Auto bool; WindowStart, WindowEnd string; MaxConnections int; ViaProxy bool }
func (p Policy) InWindow(t time.Time) bool          // 结束早于开始表示跨午夜
type Scheduler struct { Policy; Latest; Connections; Failed; Update; Now }
func (s *Scheduler) Tick(ctx)                       // 该检查就检查（每天一次，失败一小时后重试）；开了自动更新、在时段内、连接少、这个版本没失败过就更新
func (s *Scheduler) Kick(ctx) / Recheck()           // 保存策略后立即跑一轮 / 手动更新后重新检查

// KernelController.Update(ctx, instance)：启动更新服务并等它结束
//   Systemd：启动 junction-kernel-update@<实例>.service（D-Bus 的任务在 oneshot 进程退出时才结束），权限不够时退回 sudoers
//   Command：执行 <命令> update <实例>
```

**实现要点**

- 渲染 mihomo 时用 yaml.v3 Node 构建，记录每个规则 / 分组 / 订阅 / 规则集所在行，供 `-t` 错误回填到条目。
- 原始覆盖深度合并：对象递归合并，数组整体替换；合并前检查越界键。
- 应用全程持有全局互斥锁；读快照在同一个只读事务里完成。
- 写配置文件一律“写临时文件 + fsync + rename”。
- 所有涉及订阅地址的日志和 API 输出经统一的打码函数。
