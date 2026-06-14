# JLU.PC / DrCOM D 版 UDP 协议调研

## 范围与结论等级

本文只讨论已连接 JLU.PC Wi-Fi 后的 IPv4 UDP 认证，不涉及 802.1x、PPPoE、raw socket、NAT 绕过或设备限制绕过。

结论分为三档：

- **已确认**：至少两个独立参考实现一致，且 JLU 专用实现支持该结论。
- **高可信**：实现间基本一致，但常量或边界处理仍有差异。
- **待实测**：参考实现冲突，或依赖当前校园网服务端版本。

## 传输层

- **已确认**：协议使用 IPv4 UDP；JLU 参考实现的服务端端口均为 `61440`。
- **已确认**：每次接收都必须校验来源地址与配置解析出的服务端地址，忽略其他来源的数据报。
- **当前环境已验证**：绑定本地 UDP `61440` 的当前 profile 可完成完整流程；这不证明服务端强制要求该端口，也不证明随机源端口在其他环境可用。
- 推荐单次 I/O 超时从 `3s` 起步；Java JLU 实现使用 `10s`。最终值需在无线网络实测后确定。

## 状态机总览

```text
Disconnected
    -> Challenge
    -> Login
    -> Online
         -> Keep38
         -> [Keep40Extra]
         -> Keep40Type1
         -> Keep40Type3
         -> sleep
         -> Keep38 ...
    -> Reconnect on transient failure

Online -> Challenge -> Logout -> Disconnected
```

认证成功前不得启动心跳；重连必须重新执行 Challenge 和 Login，不复用旧会话的 salt、tail 或序号。

## Login Challenge

### 请求

- **已确认**：请求长度为 20 字节，首字节为 `0x01`。
- 第 2 字节是 challenge 序号，JLU Java/Go 实现从 `0x02` 开始递增。
- 第 3、4 字节为随机值。
- 第 5 字节是版本相关值。
- 其余字节为零填充。

### 响应

- **已确认**：正常响应首字节为 `0x02`，参考实现期望约 76 字节。
- **已确认**：`response[4:8]` 是 4 字节 salt。
- **已确认**：`response[20:24]` 是服务端观察到的客户端 IPv4 地址，登录包和 type 3 keepalive 会使用它。
- 应校验最小长度、响应类型、来源端点；可额外校验回显的 challenge 随机字节，但该行为仍需抓包确认。

### 版本差异

- JLU Java 和旧 Go 实现使用第 5 字节 `0x6a`。
- JLU `newclient.py`/Python 3 移植使用 `0x09`，并配置 `AUTH_VERSION=0x68 0x00`。
- 通用 dogcom 使用 `AUTH_VERSION` 的首字节构造 challenge，并包含 JLU 兼容分支。

当前 profile 使用 `0x6a`，已在本文“Current environment validation”所述环境完成受控验证。其他候选值不会被自动尝试。

## Login

### 请求结构

以下字段在 JLU Java、旧 Go 和 Python 实现中一致或高度一致：

| 区域 | 作用 | 结论 |
| --- | --- | --- |
| `0x03 0x01 0x00` | Login 请求头 | 已确认 |
| 用户名长度加 20 | 头部长度字段 | 已确认 |
| `MD5(0x03,0x01,salt,password)` | `md5a` | 已确认 |
| 36 字节用户名区 | 右侧补零 | 已确认 |
| control check | 当前 profile 为 `0x20` | 当前环境已验证 |
| adapter number | 当前 profile 为 `0x05` | 当前环境已验证 |
| `md5a[0:6] XOR MAC` | MAC 绑定字段 | 已确认 |
| `MD5(0x01,password,salt,4*0x00)` | `md5b` | 已确认 |
| IP 数量和最多 4 个 IPv4 | JLU 实现只发送一个，其余补零 | 已确认 |
| 前缀 MD5 的前 8 字节 | `md5c` | 已确认 |
| hostname/DNS/DHCP/OS 信息 | 固定长度主机信息区 | 高可信 |
| auth version / ROR / checksum / MAC | 当前 profile 使用 auth `0x6a00` | 当前环境已验证该组合成功 |

客户端 IP 应优先使用 challenge 响应中的 `response[20:24]`，而不是盲信启动前探测的本地地址。`bind_ip` 用于选择本地套接字，协议包中的客户端 IP 则以服务端返回值为准。

### 长度与密码

