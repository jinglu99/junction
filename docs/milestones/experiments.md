# 内核行为实测与小主机复验

## 内核行为实测（本地，随对应迭代进行）

在本地对固定内核版本实测（Linux 专属行为用本地 Linux 虚拟机或容器），在下列迭代中完成，结论写回[核心机制](../design/README.md)、[待实测项与实测结论](../design/measurements.md)，必要时新增决策记录（决策 D31）。内核版本以 `deploy/kernels.lock` 为准。

- [x] T5 `-t` 指向共享目录时 geo 加载与下载（M1-I6，结论见[待实测项与实测结论](../design/measurements.md)）
- [x] T1 热加载停顿与丢连接（provider 缓存新 / 旧）（M1-I7 无订阅、M2-I2 订阅缓存场景，结论见[待实测项与实测结论](../design/measurements.md)）
- [x] T2 `tun` 段不变时热加载是否重建网卡（M1-I8，结论见[待实测项与实测结论](../design/measurements.md)）
- [x] T4 `store-selected` 在热加载 / 重启后保留选择（M1-I7）
- [ ] T6 需要重启才生效的字段清单（已测：mixed-port、TUN 开关、TUN MTU 都可热加载；其余字段随 M2 通用设置页实测）
- [x] T3 `exclude-uid` 在 native + systemd 下是否生效（M1-I14，测试机，`test/system/transparent.sh`）
- [x] T8 native 模式下 polkit 授权的 D-Bus reload / restart 可用；无 polkit 时 sudoers 退路可用（M1-I13，测试机 Ubuntu 24.04，`test/system/native-install.sh`）
- [ ] T7 sing-box SIGHUP 重载中断时长（M6）

## 小主机复验（可选，最后进行）

- [ ] 记录小主机型号、系统、CPU 架构、内核版本，确认 nftables 和 `/dev/net/tun`
- [ ] 在小主机上跑系统级脚本，结论与本地不一致时写回 [待实测项与实测结论](../design/measurements.md)
