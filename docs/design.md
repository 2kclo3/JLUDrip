# JLUDrip 设计

## 目标

JLUDrip 是单用途、无界面、非 root 的 JLU.PC DrCOM D 版 UDP 客户端。它只向显式配置的认证服务器发送认证和心跳数据，由 systemd 管理生命周期，适合在 x86_64 Pop!_OS / Ubuntu 无头主机长期运行。

非目标包括 802.1x、PPPoE、raw socket、账号共享、设备限制绕过、Web/GUI 管理、内置 daemon、PID 文件和任意脚本执行。

## 建议目录结构

第一阶段只创建文档。下一阶段可按以下结构逐步落地：

```text
JLUDrip/
  cmd/
    jludrip/             # 参数解析、信号处理、进程入口
  internal/
    config/              # 配置加载、默认值、校验、敏感字段遮盖
    netinfo/             # 接口、IPv4、MAC、路由选择
    netstate/            # NetworkManager SSID 检测与可 mock 网络状态
    protocol/            # 纯包编码/解码、摘要和校验算法
    session/             # Challenge/Login/Heartbeat/Logout 状态机
    retry/               # 退避、抖动、错误分类
    logging/             # 结构化且脱敏的日志辅助
  testdata/              # 人工构造的无真实凭据协议向量
  packaging/
    systemd/             # unit 模板
    NetworkManager/      # dispatcher hook 模板
    system-sleep/        # sleep hook 模板
  docs/
```

`internal/protocol` 不负责网络重试，`internal/session` 不自行读取系统配置，`cmd` 不包含协议细节。这样可以用纯单元测试验证字节布局，而不需要真实账号或网络。

## 配置模型

建议使用单一、只读配置文件，例如 `/etc/jludrip/config.toml`。启动时完整校验，运行中不隐式扫描其他目录。

普通用户入口是 `jludrip setup`。setup 使用当前 validated profile 写出完整 TOML 配置，用户只需要输入 JLU username 和 password；server、port、target SSID、interface、bind_ip、mac、heartbeat、reconnect 和 profile 常量由程序检测或默认生成。现有完整配置文件继续兼容，适合高级用户审查和手动调整。

| 字段 | 必需性 | 自动检测 | 设计建议 |
| --- | --- | --- | --- |
| `server` | 必须 | 不自动发现 | 可写域名或 IPv4；只连接此值解析出的地址 |
| `port` | 可默认 | 否 | 默认 `61440`，范围 `1..65535` |
| `username` | 必须 | 否 | 禁止写入日志 |
| `password` | 必须 | 否 | 禁止写入日志；配置文件权限必须严格 |
| `interface` | 必须 | 否 | 必须显式配置，禁止随机或按枚举顺序选择网卡 |
| `target_ssid` | 可默认 | 否 | 默认 `JLU.PC`；长期运行只在该 SSID 下发送 DrCOM 包 |
| `bind_ip` | 可选 | 可以 | 默认从 `interface` 的活动 IPv4 获取；显式值必须属于该接口 |
| `mac` | 条件必需 | 可以 | 默认读取 `interface` 硬件地址；若账号绑定记录不同则由用户显式配置，绝不猜测或轮换 |
| `hostname` | 可选 | 否 | 按协议字节上限校验，超长时报错而非截断 |
| `os_info` | 可选 | 否 | 不把任意本机信息塞入固定协议区 |
| `heartbeat_interval` | 可默认 | 否 | 默认 `20s`；设置合理下限，避免压测服务器 |
| `reconnect.initial_delay` | 可默认 | 否 | 默认 `1s`，不得小于 `100ms` |
| `reconnect.max_delay` | 可默认 | 否 | 默认 `60s`，不得小于 initial delay |
| `reconnect.multiplier` | 可默认 | 否 | 默认 `2.0` |
| `reconnect.jitter` | 可默认 | 否 | 默认 `0.2` |

`target_ssid` 必须是 1..32 字节且不含控制字符。空值不用于真实部署；默认值为 `JLU.PC`，这是长期运行时避免在家庭 Wi-Fi、热点或其他实验室网络上访问认证服务器的保护。`[profile]` 当前支持且只支持：`name`、`challenge_version`、`auth_version`、`adapter_num`、`control_check`、`ip_dog`、`initial_keepalive_version`、`bind_local_port`、`local_port`。默认组合已在当前环境完成受控验证；任何常量或源端口模式改动都会回到 unverified。配置解析采用严格模式，任何其他字段都会以完整 dotted name、文件、行号和列号报错。

TOML 双引号 basic string 与单引号 literal string 均受支持。解析错误不得回显源文件行内容，以免把 username 或 password 带入终端和日志。

自动检测失败必须明确报错，不能退回随机接口、随机 MAC 或 `0.0.0.0` 后继续认证。`bind_ip` 和协议中的 client IP 是不同概念：前者选择本地 socket，后者优先采用 challenge 响应。

