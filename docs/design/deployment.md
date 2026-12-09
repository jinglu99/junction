# 透明代理部署（旁路由）

## 形态

- 一台 Linux 小主机（x86 / NAS / 树莓派）作**旁路由**，主路由不动。
- 内核用 **TUN + auto-redirect** 接管经过这台机器的流量；只有**指定设备**把网关和 DNS 指向它。
- 代理端口 7890 保留，给不方便改网关的设备用。
- 先不代理 IPv6。

## 部署模式

| | docker 模式 | native 模式 |
|---|---|---|
| 适合 | 已经在用 docker 的 NAS / 小主机，只需要代理端口 | 需要透明代理（旁路由）；不想装 docker、资源紧张的设备（树莓派、ARM 盒子），或希望和系统更贴近 |
| 透明代理（TUN） | 不支持：设备手动设 HTTP / SOCKS 代理（决策 D43） | 支持 |
| 安装 | `docker compose up -d` | 一键安装脚本 `install.sh`（下载对应架构的发行包） |
| 监管 | 容器内 s6 | systemd |
| 程序位置 | 镜像内（内核在数据卷 `/data/kernels/`，可在线更新） | `/usr/local/bin/junction`；内核在 `/usr/local/lib/junction/kernels/<内核>/<版本>/`，`current` 链接指向当前版本 |
| 数据目录 | `./data` 挂载到 `/data` | `/var/lib/junction` |
| 配置（环境变量） | compose `environment` | `/etc/junction/junction.env` |
| 服务用户 | 固定 uid 10010 | 系统用户 `junction`（uid 由安装时分配） |
| 控制内核 | `s6-svc -h / -r` | systemd D-Bus（`ReloadUnit` / `RestartUnit`），polkit 只授权 `junction` 用户操作 `junction-kernel.service` |
| 升级 Junction 本身 | 改镜像版本重建容器 | 重新运行安装脚本（指定新版本），保留数据 |
| 升级内核 | 网页在线更新（[内核在线更新](kernels.md)） | 网页在线更新（[内核在线更新](kernels.md)） |
| 卸载 | 删除容器 | `uninstall.sh`：停服务、删除程序和 unit、恢复 sysctl / resolved 设置；数据目录默认保留 |

两种模式使用同一份数据目录结构（`manager/`、`mihomo/`、`singbox/`、`kernel.active`），数据目录可以直接拷贝迁移。

## docker 模式

```yaml
services:
  junction:
    image: ghcr.io/jinglu99/junction:latest   # manager + 默认版本的 mihomo、sing-box + s6-overlay；测试版用 pre-release（D44）
    restart: unless-stopped
    network_mode: host                     # 不加 NET_ADMIN、不挂 /dev/net/tun：docker 模式不建 TUN（D43）
    volumes: ["./data:/data"]              # 与 native 的 /var/lib/junction 结构相同；内核版本放在 /data/kernels（root 所有）
    environment:
      LISTEN_ADDR: ${LAN_IP}:8080          # 管理端口，只绑局域网
      PUBLIC_LISTEN_ADDR: ""               # 订阅端口，只提供 /sub/:token；留空即不监听
      JUNCTION_ADMIN_PASSWORD: ...         # 设置时每次启动按它重设管理密码，设好后可删
      TZ: Asia/Shanghai                    # 自动更新的空闲时段按这个时区
```

完整示例见 `deploy/docker/docker-compose.yml`。镜像私有，拉取前先 `docker login ghcr.io`（D44）。

| s6 服务 | 类型 | 说明 |
|---|---|---|
| `init-config` | oneshot，root | 数据目录属主改为 10010（`/data/kernels` 除外，保持 root）；首次启动把镜像自带的内核放进 `/data/kernels`；用 `s6-svperms` 把 `kernel`、`kernel-update` 的控制权只开放给 10010 组；按 `JUNCTION_ADMIN_PASSWORD` 设密码；再以 10010 执行 `junction init`（库为空时生成 secret、默认设置 + `MATCH,DIRECT`，记为 Revision #1；配置文件丢失时按已应用版本重写；已应用版本开着 TUN 时报错，容器退出） |
| `kernel` | longrun，root | 读 `kernel.active`，exec 对应内核；finish 脚本记异常退出后被自动拉起的次数 |
| `manager` | longrun，uid 10010 | 网页与 API；`s6-svc -h` 重载、`s6-svc -r` 重启 / 切换 |
| `kernel-update` | longrun，root，平时不运行 | 内核更新服务：管理服务写好请求文件后 `s6-svc -o` 让它跑一次，执行 `junction kernel-update <实例>`（D48） |

