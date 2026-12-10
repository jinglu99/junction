# Junction · 决策记录

记录需求讨论和评审中做出的决定。每条包含结论、原因、被否决的方案和状态。后续推翻某个决定时，新增一条并在旧条目上标注“已被 Dxx 取代”，不要直接改写旧条目。

状态说明：**已定** · **暂缓**（讨论过，暂不做）· **未决**（提出但没有结论）· **已取代**

## 索引

| 编号 | 决策 | 分类 | 状态 |
|---|---|---|---|
| D1 | [不自研内核，只做管理层](accepted.md) | 已定 | 已定 |
| D2 | [热加载停顿与双内核蓝绿切换](open.md) | 暂缓 / 未决 | 暂缓 |
| D3 | [草稿 + 显式应用](accepted.md) | 已定 | 已定 |
| D4 | [版本保存结构化快照](accepted.md) | 已定 | 已定 |
| D5 | [高级模式只编辑基础配置](superseded.md) | 已取代 | 已被 D19 取代 |
| D6 | [`/kernel/*` 反代白名单，不做 CSRF](accepted.md) | 已定 | 已定 |
| D7 | [锁定 BaseConfig 中的控制字段](open.md) | 暂缓 / 未决 | 暂缓 / 不做 |
| D8 | [首次启动由管理服务初始化](accepted.md) | 已定 | 已定，形式见 D19 |
| D9 | [订阅预检与内核行为一致](accepted.md) | 已定 | 已定 |
| D10 | [provider 缓存路径用 ID 固定](accepted.md) | 已定 | 已定 |
| D11 | [节点数不一致只提示，不自动回滚](accepted.md) | 已定 | 已定 |
| D12 | [规则命中测试用真实连接](accepted.md) | 已定 | 已定 |
| D13 | [出口地区探测](accepted.md) | 已定 | 已定 |
| D14 | [内核校验与其他工程细节](accepted.md) | 已定 | 已定 |
| D15 | [透明代理：旁路由 + TUN](accepted.md) | 已定 | 已定；docker 模式部分已被 D43 取代 |
| D16 | [管理服务绕开 TUN](accepted.md) | 已定 | 已定 |
| D17 | [macOS 桌面客户端](accepted.md) | 已定 | 已定，M5；“SMAppService、签名公证”部分已被 D53 取代 |
| D18 | [项目命名与品牌](accepted.md) | 已定 | 已定 |
| D19 | [兼容 sing-box 官方版](accepted.md) | 已定 | 已定，M6 |
| D20 | [DNS 防泄漏与国内真实 IP](accepted.md) | 已定 | 已定 |
| D21 | [手动规则集](accepted.md) | 已定 | 已定 |
| D22 | [规则冲突辅助](superseded.md) | 已取代 | 未决，已被 D33 取代 |
| D23 | [Clash 配置导出](accepted.md) | 已定 | 已定，M7 |
| D24 | [订阅链接公网访问](accepted.md) | 已定 | 已定 |
| D25 | [demo 技术选择](accepted.md) | 已定 | 已定 |
| D26 | [支持 native 部署](accepted.md) | 已定 | 已定；“两种模式功能一致”已被 D43 修改 |
| D27 | [先 native、docker 最后](accepted.md) | 已定 | 已定 |
| D28 | [最小迭代开发 + 每迭代完整测试](accepted.md) | 已定 | 已定 |
| D29 | [内核在线更新，版本不写死](accepted.md) | 已定 | 已定 |
| D30 | [分支模型：开发分支 → pre-release → main](accepted.md) | 已定 | 已定 |
| D31 | [测试以本地为主，小主机测试可选](accepted.md) | 已定 | 已定 |
| D32 | [Linux amd64 的 mihomo 用 compatible 版](accepted.md) | 已定 | 已定 |
| D33 | [不做规则冲突辅助](accepted.md) | 已定 | 已定 |
| D34 | [初始配置：全部直连、TUN 关闭、国内 DoH](accepted.md) | 已定 | 已定 |
| D35 | [远程规则集在应用时预下载](accepted.md) | 已定 | 已定 |
| D36 | [经分组拉取严格走所选分组](accepted.md) | 已定 | 已定 |
| D37 | [分支更新后自动打包发版](accepted.md) | 已定 | 已定 |
| D38 | [规则命中测试补充读取内核日志](accepted.md) | 已定 | 已定 |
| D39 | [出口地区探测只手动触发](superseded.md) | 已取代 | 已被 D41 取代 |
| D40 | [看门狗只检测和告警，不自动重启内核](superseded.md) | 已取代 | 已被 D42 取代 |
| D41 | [出口地区探测增加两种自动触发](accepted.md) | 已定 | 已定，取代 D39 |
| D42 | [看门狗可选自动重启内核](accepted.md) | 已定 | 已定，取代 D40 |
| D43 | [docker 模式不支持 TUN，只提供代理端口](accepted.md) | 已定 | 已定，部分取代 D15、D26 |
| D44 | [CI 构建并发布 docker 镜像到 ghcr.io](accepted.md) | 已定 | 已定，M8 |
| D45 | [订阅端口监听地址：页面设置为主，环境变量固定优先](accepted.md) | 已定 | 已定 |
| D46 | [客户端模式导出沿用快照里的日志级别](accepted.md) | 已定 | 已定 |
| D47 | [导出链接随备份迁移，临时封禁不随](accepted.md) | 已定 | 已定 |
| D48 | [docker 模式的 s6 实现细节](accepted.md) | 已定 | 已定，M8 |
| D49 | [导出以服务端节点代替订阅地址](accepted.md) | 已定 | 已定，取代设计文档「导出内容」里的“导出真实地址” |
| D50 | [分组流量统计：后台累计、每层分组都记](accepted.md) | 已定 | 已定 |
| D51 | [入站：Shadowsocks 2022 与 VLESS Reality，每个入站选出口](accepted.md) | 已定 | 已定 |
| D53 | [桌面客户端只自用：不签名公证、helper 经管理员授权安装](accepted.md) | 已定 | 已定，M5，部分取代 D17 |
| D54 | [桌面版实现细节](accepted.md) | 已定 | 已定，M5，补充 D53 |
| D55 | [手动订阅：直接粘贴节点，渲染为 file provider](accepted.md) | 已定 | 已定 |
| D56 | [基础 DNS 允许填 system](accepted.md) | 已定 | 已定 |
| D57 | [概览页快捷开关](accepted.md) | 已定 | 已定 |
| D58 | [导出链接可选经家里的入站上网](accepted.md) | 已定 | 已定，M9-I2；原编号 D53，与桌面版 D53 重号，合并时改为 D58；分组处理部分已被 D60 取代 |
| D59 | [导出链接单独分流：额外规则 + 兜底改写](accepted.md) | 已定 | 已定；“方案 B 以后再做”已被 D61 取代 |
| D60 | [导出经家里：去掉只剩家里的分组；可同时带上订阅节点](accepted.md) | 已定 | 已定，部分取代 D58；“去掉只剩家里的分组”已被 D61 取代 |
| D61 | [导出链接按上网方式决定规则来源：节点不同就用独立规则](accepted.md) | 已定 | 已定，取代 D59 方案 B 和 D60 的分组整理 |
| D62 | [桌面版 `.dmg` 在 CI 打包发布](accepted.md) | 已定 | 已定，M5-I9 |
| D63 | [链式代理按订阅设置前置分组](accepted.md) | 已定 | 已定 |
