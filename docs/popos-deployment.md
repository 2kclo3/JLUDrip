# Pop!_OS / Ubuntu 部署设计

> 当前默认 profile 已在用户本人授权的当前 Pop!_OS/JLU.PC 环境完成受控 full probe。只有完成同等验证后才应启用长期 `run` 服务；该结论不保证其他设备、校区或未来服务端版本兼容。

## 构建目标

开发机为 Apple Silicon macOS，运行机为 x86_64 Pop!_OS。Go 实现必须保持纯 Go，不引入 CGO 依赖。

交叉编译命令：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags='-s -w' -o dist/jludrip ./cmd/jludrip
```

如需可复现版本信息，应通过 `-ldflags` 注入不含用户名、主机名和本地路径的版本/提交号。`-trimpath` 防止开发机路径进入二进制。

在 Linux 目标机验证：

```bash
file /usr/local/bin/jludrip
ldd /usr/local/bin/jludrip
/usr/local/bin/jludrip --version
```

预期为 x86-64 ELF；`ldd` 应报告非动态可执行文件。最终发布同时提供 SHA-256 校验值。不能只在 macOS 上构建成功就视为可部署，至少需要 linux/amd64 CI 和目标机冒烟测试。

## 文件布局

建议：

```text
/usr/local/bin/jludrip
/etc/jludrip/config.toml
/etc/systemd/system/jludrip.service
/etc/NetworkManager/dispatcher.d/90-jludrip
/usr/lib/systemd/system-sleep/jludrip
```

二进制由 root 安装但不可由服务用户修改。配置权限为 `0600`，不得将密码放入 unit、hook 或命令行。

## 专用用户

创建无登录 shell、无 home 的系统用户，例如 `jludrip`。该用户只需：

- 读取受限配置文件。
- 读取网络接口的公开属性。
- 创建普通 IPv4 UDP socket。

不加入 `sudo`、`adm`、`netdev` 等额外组，不授予 capability。普通用户绑定 UDP `61440` 不需要 root，因为端口高于 1024。

## 安装步骤

推荐普通用户路径：

```bash
sudo install -m 0755 jludrip-linux-amd64 /usr/local/bin/jludrip
sudo jludrip setup
```

`setup` 会自动检测 JLU.PC Wi-Fi interface，询问 JLU username/password，写入 `/etc/jludrip/config.toml`，设置 `0600` 权限，并在用户确认后执行受控 probe 与 `run --once`。当前不在 JLU.PC 时不会发认证包；可用 `--no-probe` 只写配置。

安装器必须以 root 运行，但客户端进程不使用 root。默认安装不会创建配置、执行 probe 或启动认证：

```bash
sudo ./scripts/install-popos.sh --binary ./dist/jludrip-linux-amd64
sudo jludrip setup
```

也可以让安装器进入交互 setup：

```bash
sudo ./scripts/install-popos.sh --binary ./dist/jludrip-linux-amd64 --interactive
```

已有 `/etc/jludrip/config.toml` 不会被覆盖。安装器只会把已有配置调整为 `jludrip:jludrip`、模式 `0600`。也可在配置准备完成后显式使用 `--start`，或在 setup 最后确认启用 systemd。

长期部署配置应包含：

```toml
interface = "YOUR_WIFI_INTERFACE"
target_ssid = "JLU.PC"
```

当目标机连接家庭 Wi-Fi、手机热点或其他非目标网络时，服务会停留在等待目标 SSID 状态，不发送 DrCOM 认证包，也不会把非目标 SSID 名称写入日志。

需要观察长期心跳时，可前台临时运行：

```bash
sudo -u jludrip /usr/local/bin/jludrip run --config /etc/jludrip/config.toml --log-heartbeats
sudo -u jludrip /usr/local/bin/jludrip run --config /etc/jludrip/config.toml --json-log --log-heartbeats
sudo -u jludrip /usr/local/bin/jludrip run --config /etc/jludrip/config.toml --log-heartbeats --heartbeat-log-every 1
```

默认不打印成功 heartbeat。开启 `--log-heartbeats` 后默认每 100 个成功 heartbeat 写一条脱敏 summary；`--heartbeat-log-every 1` 只建议短时调试使用。失败、连续失败阈值、重认证、配置 reload 和 SSID 状态变化仍会立即记录。默认 unit 不包含 `--log-heartbeats`，长期运行保持安静。

卸载会保留 `/etc/jludrip`：

```bash
sudo ./scripts/uninstall-popos.sh
```

## systemd 服务

仓库中的 `packaging/systemd/jludrip.service`：

```ini
[Unit]
Description=JLU.PC DrCOM UDP authentication client
Wants=network-online.target
After=NetworkManager.service network-online.target

