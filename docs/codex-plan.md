# 实施计划

## 阶段 0：协议实测准备

- 固化本文档中的已确认字段和待实测矩阵。
- 设计完全合成的测试向量，不导入参考仓库或真实抓包。
- 明确测试账号、设备和校园网环境均由用户本人授权。
- 验证当前 JLU profile 常量、源端口、心跳周期和 CRC。

完成标准：待实测清单得到脱敏结论，能够选定唯一首版 JLU profile。

## 阶段 1：纯协议模块

- 建立 Go module 和 `internal/protocol`。
- 实现定长字段写入、边界校验、MD5、ROR、登录 checksum 和 keepalive CRC。
- 实现 Challenge/Login/Keep38/Keep40/Logout 的纯编码与响应解析。
- 添加表驱动、短包和 fuzz 测试。

完成标准：不联网即可验证所有包长度、偏移、字节序和错误解析；测试中无真实凭据。

## 阶段 2：配置与网络选择

- 实现显式配置加载、权限提示、默认值和敏感字段遮盖。
- 实现 interface、bind IP、MAC、hostname 的确定性检测。
- 验证 `bind_ip` 属于配置接口，拒绝模糊多网卡选择。
- 只解析和连接配置指定的服务端。

完成标准：配置错误在发包前被发现；日志中看不到密码、完整用户名、MAC 或认证材料。

## 阶段 3：会话状态机

- 实现带 deadline 的 UDP transport。
- 实现 Challenge -> Login -> Heartbeat -> Reconnect。
- 实现错误分类、连续失败阈值、指数退避和抖动。
- 实现 SIGTERM/SIGINT 下的有界 best-effort logout。

完成标准：本地假服务器可覆盖成功、超时、错误码、畸形响应、断线和取消；无 goroutine 泄漏或忙循环。

## 阶段 4：Linux 集成

- 增加纯 Go linux/amd64 构建和 CI。
- 编写 systemd unit、专用用户安装说明和加固选项。
- 编写 NetworkManager dispatcher 与 system sleep hook。
- 验证程序不 daemonize、不写 PID、不需要 root/capability。

完成标准：静态单二进制可在 x86_64 Pop!_OS 以低权限用户运行，并能由 systemd 管理。

## 阶段 5：现场稳定性验证

- 验证正常登录、心跳和注销。
- 验证开机、进程重启、Wi-Fi 断开/恢复、DHCP 变化、挂起/恢复。
- 进行至少 24 小时稳定性观察，检查内存、goroutine、重连频率和 journald 日志。
- 确认失败时无凭据或完整包泄露。

完成标准：所有恢复场景自动回到 Online，策略错误不会产生高频请求。

## 下一阶段优先顺序

1. `internal/protocol` 的纯算法和包编解码。
2. `internal/config` 的校验与日志脱敏。
3. `internal/netinfo` 的接口/IP/MAC 确定性选择。
4. 本地 UDP 假服务器和状态机测试基础设施。
5. `internal/session` 的网络状态机与退避。

在协议 profile 未经现场确认前，不应先写 systemd 安装器或大规模网络循环；先把纯协议边界和测试向量做准。

