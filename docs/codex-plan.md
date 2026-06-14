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

状态：**已完成（仅本地合成测试）**。

已完成内容：

- 可取消、带 deadline、保留来源地址的普通 UDP transport。
- 可重置且可注入随机源的指数退避。
- Challenge -> Login -> Online、周期心跳、失败阈值和重连状态机。
- context 取消与短超时 best-effort logout。
- localhost fake server：正常、登录拒绝、challenge 超时、login 短包、心跳失败、错误来源、取消和 logout 超时。
- race 测试验证状态查询、统计和退出路径；合成测试不确认任何真实协议常量。

## 阶段 4：受控现场实测准备

状态：**已完成实现（尚未访问真实 JLU.PC 服务）**。

本阶段不是公开发布，也不应直接开启长期无人值守认证。已实现一个显式、一次性、可审计的现场测试模式：

- 必须由用户明确提供配置和启用开关，默认 CLI 仍不发真实认证包。
- 每次测试限定单次 Challenge/Login/少量心跳/Logout，并设置总超时和请求次数上限。
- 只记录脱敏状态、响应类型、长度和结论，不记录完整数据包或会话材料。
- 每次只验证一个待确认项，避免自动轮询 MAC、IP 或多个 profile。
- 先验证服务端端点、源端口和响应结构，再验证心跳及恢复行为。
- 现场结果经人工审查后再更新 profile；本地 fake server 通过不能把常量标记为 confirmed。

具体完成内容：

- `jludrip probe` 的 challenge/login/heartbeat/logout/full 手动阶段选择。
- 非 localhost 目标的显式真实网络确认，以及 DNS 前置拒绝路径。
- 请求数、总时限、I/O 时限和心跳轮数硬上限。
- 单一配置 profile、确定性源端口绑定和无自动回退策略。
- 脱敏文本/JSON 结果；不保留原始报文或会话材料。
- localhost fake server 覆盖 challenge、login、full、超时、登录拒绝和 logout 超时。

## 阶段 5：受控现场实测

状态：**已完成当前环境验证**。

用户已在本人授权的 Pop!_OS 目标机和 JLU.PC 网络中完成 challenge、login、1 轮与 3 轮 full probe。仅提供并记录了脱敏类型、长度、请求数和成功状态，没有保存原始包或会话材料。当前精确 profile 标记为 `validated on current environment`，任何常量或源端口模式修改都会回到 unverified。

完成步骤：

1. 先运行 `check-config` 与 `inspect-net`，人工确认接口和遮盖后的网络选择。
2. 执行 `probe --stage challenge --confirm-real-network`，核对响应类型和长度结论。
3. challenge 成功后手动执行 `stage=login`；确认无策略拒绝后再执行单轮 `stage=full`。
4. 人工审查脱敏输出，只把结论写入协议文档，不提交原始输出或任何敏感材料。
5. 将实测通过的唯一环境记录为 “validated on current environment”，未验证字段继续保持 unverified。

## 阶段 6：Linux 集成与正式 Run

- 增加纯 Go linux/amd64 构建和 CI。
- 编写 systemd unit、专用用户安装说明和加固选项。
- 编写 NetworkManager dispatcher 与 system sleep hook。
- 验证程序不 daemonize、不写 PID、不需要 root/capability。

完成标准：静态单二进制可在 x86_64 Pop!_OS 以低权限用户运行，并能由 systemd 管理。

状态：**已完成实现，待目标机长期稳定性验收**。

- `jludrip run` 前台长期模式、SIGINT/SIGTERM、`--once`、`--max-runtime`、JSON 日志。
- systemd hardened unit、可选 NetworkManager dispatcher 和 system sleep hook。
- 默认不启动、不写配置、不执行 probe 的安装器，以及保留配置的卸载器。
- localhost fake server 与 race 测试覆盖一次运行、取消、logout、重连和策略拒绝。

## 下一阶段：现场稳定性验证

- 验证正常登录、心跳和注销。
- 验证开机、进程重启、Wi-Fi 断开/恢复、DHCP 变化、挂起/恢复。
- 进行至少 24 小时稳定性观察，检查内存、goroutine、重连频率和 journald 日志。
- 确认失败时无凭据或完整包泄露。

完成标准：所有恢复场景自动回到 Online，策略错误不会产生高频请求。

下一项工作是在当前已验证环境中完成 `run --once`、systemd 启停、Wi-Fi 断开恢复、DHCP 变化、挂起恢复和至少 24 小时稳定性观察。当前环境验证不应被描述为永久通用兼容性。

## 阶段 7：Target SSID Gating

状态：**已完成实现，待目标机长期观察**。

本阶段修复长期运行前的网络环境保护问题：当目标机临时连接家庭 Wi-Fi、热点或其他非目标网络时，JLUDrip 不应只因为接口 up 且有 IPv4 就继续尝试访问认证服务器。

已完成内容：