## 兼容 Profile

由于参考实现常量冲突，协议常量不应散落在代码中。建议内部定义一个 JLU profile，集中管理：

- challenge version byte
- control check
- adapter number
- auth version
- login 固定 OS/客户端标识区
- keepalive 初始版本
- keep40 extra 策略
- checksum/CRC 字节序

第一版只提供一个经当前 JLU.PC 实测的 profile。不要通过自动轮询多个 profile 来规避服务端策略；只有在明确协议升级兼容需求下，才允许用户显式选择受支持 profile。

## 网络与会话状态

建议状态：

```text
Starting -> WaitingForNetwork -> WaitingForTargetSSID -> Challenging -> LoggingIn -> Online
Online -> Reconnecting -> WaitingForNetwork/Challenging
Any -> Stopping -> BestEffortLogout -> Stopped
```

关键约束：

- 一个进程只维护一个 UDP socket 和一个活动会话。
- 每次 Challenge/Login 之前必须确认接口存在、接口 up、有 IPv4，且当前 SSID 等于 `target_ssid`。
- SSID 不匹配或无法获取时进入 `WaitingForTargetSSID`，不解析认证服务器、不创建 UDP transport、不发送认证包。
- 在线后若 SSID 离开目标值，停止心跳、取消当前 session、清理会话材料，并进入 `WaitingForTargetSSID`。
- 每个会话拥有独立的 salt、`md5a`、`tail1`、`tail2`、keepalive version 和序号。
- socket 重建、接口地址变化或重新登录时，旧会话材料全部清零或丢弃。
- 所有网络操作都有 deadline，并响应 `context.Context` 取消。
- 接收数据报必须验证来源、最小长度、消息类型和当前状态。
- 正常停止最多等待一个短超时执行 logout，不影响 systemd 停止进程。

## 错误分类

- `ConfigError`：字段缺失、格式错误、接口不存在、MAC/IP 不匹配本机配置。启动失败。
- `auth_reject` / `CredentialOrPolicyError`：密码错误、账号冻结、IP/MAC 绑定拒绝、客户端版本拒绝。长期 `run` 进入 `waiting_for_valid_credentials`，等待 SIGHUP、`systemctl reload` 或低频配置文件变更检查；`--once` 明确返回错误。
- `TransientNetworkError`：超时、网络不可达、DNS 暂时失败、接口未就绪。内部退避重连。
- `ProtocolError`：短包、未知响应、状态不一致。有限重试后重建会话。
- `InternalError`：不变量破坏。退出，由 systemd 拉起并保留可诊断日志。

## 稳定运行策略

- 心跳周期由单一计时器驱动，不累积 goroutine。
- 连续心跳失败阈值建议默认为 3；达到阈值后完整重登。
- 退避使用单调时钟和抖动，并可被网络恢复事件提前唤醒。
- DNS 在每次新会话前重新解析；会话中固定使用已验证端点，避免响应来源漂移。
- DNS 解析位于 SSID gating 之后；非目标 SSID 下不会为了认证流程访问校园认证端点。
- 账号/密码被拒绝后不继续认证请求；只有配置 reload 或配置文件确实变更后才重新尝试。
- `run` 捕获 SIGHUP 并重新读取配置。新配置合法时清理旧会话并重新认证；新配置非法时输出脱敏 `config_reload_failed` 并保留安全状态。
- 配置文件变更兜底检查为低频轮询，避免 busy-loop；等待 SSID、等待网络、等待有效凭据和 D-Bus 失败路径均有明确 sleep/backoff。
- NetworkManager dispatcher 与 system sleep hook 只负责 `try-restart` systemd 服务，不传递凭据。
- systemd 使用 `Restart=always` 处理崩溃或进程退出；常规断线优先由程序内部恢复。
- 记录状态变化、错误类别、重试次数和延迟，不记录凭据、完整包或会话 token。

## 测试设计

- 表驱动单元测试：MD5 拼接、ROR、checksum、CRC、各包长度和字段偏移。
- 解码健壮性测试：短包、错误类型、错误来源、超长数据报。
- 状态机测试：超时、错误码分类、连续心跳失败、取消和 logout 超时。
- 模糊测试：所有响应解析器，确保不 panic、不越界。
- 集成测试：本地 UDP 假服务器和完全合成的数据；不保存真实抓包。
- 现场测试：只在用户授权账号和设备上进行，结果只记录字段结论和脱敏摘要。

## 第三阶段实现状态

当前已实现可取消的普通 IPv4 UDP transport、指数退避、串行 session 状态机和仅监听 `127.0.0.1` 随机端口的合成 fake server。