内核服务的状态由 `s6-svstat` 对应到与 systemd 相同的说法（D48），看门狗和页面不区分部署方式。

## native 模式

支持使用 systemd 的发行版（Debian 12+、Ubuntu 22.04+、Armbian 等），架构 amd64 / arm64 / armv7。OpenWrt（procd）不在范围内。

**systemd unit**

| unit | 类型 | 说明 |
|---|---|---|
| `junction-init.service` | oneshot，`RemainAfterExit=yes`，用户 junction | `junction init`，同 docker 的 `init-config` |
| `junction-kernel.service` | simple，root，`Requires=` / `After=junction-init.service`，`Restart=always` | `ExecStart=/usr/local/lib/junction/kernel-run`（读 `kernel.active` 后 exec 对应内核）；`ExecReload=/bin/kill -HUP $MAINPID` |
| `junction.service` | simple，用户 junction，`After=junction-init.service`，`Restart=always` | `junction serve`；`EnvironmentFile=/etc/junction/junction.env` |
| `junction-kernel-update@.service` | oneshot，root，模板 unit（实例参数为“内核-版本[-下载方式]”） | `junction kernel-update %i`：以 root 下载、校验、安装内核版本（[内核在线更新](kernels.md)）；由管理服务按需启动。只能写内核目录、内核的数据子目录和报告目录，其余位置只读；结果写到 `/run/junction/update/<实例>.json` |

- 内核服务与管理服务互不依赖运行状态：`junction-kernel.service` 不 `Requires` 管理服务，管理服务崩溃或停止不影响内核。
- **polkit 规则**（`/etc/polkit-1/rules.d/50-junction.rules`）：只允许用户 `junction` 对 `junction-kernel.service` 执行 start / stop / restart / reload，以及启动 `junction-kernel-update@*.service`，不授予其他权限。
- 也可以不用 polkit，改为 sudoers 只放行 `systemctl reload|restart junction-kernel`；安装脚本默认用 polkit，没有 polkit 的系统退回 sudoers。

**安装脚本 `install.sh`**

1. 检查 systemd、架构、nftables、`/dev/net/tun`。
2. 下载发行包（含 `junction` 和默认版本的 mihomo、sing-box），校验 sha256 后安装到上述位置；之后的内核版本由网页在线更新。
3. 创建系统用户 `junction` 和数据目录（属主 junction，权限 700）。
4. 生成 `/etc/junction/junction.env`（交互填写或参数传入局域网地址）。
5. 宿主机准备：`ip_forward`、释放 53 端口（关闭 resolved stub）；修改前记录原值，供卸载时恢复。
6. 安装 unit 和 polkit 规则（没有 polkit 时安装 sudoers 规则，管理服务的 D-Bus 调用被拒时自动改用 `sudo -n systemctl`），`systemctl enable --now`。
7. 再次运行即为升级：只替换程序、重启管理服务，不重启内核。

**exclude-uid 的取值**：native 模式下服务用户的 uid 由系统分配，不能写死 10010。渲染配置时由管理服务把**自身运行的 uid** 自动加入 TUN 的 `exclude-uid`（docker 下同样如此，就是 10010），这一项不在页面上开放修改，避免误删导致预检和出口探测被二次代理。

## 宿主机准备（两种模式都需要）

- `net.ipv4.ip_forward=1`；
- 关闭 systemd-resolved 的 stub 监听（释放 53）；
- 数据目录属主为服务用户；
- 内核支持 nftables（auto-redirect 依赖）。

native 模式由 `install.sh` 完成。docker 模式不建 TUN、不做透明代理，以上几项都不需要（D43）；数据目录属主由容器的 `init-config` 处理，没有宿主机脚本（D48）。

## 要点

- **管理服务的流量必须绕开 TUN**：订阅直连预检、出口探测如果进了 TUN 会被分流或二次代理。manager 以独立的服务用户运行（docker 下 uid 10010，native 下为用户 junction），渲染时自动把自身 uid 加入 TUN 的 `exclude-uid`；需要走代理的请求显式发到 `127.0.0.1:7890`。
- **设备接入**：设备上手动填网关和 DNS 为小主机 IP，或主路由按设备下发 DHCP 选项。恢复：改回主路由。
- **IPv6**：内核不返回 AAAA；主路由开着 IPv6 时设备仍可能经主路由 IPv6 出去，建议在指定设备或主路由关闭 IPv6，页面提示。
- **热加载与 TUN**：`tun` 段不变时热加载不应重建网卡（待实测）；`tun` 段变化会短暂断网，页面提示。
- 开发调试可把 `tun.enable` 设为 false，退回代理端口模式。
