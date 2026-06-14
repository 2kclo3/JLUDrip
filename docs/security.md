# 安全原则

## 权限与边界

JLUDrip 只完成用户本人账号的正常校园网认证。项目不得加入绕过认证、绕过设备/IP/MAC 限制、共享账号、冒充身份、逃避计费、流量转发或攻击功能。

程序：

- 不需要 root，不请求 Linux capability。
- 只使用普通 IPv4 UDP socket，不使用 raw socket。
- 不实现 802.1x、PPPoE、抓包或混杂模式。
- 不自行 daemonize，不 fork 到后台，不写 PID 文件。
- 不执行 shell、外部命令、脚本或用户提供的命令字符串。
- 不提供 GUI、Web 后台、远程控制端口或本地管理 socket。
- 运行时通过 NetworkManager D-Bus 读取指定接口当前 SSID，不调用 `nmcli`、`iw`、`iwgetid` 或 shell。

## 文件访问

- 只读取命令行明确指定的配置文件及操作系统提供的必要网络接口信息。
- 不扫描或读取用户 home、SSH key、浏览器数据、shell 历史、密码库、云凭据等无关内容。
- 默认配置建议位于 `/etc/jludrip/config.toml`，权限 `0600`，由专用服务用户或受控管理员拥有。
- 不把配置复制到临时目录，不生成含密码的派生配置或崩溃转储。
- 测试数据必须人工构造，不提交真实账号、密码、MAC、IP、salt、tail 或抓包。

## 凭据处理

- 密码永不输出到日志、错误、指标、panic 信息或命令行参数。
- `setup` 只通过交互式 stdin 读取密码；在终端上使用无回显输入，不支持通过命令行参数或环境变量传密码。
- 用户名默认也按敏感信息处理；需要诊断时只说明“已配置/未配置”，不输出值。
- 配置对象的字符串化和调试输出必须显式遮盖敏感字段。
- 不将密码放入环境变量或 systemd unit 文本。首版使用受限配置文件；后续可评估 systemd credentials。
- 密码在构造认证摘要时会短暂存在内存，这是协议需要；不额外缓存、持久化或复制。
- systemd unit 应设置 `LimitCORE=0`，避免进程内存进入 core dump。

## 日志

允许记录：

- 生命周期状态，如 starting、online、reconnecting、stopping。
- 脱敏错误类别和服务端错误码名称。
- 重试次数、退避时长、接口名、端口以及不含凭据的版本信息。

禁止记录：

- 密码、完整用户名、完整 MAC、完整认证包。
- salt、`md5a`、`tail1`、`tail2`、checksum 输入或服务端 token。
- 任何可用于离线分析凭据的报文字节串。
- 默认情况下的完整 IP；确需诊断时仅在显式安全调试模式下做部分遮盖。
- 非目标 Wi-Fi SSID 的真实名称；只允许显示 `<not-target>` 或 `ssid_unknown`。

项目不提供“打印完整包”的调试开关。协议问题应通过合成测试向量或用户在受控环境自行抓包后，仅提交脱敏结论来诊断。

## 网络访问

- 仅向 `server` 和 `port` 配置解析出的端点发送 UDP。
- 不实现备用公共服务器、发现广播、端口扫描或自动探测认证服务器。
- DNS 结果必须是 IPv4；解析失败时等待重试，不改连其他主机。
- 所有响应必须来自当前会话选定的服务端 IP 和端口。
- 对收到的额外“文件包”只做有界解析和丢弃，不写盘、不加载、不执行。
- 配置中的 `mac` 只用于本人账号的正常绑定值，不自动枚举、轮换或伪造其他地址。
- 在发送任何 DrCOM 认证包前，`run` 和默认 `probe` 必须确认当前接口 SSID 等于 `target_ssid`。非目标 SSID 或 SSID 未知时不解析认证服务器、不创建认证 UDP socket、不发送认证包。

## 输入与协议防护

- 启动时校验所有字段长度、编码、IP、端口、MAC 和 duration。
- 所有数据报在切片前检查长度，拒绝未知类型和不合理长度。
- UDP 读缓冲区设置上限；不按服务端声明分配任意大小内存。
- 重试有退避和上限，防止配置错误时持续冲击认证服务器。
- 解析函数不得 panic；模糊测试覆盖短包和畸形包。

## 本地网络测试边界

第三阶段集成测试只允许连接测试进程创建的 `127.0.0.1` 随机 UDP 端口。fake server 使用人工合成响应，不包含真实账号、MAC、IP、salt、tail 或抓包，也不会记录收到的完整请求。

自动化测试只连接 localhost fake server。正式 `run` 已启用，但只读取显式配置并只连接配置解析出的单一服务端；本阶段实现和测试没有由 Codex 访问真实 JLU.PC 服务。