- JLU Java/Go 实现把扩展区密码长度截到 16 字节，并按 4 字节边界补齐。
- JLU Python 实现对非 16 字节密码使用了不同的附加补零规则。
- **待实测**：UTF-8、多字节用户名/密码和超过 16 字节密码的真实行为。第一版应明确只支持可预测的字节编码，验证长度后再发包，禁止静默截断用户凭据。

### 成功响应

- **已确认**：首字节 `0x04` 表示登录成功。
- **已确认**：`response[23:39]` 是 16 字节 `tail1`，后续 keep38 和 logout 需要使用。
- 解析前必须检查响应长度至少为 39 字节。

### 失败响应

- **已确认**：首字节 `0x05` 表示登录失败，常见错误码位于 `response[4]`。
- 通用实现列出了密码错误、服务器繁忙、账号冻结、IP/MAC 不匹配、IP 数过多、客户端版本错误、必须使用 DHCP 等代码。
- 错误码映射可用于给出不含敏感数据的诊断，但不能据此尝试伪造 IP/MAC 或规避设备限制。
- 凭据错误、账号冻结、IP/MAC 绑定错误、版本拒绝应视为“配置或策略错误”，采用低频重试或停止内部紧密重试；超时和服务器繁忙才属于瞬态错误。

## Keep Alive / Heartbeat

### 每轮基本流程

JLU Java 和旧 Go 实现采用：

```text
keep38 -> [keep40_extra] -> keep40 type 1 -> keep40 type 3 -> wait 20s
```

### keep38

- 请求长度 38 字节。
- 内容为 `0xff`、登录阶段保存的 `md5a`、3 字节零、`tail1`、2 字节随机值。
- 响应中的 `[28:30]` 提供 `keepAliveVersion`；应动态学习，不应只依赖配置中的固定值。
- 响应还可能包含服务端看到的客户端 IP，具体校验规则待实测。

### keep40 extra

- 请求长度 40 字节，头部以 `0x07` 开始，类型为 `0x01`，版本位使用 `0x0f 0x27`。
- 服务端可能返回较长的“文件包”响应；客户端只应按已知边界解析，不保存或执行其内容。
- Java 实现首次发送，并约每 10 个 keep38 周期再次发送；JLU Python 实现主要在初始化时发送。
- **待实测**：当前服务端要求的精确周期，以及额外响应是否必须完整读取。

### keep40 type 1

- 请求长度 40 字节，类型为 `0x01`，携带动态 `keepAliveVersion`。
- 外层包类型为 `0x07`，内层 keepalive 类型通常为 `0x02`。
- **已确认**：响应 `[16:20]` 是 4 字节 `tail2`，紧接着的 type 3 请求需要使用。

### keep40 type 3

- 请求长度 40 字节，类型为 `0x03`；响应外层包类型为 `0x07`，内层 keepalive 类型为 `0x04`。
- 携带 `tail2`、校验字段和 challenge 返回的客户端 IPv4。
- 通用 Python 版本曾将 CRC 填零；JLU Java/Go 实现计算 16 位异或结果乘以 711 后放入 4 字节区。
- **待实测**：当前 JLU 服务端是否严格校验 CRC。实现应支持正确计算，不依赖“填零也能过”的宽松行为。

### 心跳失败

- 任一发送、超时、短包、来源不符、类型不符都使本轮失败。
- 单轮可做少量有界重试；连续失败达到阈值后关闭旧 socket、清空会话状态并回到 Challenge。
- 禁止像旧 Python 实现那样吞掉所有异常后无限空转。

## Logout

- **已确认**：正常注销先执行新的 Challenge，获取新 salt。
- Logout 请求长度为 80 字节，头部为 `0x06 0x01 0x00`。
- 包含 `MD5(0x06,0x01,salt,password)`、用户名、control/adapter 字段、MD5 与 MAC 的异或值，以及登录成功时保存的 `tail1`。
- 响应首字节 `0x04` 表示成功。
- 进程收到正常终止信号时可做一次有超时上限的 best-effort logout；网络已断时不得因此阻塞退出。

## 重试与重连建议

参考实现的重试策略较粗糙，项目应采用明确分类：

| 情况 | 行为 |
| --- | --- |
| UDP 超时、临时网络不可达 | 指数退避后重新 Challenge |
| 服务端繁忙 | 指数退避，允许较长上限 |
| 心跳连续失败 | 丢弃会话，重新 Challenge + Login |
| Wi-Fi 断开、IP 变化 | 等待接口恢复，重新探测并创建 socket |
| 当前 SSID 不是 `JLU.PC` | 进入目标 SSID 等待，不解析认证服务器、不发送认证包 |
| 无法获取当前 SSID | 保守等待，不发送认证包；日志只记录 `ssid_unknown` |
| 密码错误、MAC/IP 不匹配、账号冻结 | 明确记录原因，采用很低频重试或等待外部重启/配置变更 |
| 进程终止 | 有界 logout，然后退出 |