- 新增顶层 `target_ssid`，默认 `JLU.PC`，并在配置校验中限制长度和控制字符。
- 新增可 mock 的 SSID checker，并在 Linux/Pop!_OS 下通过 NetworkManager 系统 D-Bus 查询指定接口 SSID；不调用外部命令或 shell。
- `run` 在 Challenge/Login 前检查接口 up、IPv4 和目标 SSID；非目标或未知时进入 `waiting_for_target_ssid`，不解析认证服务器、不创建认证 UDP socket、不发送 DrCOM 包。
- 在线后若 SSID 离开目标值，停止心跳、取消当前 session、清理材料，并进入目标 SSID 等待。
- `probe` 默认遵守同样 gating；`--skip-ssid-check` 仅作为 fake server/开发测试选项。
- `inspect-net` 输出 `ssid_match` 与 `current_ssid_redacted`，不输出非目标 SSID 名称。
- NetworkManager dispatcher 仍只做服务重启触发，不能替代 run 内部 SSID 自检。

下一项工作是在目标机上验证：JLU.PC 下正常认证；切到其他 Wi-Fi 后无认证请求且日志不泄露 SSID；切回 JLU.PC 后自动恢复。

## 阶段 8：脱敏 Heartbeat 可观测性

状态：**已完成实现，待目标机长期观察**。

本阶段补充长期运行诊断能力，但默认保持安静：

- 新增 `jludrip run --log-heartbeats`，显式开启成功 heartbeat 摘要；默认每 100 个成功 heartbeat 输出一条 summary。
- 新增 `--heartbeat-log-every N`，其中 `N=1` 可用于短时逐轮调试，`N=0` 非法。
- JSON 模式可组合 `--json-log --log-heartbeats`，字段稳定且仍然脱敏。
- 成功 summary 仅包含 round、successful、failed、keep40_extra_count、last_duration_ms 和 summary_interval。
- 失败日志不受 `--log-heartbeats` 或 summary 间隔限制，立即包含 attempt、successful_round、error_class、consecutive_failures 和 next_action；达到阈值时记录 `reauthenticating reason=heartbeat_failure`。
- SSID 不匹配或未知时不输出 heartbeat ok/failed，也不发送认证包。
- 自动测试覆盖成功、连续轮次、失败重试、阈值重认证、JSON 字段和敏感字段缺失。

下一项工作是在已验证目标机上短时开启 `--log-heartbeats --heartbeat-log-every 1`，确认逐轮调试仍可用；长期 systemd 模式保持默认安静或使用 100 轮 summary。

## 阶段 9：开箱即用 Setup

状态：**已完成实现，待目标机实测**。

本阶段把开发者手写 TOML 的流程前移为交互式配置：

- 新增 `jludrip setup`，默认写 `/etc/jludrip/config.toml`，现有完整配置继续兼容。
- setup 只要求用户输入 JLU username/password，其余字段由默认 validated profile 和 NetworkManager/interface 检测生成。
- 密码使用终端无回显输入，不支持命令行参数或环境变量；输出和错误不回显密码。
- 自动检测当前连接到 `JLU.PC` 的 Wi-Fi interface；多个候选时提示选择，不输出非目标 SSID 名称。
- 已有配置默认不覆盖，`--force` 才跳过覆盖确认。
- 当前不在目标 SSID 时默认不发 probe 包；`--no-probe` 只写配置并做静态/本机网络检查。
- systemd 启用默认询问，`--enable-service` 可显式启用；unit 不包含凭据。
- 安装脚本新增 `--interactive`，可安装后进入 setup。

下一项工作是在 Pop!_OS 目标机上从干净安装路径验证：安装二进制、连接 JLU.PC、运行 `sudo jludrip setup`、确认 probe/run once、再选择是否启用 systemd。

## 阶段 10：凭据错误、Reload 与 Busy-Loop 防护

状态：**已完成实现，待目标机 systemd reload 实测**。

本阶段强化普通用户长期运行场景：

- 登录拒绝现在明确归类为 `auth_reject`，`probe` 输出失败状态和脱敏错误类别。
- `run` 遇到账号/密码拒绝后进入 `waiting_for_valid_credentials`，不进入 online，不继续高频认证，也不依赖 systemd 重启。
- 新增 SIGHUP reload：`systemctl reload jludrip.service` 会让 `run` 重新读取配置，合法时清理旧 session 并重新认证。
- 新增低频配置文件 mtime/size 检查作为 reload 兜底；等待目标 SSID、网络、凭据和配置 reload 均有 sleep/backoff，避免 busy-loop。
- `setup --update-credentials` 只更新 username/password，保留已验证字段，并可通过 `--reload-service` 请求服务 reload。
- systemd unit 新增 `ExecReload=/bin/kill -HUP $MAINPID`，仍不包含 username/password。

下一项工作是在目标机上验证错误密码进入等待状态、`sudo jludrip setup --update-credentials --reload-service` 后恢复认证，以及 journald 中没有敏感字段或高频日志刷屏。

## 阶段 11：长期日志降噪

状态：**已完成实现，待目标机观察**。

- `waiting_for_target_ssid` 轮询从 3 秒调整为 5 秒，日志仍 60 秒限频。
- 默认 `run` 和 systemd unit 不输出成功 heartbeat。
- `--log-heartbeats` 默认每 100 个成功 heartbeat 输出一条 `heartbeat summary`。
- `--heartbeat-log-every 1` 保留逐轮调试能力；`0` 会报参数错误。
- heartbeat 失败、阈值重认证、auth reject、config reload 和 SSID 状态变化仍即时输出。
- 文档明确 JLUDrip 不写自管理日志文件，systemd 下交给 journald 滚动；不建议长期 `tee -a` 到普通文件。

下一项工作是在目标机上以默认 systemd unit 观察 journald 写入频率，并仅在排障时短期开启 heartbeat summary。
