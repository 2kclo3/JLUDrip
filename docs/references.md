# 参考材料记录

## 使用规则

`references/` 下的仓库只用于协议理解，不进入 Go module，不复制到实现目录，也不直接移植大段代码。JLUDrip 将依据独立整理的协议字段和测试重新实现。

本次调研时各本地仓库 HEAD：

| 仓库 | HEAD 日期 | 用途 |
| --- | --- | --- |
| `dogcom` | 2018-08-29 | 通用 D 版 C 实现、JLU 兼容分支、错误码和重试 |
| `drcom-generic` | 2023-03-08 | 通用 D 版 Python、配置字段、keepalive CRC 分析 |
| `jlu-drcom-client` | 2020-09-01 | JLU Python/Java/Android/C 实现和协议笔记 |
| `go-jlu-drcom-client` | 2017-12-08 | JLU Go 包布局、包构造、心跳和注销交叉验证 |

日期只表示本地 clone 的最新提交，不证明当前 JLU 服务端协议未变化。

## 已阅读的主要文件

### 仓库说明

- `references/README.md`
- `references/dogcom/README.md`
- `references/drcom-generic/README.md`
- `references/jlu-drcom-client/README.md`
- `references/go-jlu-drcom-client/README.md`

### dogcom

- `references/dogcom/sample-d.conf`
- `references/dogcom/auth.c`
- `references/dogcom/auth.h`
- `references/dogcom/keepalive.c`
- `references/dogcom/keepalive.h`
- `references/dogcom/configparse.c`
- `references/dogcom/configparse.h`
- `references/dogcom/main.c`

重点用于确认 UDP 端口、socket 超时、Challenge/Login 字段、服务端错误码、keepalive 两阶段流程、JLU 兼容分支和粗粒度重试逻辑。

### drcom-generic

- `references/drcom-generic/drcom_d_config.py`
- `references/drcom-generic/latest-wired.py`
- `references/drcom-generic/latest-wired-python3.py`
- `references/drcom-generic/analyses/d_keep_alive2.md`
- `references/drcom-generic/analyses/error_no.md`

重点用于确认通用 D 版配置字段、登录包结构、keepalive type 1/type 3、CRC 推导、logout 和错误码含义。通用脚本中的学校特定默认值不直接视为 JLU 规范。

### jlu-drcom-client

- `references/jlu-drcom-client/newclient.py`
- `references/jlu-drcom-client/jlu-drcom-py3/newclinet-py3.py`
- `references/jlu-drcom-client/C-version/README.md`
- `references/jlu-drcom-client/C-version/drcom.c`
- `references/jlu-drcom-client/C-version/login.c`
- `references/jlu-drcom-client/jlu-drcom-java/README.md`
- `references/jlu-drcom-client/jlu-drcom-java/jlu-drcom-protocol.md`
- `references/jlu-drcom-client/jlu-drcom-java/src/main/java/com/youthlin/jlu/drcom/task/DrcomTask.java`
- `references/jlu-drcom-client/jlu-drcom-java/src/main/java/com/youthlin/jlu/drcom/bean/HostInfo.java`
- `references/jlu-drcom-client/jlu-drcom-java/src/main/java/com/youthlin/jlu/drcom/util/Constants.java`
- `references/jlu-drcom-client/drcom-android-new/README.md`
- `references/jlu-drcom-client/drcom-android-new/app/src/main/java/com/example/drcom/DrcomTask.java`
- `references/jlu-drcom-client/drcom-android-new/app/src/main/java/com/example/service/KeepService.java`
- `references/jlu-drcom-client/for-OpenWRT/README.md`
- `references/jlu-drcom-client/drcom-luci/README.md`

JLU Java 协议笔记和 `DrcomTask.java` 是当前文档中字段偏移、动态 keepalive version、每 10 轮 extra、logout 结构的主要 JLU 证据；Python 版本用于暴露旧版常量和行为差异。

### go-jlu-drcom-client

- `references/go-jlu-drcom-client/cmd/drcom-config-example.toml`
- `references/go-jlu-drcom-client/cmd/main.go`
- `references/go-jlu-drcom-client/conf/conf.go`
- `references/go-jlu-drcom-client/service/service.go`
- `references/go-jlu-drcom-client/service/drcom.go`
- `references/go-jlu-drcom-client/service/encrypt.go`
- `references/go-jlu-drcom-client/service/encrypt_test.go`

重点用于独立交叉验证 Java 协议笔记中的 JLU login/keepalive/logout 字段，以及识别旧实现存在的日志泄露、生命周期和重连不足。

## 参考实现不能直接继承的行为

- 输出密码、完整认证包、salt 或 tail。
- 吞掉所有异常后无限循环。
- 自行 daemonize、fork 或写 `/var/run` PID 文件。
- 运行时执行配置脚本或读取用户 home。
- 把协议常量散落在网络逻辑中。
- 失败后自动尝试 MAC、IP 或多个兼容 profile。
- 使用无界重试或固定短间隔持续请求服务端。

## 证据冲突

| 项目 | Python JLU | Java/Go JLU | 处理方式 |
| --- | --- | --- | --- |
| challenge 第 5 字节 | `0x09` | `0x6a` | 待实测 |
| auth version | `0x68 0x00` | `0x6a 0x00` | 待实测 |
| adapter number | `0x03` | `0x05` | 待实测 |
| hostname/OS 固定区 | 旧固定串 | Java 新固定串 | profile 化并实测 |
| keepalive version | 常量 `0xdc 0x02` | 从 keep38 响应更新 | 动态值优先 |
| keep40 extra 周期 | 主要首次 | 首次及约每 10 轮 | 待实测 |
| type 3 CRC | 有实现填零 | Java/Go 正确计算 | 实现正确 CRC |
| 本地 UDP 端口 | 多数绑定 `61440` | 旧 Go 使用临时端口 | 默认绑定并实测 |

这些差异是后续现场验证的重点，不能通过猜测或盲目兼容轮询解决。