退避建议为 `1s, 2s, 4s, 8s ...`，默认上限 `60s`，加入小幅随机抖动；网络恢复事件可立即唤醒等待，但仍要防止重启风暴。

## 仍需验证的边界

1. `auth.jlu.edu.cn` 当前解析地址、是否存在多地址，以及服务器是否允许 DNS 名称长期使用。
2. 登录扩展区的固定客户端标识在其他服务端版本上的兼容性。
3. 本地源端口是否“必须”为 `61440`；当前只确认该模式成功。
4. keep38 随机值回显和服务端观察 IP 字段的完整语义。
5. keep40 extra 的长期周期要求；当前只确认首次 extra 成功。
6. type 3 CRC 是否被服务端强制校验；当前算法成功不等于零值或其他算法也会被拒绝。
7. 心跳间隔允许范围及 `20s` 的长期稳定性。
8. Wi-Fi 重新关联、DHCP 地址变化、挂起恢复后的长期恢复行为。
9. 密码超过 16 字节、非 ASCII 凭据和用户名长度边界。
10. logout 在服务端无响应时的实际会话清理行为。

## 合成测试说明

项目现有 fake server 只生成满足解析边界的人工数据，用于验证 Challenge/Login/Heartbeat/Logout 的调用顺序、包长、来源地址过滤、超时和取消行为。它不模拟当前 JLU.PC 的真实实现，不能用于确认 challenge/auth/adapter 常量、固定客户端标识、源端口要求、extra 周期或 CRC 兼容性。

## 受控现场验证模式

`jludrip probe` 现可对配置中的唯一 profile 做有界验证。默认只执行 Challenge，并默认要求当前接口 SSID 匹配 `target_ssid`。`login`、`heartbeat`、`logout` 和 `full` 必须由用户手动选择。`full` 不启动长期心跳，只完成有限步骤并尝试有界 logout。失败时不会自动切换 challenge version、auth version、adapter、源端口模式、MAC、IP 或客户端标识。

probe 只记录脱敏元数据和结构化结论，例如外层 `packet_type`、keep40 内层 `keepalive_type`、长度、耗时及错误类别，不保留原始数据报。地址字段使用 `server_resolved_redacted` 和 `bind_ip_redacted`，显示的是遮盖后的网段，不是 UDP 实际绑定的 network address；内部 socket 始终使用真实 host IPv4。

`--skip-ssid-check` 只用于 localhost fake server 或明确受控的开发诊断；真实现场验证不应跳过该保护。非目标 SSID 的真实名称不会进入 probe 或 run 输出。

## Current environment validation

当前 profile 状态为 **validated on current environment**。验证范围仅限用户本人授权的当前 Pop!_OS 目标机、当前 JLU.PC 环境、当前账号和当时服务端版本。没有保存或提交原始报文、完整 IP/MAC、账号、密码、salt、摘要或会话 token。

已验证的精确配置组合为 challenge version `0x6a`、auth version `0x6a00`、adapter `0x05`、control check `0x20`、IP dog `0x01`、初始 keepalive version `0xdc02`、`bind_local_port=true`、`local_port=61440`，以及当前实现中的固定 OS/客户端标识区。

脱敏结论：

| 阶段 | 当前环境结果 |
| --- | --- |
| challenge | 外层包类型 `0x02`，响应长度 `76` |
| login | 外层包类型 `0x04`，响应长度 `45` |
| keep38 | 成功，外层包类型 `0x07`，响应长度 `72` |
| keep40 extra | 成功，外层包类型 `0x07`，响应长度 `272` |
| keep40 type 1 | 成功，外层包类型 `0x07`，内层 keepalive 类型 `0x02`，响应长度 `40` |
| keep40 type 3 | 成功，外层包类型 `0x07`，内层 keepalive 类型 `0x04`，响应长度 `40` |
| logout | 外层包类型 `0x04`，响应长度 `25` |
| heartbeat | 连续完成 `3` 轮受控 probe |

该状态不代表其他校区、其他设备、其他账号、未来网络升级或不同服务端版本永久兼容，更不代表任何绕过认证或设备限制能力。若用户修改 challenge/auth/adapter/control/IP dog/初始 keepalive 常量或源端口模式，程序会将该组合重新标记为 `unverified`，且不会自动枚举替代值。