- transport 为每次读写同时设置内部 deadline 和 context deadline，并返回数据报来源地址。
- session 在每次重新认证前清空 salt、摘要、tail、keepalive version 和序号等旧材料。
- 心跳连续失败达到阈值后进入 `Reconnecting`，退避后重新 Challenge/Login。
- context 取消后进入 `Stopping`，仅在已有活动会话时执行短超时 best-effort logout。
- fake server 只验证请求类型顺序与长度，不保存或输出认证字段内容。

这些测试只验证项目内部状态机、取消和边界处理。当前环境的 profile 状态来自用户提供的受控现场 probe 脱敏结果，不来自 fake server。

## 受控 Probe 实现状态

`internal/probe` 在 session 长期运行路径之外提供一次性验证流程。CLI 必须显式选择阶段并为非 localhost 目标提供确认开关；probe 只使用配置中的单一 profile 和服务端端点。请求总数、总时限、I/O 时限及心跳轮数均有硬上限，清理型 logout 也是有界 best-effort 操作。

结果模型只保存脱敏网络标识、响应类型、响应长度、耗时、错误类别和有限观察结论，不保存原始报文或会话材料。真实 UDP transport 可由 probe 使用，但自动测试仍只连接 localhost fake server。该实现用于验证当前 profile，不会自动搜索替代常量。

## 正式 Run 模式

`jludrip run` 使用同一 session 状态机长期执行 Challenge、Login、Heartbeat 和失败重连。SIGINT/SIGTERM 或 `--max-runtime` 取消 context 后执行有界 best-effort logout。`--once` 将心跳轮数限制为一轮，适合部署前短时确认；默认值 `0` 表示长期运行。

启动阶段的接口或 DHCP 未就绪会使用配置退避等待；目标 SSID 不匹配或未知时使用低频轮询等待，不触发认证重试。切回 `JLU.PC` 后下一轮轮询进入 Challenge。源端口绑定冲突和配置错误明确退出。运行中连续三轮心跳失败会清空会话材料并重新检查 SSID 后重新认证。程序不 daemonize、不写 PID 文件、不执行 shell，systemd 只管理前台进程生命周期。

默认日志只记录状态变化和恢复事件，成功 heartbeat 不写日志。`--log-heartbeats` 开启后默认每 100 个成功 heartbeat 记录一条 summary，字段包括 `round`、`successful`、`failed`、`keep40_extra_count`、`last_duration_ms` 和 `summary_interval`；`--heartbeat-log-every 1` 可用于短时逐轮调试。失败时无论是否开启成功摘要，都会立即记录 `attempt`、`successful_round`、`error_class`、`consecutive_failures` 和 `next_action`；达到阈值时额外记录 `reauthenticating reason=heartbeat_failure`。这些日志不包含原始包、salt、md5a、tail、完整 IP/MAC、完整用户名或密码。

## Target SSID Gating

Linux/Pop!_OS 下通过 NetworkManager 系统 D-Bus 查询指定 interface 的当前 Wi-Fi SSID。实现不调用 `nmcli`、`iwgetid`、`iw` 或 shell，也不需要 root。若 D-Bus 或 NetworkManager 不可用，真实 `run` 默认保守等待并记录 `ssid_unknown`，不会发送认证包；自动测试通过 mock checker 覆盖匹配、非匹配和未知状态。等待目标 SSID 的轮询间隔为 5 秒，日志仍按 60 秒限频。

允许日志输出目标 SSID `JLU.PC`，因为它是公开校园网名称。非目标 SSID 只显示为 `<not-target>` 或错误类别，不记录真实名称。`inspect-net` 使用 `ssid_match=true|false|unknown` 和 `current_ssid_redacted=<target>|<not-target>|<unknown>` 表达状态。

## Setup 模式

`jludrip setup` 是交互式一次性配置工具。它通过 NetworkManager D-Bus 列出 Wi-Fi interface，优先选择当前连接到 `target_ssid` 的接口；若只有一个 Wi-Fi 接口则使用它，若多个候选则让用户按编号选择。非目标 SSID 的真实名称不会显示。

setup 写完整 `/etc/jludrip/config.toml`，权限 `0600`。若已有配置，默认不覆盖，除非用户确认或传入 `--force`。密码使用终端无回显读取；不支持命令行参数或环境变量传密码。

setup 可在用户确认后运行受控 `probe full --heartbeat-rounds 3` 与 `run --once`。当前不在 `JLU.PC` 时，默认拒绝发 probe 包；`--no-probe` 可只写配置和做静态/本机网络检查。systemd 启用默认询问，`--enable-service` 才自动执行固定的 user/unit/systemctl 操作。

`setup --update-credentials` 读取现有配置，只替换 username/password 并保留已验证的接口、SSID、profile、重连和心跳参数。写入使用同目录临时文件、`0600` 权限和原子 rename；可通过 `--reload-service` 请求 systemd reload，使运行中的 `run` 收到 SIGHUP 后重新认证。
