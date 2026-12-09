# DNS

## 设置项

| 设置 | 默认值 | 说明 |
|---|---|---|
| 监听 | `0.0.0.0:53` | 设备把 DNS 指向小主机 |
| 模式 | fake-ip | 可选 redir-host |
| 防 DNS 泄漏 | 开 | 非国内域名经代理查询默认 DNS（mihomo `respect-rules`） |
| 默认 DNS | Cloudflare / Google DoH | 国内域名以外的查询 |
| 国内域名判定 | `geosite-cn`、`private` | 引用域名类规则集（远程或手动均可） |
| 国内 DNS | 阿里 / 腾讯 DoH | 国内域名直连查询（`nameserver-policy`） |
| 国内返回真实 IP | 开（仅 fake-ip） | 国内域名加入 `fake-ip-filter` |
| 基础 DNS | `223.5.5.5`、`119.29.29.29` | 解析节点和 DoH 自身域名，必须是 IP，或 `system` 跟随系统 DNS（D56） |
| fake-ip 排除 | `+.lan`、`+.local` | 始终返回真实 IP |

## 防泄漏

- **内核自己泄漏**：为匹配 IP 规则解析境外域名时用了国内 DNS → 开启防泄漏后非国内域名经代理查境外 DoH。
- **设备绕过**：53 端口由 TUN `dns-hijack` 劫持；DoT（853）由预置规则拒绝；浏览器自带 DoH 会走代理但绕过 fake-ip，建议关闭；IPv6 DNS 见[native 模式](deployment.md)。
- sing-box 对应：DNS 规则 `rule_set` 命中国内域名 → 国内服务器（开启真实 IP 时排在 fakeip 规则之前），`final` 为境外服务器并 `detour` 到代理分组。
- `system` 由内核读取系统当前的 DNS（桌面版在公司网络里就是公司 DNS），用于解析只有内网 DNS 认识的代理服务器域名；默认 DNS、国内 DNS 也可以填 `system`。
- 校验：默认 DNS、基础 DNS 不能为空；基础 DNS 必须是 IP 或 `system`；国内域名判定引用的规则集必须存在且不是 ipcidr 类；被引用的规则集不能删除。