[Service]
Type=simple
User=jludrip
Group=jludrip
ExecStart=/usr/local/bin/jludrip run --config /etc/jludrip/config.toml
Restart=always
RestartSec=5s
TimeoutStopSec=8s
KillSignal=SIGTERM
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

[Install]
WantedBy=multi-user.target
```

`RestrictAddressFamilies` 保持最小放行：`AF_INET` 用于 DrCOM IPv4 UDP，`AF_UNIX` 用于 system D-Bus/NetworkManager，`AF_NETLINK` 用于 Linux 网络接口和地址状态读取。不要加入 `AF_PACKET`，也不要去掉地址族限制。

`Restart=always` 是进程级兜底；程序本身应在网络瞬断时留在进程内退避重连。这样不会把普通 Wi-Fi 抖动变成 systemd 高频拉起。

## NetworkManager Dispatcher

hooks 默认不安装。显式安装并指定目标接口：

```bash
sudo ./scripts/install-popos.sh --binary ./dist/jludrip-linux-amd64 \
  --with-hooks --interface YOUR_WIFI_INTERFACE
```

dispatcher hook 的职责很窄：当目标接口发生 `up`、`dhcp4-change` 或 `connectivity-change` 时，执行：

```bash
systemctl try-restart --no-block jludrip.service >/dev/null 2>&1 || true
```

对于 `down` 事件可选择停止或重启后让程序进入等待网络状态。首版建议只在接口恢复或地址变化时重启，以便重新绑定地址并清空旧会话。

hook 使用 `/etc/jludrip/interface` 中不含凭据的单行接口名，并且：

- 检查接口名是否与部署配置一致。
- 不读取配置密码，不向日志输出环境变量。
- 不承担唯一 SSID 判断责任；`run` 模式内部仍会通过 NetworkManager D-Bus 自检目标 SSID。
- 即使 hook 能从 NetworkManager 获得 SSID，也不得输出非目标 SSID 名称。
- 不调用客户端自身的 shell 子命令。
- 快速返回，不等待认证完成。

NetworkManager dispatcher 通常以 root 运行，因此脚本必须由 root 拥有且不可被普通用户写入。

## systemd Sleep Hook

挂起前网络通常不可用，强行 logout 不可靠。sleep hook 设计为：

- `pre`：可选地停止服务，给进程一个短暂的 best-effort logout 机会。
- `post`：`systemctl try-restart --no-block jludrip.service >/dev/null 2>&1 || true`，强制重新探测接口、Challenge 和 Login。

hook 同样不接触凭据。若验证发现 NetworkManager 已稳定产生恢复事件，可保留 sleep hook 作为明确的恢复兜底。

## 恢复场景

| 场景 | 恢复路径 |
| --- | --- |
| 开机 | `multi-user.target` 启动服务；等待网络后认证 |
| 进程崩溃 | systemd `Restart=always` |
| Wi-Fi 短暂丢包 | 程序心跳失败阈值 + 内部重连 |
| Wi-Fi 断开再连接 | dispatcher 重启服务，重新绑定和登录 |
| 切换到其他 Wi-Fi | 程序进入 `waiting_for_target_ssid`，不发送认证包 |
| 切回 JLU.PC | 下一轮 SSID 轮询后自动认证 |
| NetworkManager/D-Bus 暂不可用 | 保守等待，不发认证包 |
| DHCP 地址变化 | `dhcp4-change` 触发重启，旧会话作废 |
| 系统挂起恢复 | sleep hook `post` 重启服务 |
| 认证服务器暂时不可达 | 内部指数退避，不退出或紧密轮询 |
| 账号/密码错误 | 进入 `waiting_for_valid_credentials`，等待配置 reload；不高频重试 |
| 配置错误/策略拒绝 | 脱敏告警，低频等待；避免重试风暴 |

## 运维检查

日志只通过 journald 输出脱敏状态。建议检查：

```bash
systemctl status jludrip.service
journalctl -u jludrip.service -f
journalctl -u jludrip.service --since "1 hour ago"
journalctl -u jludrip.service --since today
systemctl show jludrip.service -p NRestarts
```

JLUDrip 不写自管理日志文件，也不提供 log file path。systemd 模式下 stdout/stderr 进入 journald，由 journald 负责保留和滚动。不要长期使用 `... | tee -a ~/jludrip.log`，除非你自己配置普通文件的轮转；调试结束后应停止 tee。

部署验收应覆盖开机、服务重启、Wi-Fi 断开/恢复、DHCP 变化、挂起/恢复和长时间心跳。不得通过记录完整认证包来证明成功。

若启用 `--log-heartbeats` 辅助观察，验收只应查看 `heartbeat summary`、`heartbeat failed`、`reauthenticating reason=heartbeat_failure` 等摘要字段。不要把 journald 中的配置片段、真实账号、完整网络标识或任何原始包内容提交到 issue 或仓库。

如果用户修改了校园网密码，推荐运行：

```bash
sudo jludrip setup --update-credentials --reload-service
```

该模式只询问新的 JLU username/password，保留现有 `server`、`interface`、`target_ssid`、`profile`、`reconnect` 等已验证字段。写入配置后会请求 systemd reload，服务收到 SIGHUP 后重新读取配置、清理旧会话并重新认证。高级用户手动编辑配置后也可以运行：

```bash
sudo systemctl reload jludrip.service
```

如果新配置非法，服务只输出脱敏的 `config_reload_failed`，不会把密码写入命令行、环境变量、unit 或日志。

长期运行的预期 CPU 占用很低：在线时主要是 `heartbeat_interval` 周期心跳；非目标 SSID、SSID unknown、D-Bus 暂不可用、凭据错误和配置 reload 检查都有明确 sleep/backoff 或 30-60 秒级低频轮询，不应出现 busy-loop。`waiting_for_target_ssid` 当前每 5 秒检查一次，日志仍按 60 秒限频；切回 JLU.PC 后通常在下一轮轮询进入认证。

## 目标机验证顺序

在 x86_64 Pop!_OS 目标机上先使用权限为 `0600` 的配置文件运行 `check-config` 和 `inspect-net`。确认接口、`target_ssid=JLU.PC`、`ssid_match=true`、遮盖后的绑定地址和 MAC 选择符合预期后，显式执行 `probe --stage challenge --confirm-real-network`。只有 challenge 的脱敏结构与当前环境一致时，才手动继续 `stage=login`，最后执行 `stage=full`。

full probe 成功后先运行 `run --once`，确认一轮心跳与 logout，再启用 systemd。probe 不应由 systemd 自动反复启动，也不应加入 dispatcher 或 sleep hook。失败时检查配置和单一 profile，不自动枚举替代常量。

`probe --skip-ssid-check` 仅用于 localhost fake server 或开发诊断，不应作为真实 JLU.PC 部署步骤。若真实环境下 `ssid_match=false` 或 `unknown`，应先修复 NetworkManager/接口配置，而不是跳过保护。

当前 profile 仅为 **validated on current environment**：用户本人当前目标机、账号、JLU.PC 环境和当时服务端版本。部署文档不保存原始报文或任何敏感材料。