## systemd 加固建议

在不影响读取配置、网络接口和 UDP 通信的前提下，部署 unit 可使用：

```ini
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_UNIX AF_NETLINK
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
LimitCORE=0
UMask=0077
```

程序不需要可写系统目录。dispatcher 和 sleep hook 即使由 root 触发，也只允许调用 `systemctl try-restart jludrip.service`，不得读取或拼接凭据。

## 受控 Probe 边界

`probe` 是一次性现场验证工具，不是正式认证服务。非 localhost 目标必须显式传入 `--confirm-real-network`，且确认检查发生在 DNS 解析、接口检查和 UDP 建连之前。默认 probe 也执行 `target_ssid` gating；`--skip-ssid-check` 只用于 localhost fake server 或明确受控的开发诊断，不建议在真实网络使用。它只使用配置中的单一 `server:port` 和单一 profile，不扫描服务器、不枚举 profile、不轮换 MAC/IP，也不在源端口冲突时自动回退。

每次 probe 同时受总请求数、总时限、单次 I/O 时限和最多三轮心跳约束。`full` 最多执行一次 Challenge/Login、有限心跳和有界 best-effort logout，不进入长期循环。JSON 与文本输出只包含响应类型、长度、耗时、错误类别和遮盖后的网络标识；不保存原始请求、原始响应或会话材料。

真实 probe 输出也应按敏感数据处理。提交 issue、文档或版本库前必须人工审查，不得包含凭据、完整网络标识、原始报文或可用于离线分析认证的信息。

## Run 与部署边界

`run` 是前台长期模式，不 daemonize、不写 PID 文件、不执行 shell，也不读取配置之外的用户文件。默认日志只包含状态、错误分类、退避时长、接口名、公开目标 SSID 和明确标注为 redacted 的网络标识。SIGINT/SIGTERM 触发 context 取消和有界 best-effort logout。

默认长期运行日志量很低：成功 heartbeat 不写日志，失败、连续失败阈值、重认证、配置 reload、auth reject 和 SSID 状态变化会立即记录。`--log-heartbeats` 是显式启用的可观测性开关，默认每 100 个成功 heartbeat 输出一条 summary；`--heartbeat-log-every 1` 仅用于短时逐轮调试。日志字段只包含轮次/尝试编号、成功/失败计数、keep40 extra 次数、耗时、失败类别、连续失败数和下一步动作。它不得输出密码、完整用户名、完整 MAC、完整 IP、原始认证包、packet hex、salt、md5a、tail1、tail2 或 session token。JSON 日志也遵守同一脱敏边界。

当设备临时连接其他 Wi-Fi、热点或无法读取 SSID 时，`run` 进入 `waiting_for_target_ssid`，不发送 DrCOM 包，也不记录当前非目标 SSID 名称。切回 `JLU.PC` 后由下一轮低频轮询恢复认证。在线后离开目标 SSID 会停止心跳并清理会话材料，最多执行有界 best-effort logout。

JLUDrip 不写自管理日志文件，不实现 log file path，也不做自己的日志滚动。systemd 下只输出 stdout/stderr，由 journald 管理保留策略。长期调试不建议使用 `tee -a ~/jludrip.log`，因为普通文件不会自动滚动。

账号或密码错误时，登录拒绝被归类为 `auth_reject`，`run` 进入 `waiting_for_valid_credentials`。该状态不继续高频认证，不退出制造 systemd restart storm，只等待 SIGHUP、`systemctl reload` 或低频配置文件变更检查。日志只提示“检查用户名和密码”，不输出完整账号、密码或服务端原始响应。

长期运行中修改校园网密码时，推荐使用：

```bash
sudo jludrip setup --update-credentials --reload-service
```

该命令只更新 username/password，保留已验证的接口、SSID、profile 和重连参数；配置通过同目录临时文件以 `0600` 权限写入后原子 rename。reload 通过 `systemctl reload jludrip.service`/SIGHUP 完成，不把密码放入命令行、环境变量或 unit。

安装脚本是管理员显式执行的部署工具，不属于客户端运行时。它不写入凭据、不覆盖已有配置、不执行 probe，且默认不启动认证。dispatcher 只读取不含凭据的 `/etc/jludrip/interface`，sleep hook 不读取任何配置；两者只调用固定的 `systemctl` 操作。

`setup` 是管理员显式执行的一次性配置工具。它写入受限配置文件，不读取用户 home、SSH key、浏览器数据或 shell history。systemd 启用步骤只执行固定命令，不把 username/password 放入 unit、Environment 或命令行。已有配置默认不覆盖。

当前 profile 的 `validated on current environment` 状态仅来自用户提供的脱敏现场结论。它不表示可以绕过认证、账号策略、IP/MAC 绑定或设备限制。修改已验证常量后状态自动回到 unverified。
