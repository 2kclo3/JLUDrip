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

## 文件访问

- 只读取命令行明确指定的配置文件及操作系统提供的必要网络接口信息。
- 不扫描或读取用户 home、SSH key、浏览器数据、shell 历史、密码库、云凭据等无关内容。
- 默认配置建议位于 `/etc/jludrip/config.toml`，权限 `0600`，由专用服务用户或受控管理员拥有。
- 不把配置复制到临时目录，不生成含密码的派生配置或崩溃转储。
- 测试数据必须人工构造，不提交真实账号、密码、MAC、IP、salt、tail 或抓包。

## 凭据处理

- 密码永不输出到日志、错误、指标、panic 信息或命令行参数。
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

项目不提供“打印完整包”的调试开关。协议问题应通过合成测试向量或用户在受控环境自行抓包后，仅提交脱敏结论来诊断。

## 网络访问

- 仅向 `server` 和 `port` 配置解析出的端点发送 UDP。
- 不实现备用公共服务器、发现广播、端口扫描或自动探测认证服务器。
- DNS 结果必须是 IPv4；解析失败时等待重试，不改连其他主机。
- 所有响应必须来自当前会话选定的服务端 IP 和端口。
- 对收到的额外“文件包”只做有界解析和丢弃，不写盘、不加载、不执行。
- 配置中的 `mac` 只用于本人账号的正常绑定值，不自动枚举、轮换或伪造其他地址。

## 输入与协议防护

- 启动时校验所有字段长度、编码、IP、端口、MAC 和 duration。
- 所有数据报在切片前检查长度，拒绝未知类型和不合理长度。
- UDP 读缓冲区设置上限；不按服务端声明分配任意大小内存。
- 重试有退避和上限，防止配置错误时持续冲击认证服务器。
- 解析函数不得 panic；模糊测试覆盖短包和畸形包。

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
RestrictAddressFamilies=AF_INET
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
LimitCORE=0
UMask=0077
```

程序不需要可写系统目录。dispatcher 和 sleep hook 即使由 root 触发，也只允许调用 `systemctl try-restart jludrip.service`，不得读取或拼接凭据。

