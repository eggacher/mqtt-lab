# mqtt-lab

一个用来"把 MQTT 3.1.1 跑通、并且能对着规范读"的学习型实验仓库：

- **broker**（`cmd/mqttd`）：协议核心基于 [mochi-mqtt v2.7.9](https://github.com/mochi-mqtt/server)（MIT），
  我们加了一层学习用 hooks —— `internal/hooks/eventlog` 把每个协议事件打成一行政可读日志，
  `internal/hooks/auth` 提供匿名开关与 `user:pass` 文件认证。
- **手写编解码**（`broker/mqtt/`）：14 种 MQTT 3.1.1 报文全部自己实现 Encode/Decode + 字段校验 +
  `Describe`，并用手工黄金字节、畸形输入、fuzz 与 **mochi 的 `packets` 包交叉验证**（随机 224 组，字节逐字节一致）。
- **抓包工具**（`cmd/mqttsniff/`）：一个能看懂 MQTT 的 TCP 代理，用 `broker/mqtt` 把客户端 ↔ broker 的
  每个报文按字段打印（`-hex` 再打原始字节）——"看协议"最快的方式。
- **命令行客户端**（`cmd/mqttc/`）：基于 Eclipse Paho 的 `pub` / `sub`，支持 QoS 0/1/2、retain、遗嘱、`-v`。
- **互通测试**（`interop/`）：Paho 自动化断言 + `eclipse-mosquitto` 矩阵（docker 或本机），20 项全绿。
- **Android App**（`android/`，由另一位同学在独立分支开发）：Kotlin + Jetpack Compose + HiveMQ MQTT Client。

> 说明：最初计划是 broker 也全部从零手写。owner 体验后决定"协议状态机交给成熟框架，
> 把学习重心放在编解码、事件日志、抓包工具和文档上"，所以现在 broker 核心是 mochi-mqtt，
> 不再宣称"只用标准库"。`broker/mqtt` 仍然不依赖第三方库，并继续被交叉验证、
> `mqttsniff`、`mqttc` 复用。

## 目录结构

| 路径 | 内容 |
|---|---|
| `broker/mqtt/` | 自写 MQTT 3.1.1 报文编解码（每种报文一个文件）、字段校验、`Describe`、黄金样例/畸形/fuzz 测试、`cross_mochi_test.go` 交叉验证 |
| `cmd/mqttd/` | broker 入口：`server.New` + hooks + TCP listener，flags `-addr -debug -trace -allow-anonymous -auth-file` |
| `cmd/mqttc/` | 命令行客户端（Paho）：`mqttc pub` / `mqttc sub` |
| `cmd/mqttsniff/` | MQTT 感知的 TCP 抓包代理：`-listen -upstream -hex` |
| `internal/brokerapp/` | 把 mochi Server、eventlog/auth hooks、TCP listener 装成 mqttd（cmd 与测试共用同一套装配） |
| `internal/hooks/eventlog/` | 学习层 1：实现 mochi 全部 Hook 回调，每个协议事件一行日志（`-debug` 开启，`-trace` 加十六进制细节） |
| `internal/hooks/auth/` | 学习层 2：`-allow-anonymous` + `-auth-file`（每行 `user:pass`） |
| `interop/` | 互通测试：`paho_test.go`（自动断言）+ `run.sh`（mosquitto 矩阵）+ `raw_probe.py` + `README.md`（含完整输出） |
| `docs/` | 中文文档：`protocol.md`、`qos.md`、`session.md`、`architecture.md`、`run.md` |
| `android/` | 另一个分支的 Android 实验 App（本分支不改动） |
| `.github/workflows/ci.yml` | gofmt / go vet / go test -race ./... |

## 快速开始（3 条命令）

```bash
# 1. 构建三个可执行文件到 ./bin/
go build -o bin/mqttd ./cmd/mqttd && go build -o bin/mqttc ./cmd/mqttc && go build -o bin/mqttsniff ./cmd/mqttsniff

# 2. 启动 broker（-debug 开启事件日志，每个协议事件一行）
./bin/mqttd -addr :1883 -debug

# 3. 另开两个终端：订阅 + 发布
./bin/mqttc sub -h 127.0.0.1:1883 -t 'demo/#' -q 1 -v
./bin/mqttc pub -h 127.0.0.1:1883 -t demo/hello -m 'hello mqtt' -q 1
```

想看逐包字节：把客户端连到 `./bin/mqttsniff -listen :1884 -upstream 127.0.0.1:1883 -hex`，
再把 `mqttc` 的 `-h` 改成 `127.0.0.1:1884`（完整样例见 `docs/run.md` 第 4 节）。

一次跑完测试与互通矩阵：

```bash
gofmt -l . && go vet ./... && go test -race ./...   # 单元/集成/交叉验证/Paho 互通
./interop/run.sh                                    # mosquitto 矩阵 20 项（docker 或本机 mosquitto）
```

## 文档索引

| 文档 | 内容 |
|---|---|
| [`docs/protocol.md`](docs/protocol.md) | 固定头、剩余长度 VarInt 算法、14 种报文逐字节表解 + CONNECT 实际字节示例、畸形校验清单、与 mochi 的交叉验证结果 |
| [`docs/qos.md`](docs/qos.md) | QoS 0/1/2 的 Mermaid 时序图（DUP、packet id、重传）、订阅 QoS 降级、mochi 中对应源码函数 |
| [`docs/session.md`](docs/session.md) | 会话 / CleanSession / ClientId 抢占、Keep Alive、保留消息、遗嘱、认证规则、`$SYS`；每条带规范条目与 mochi 行为/已知差异 |
| [`docs/architecture.md`](docs/architecture.md) | 整体模块图、mochi goroutine/channel 模型、Hooks 事件表、**mochi 源码阅读路线**、启动关闭流程 |
| [`docs/run.md`](docs/run.md) | 构建运行 broker/mqttc/mqttsniff、互通测试、手机 App 连接方式（`adb reverse` 与同一 Wi-Fi）、排障 |
| [`interop/README.md`](interop/README.md) | 互通矩阵的命令、结论、一次完整跑通的输出；Paho 自动化测试说明 |
| [`android/`](android/) | Android 实验 App（独立分支/目录） |

## 学习路线（先读哪个文件）

建议按"先看到现象，再对照规范，再读实现"的顺序：

1. **先跑起来看日志**：`./bin/mqttd -addr :1883 -debug` + `./bin/mqttc pub/sub`，观察 eventlog 的
   `CONNECT → AUTH → SESSION_ESTABLISHED → SUBSCRIBE → PUBLISH_RECV → PUBLISHED → DISCONNECT` 一行行输出。
2. **抓一次包，对着字节读规范**：读 `docs/protocol.md`，同时用 `mqttsniff -hex` 抓一次
   CONNECT → SUBSCRIBE → PUBLISH，把 `raw[...]` 的每个字节和文档里的字节表对上；
   再翻 `broker/mqtt/connect.go`、`publish.go` 与它们对应的 `*_test.go` 黄金样例。
   想深入时跑 `go test ./broker/mqtt -run Cross -v` 看我们和 mochi 的编解码如何逐字节一致。
3. **理解可靠投递**：读 `docs/qos.md` 的时序图，用 `mqttc -q 1/-q 2` 和 `-debug` 日志验证
   `QOS_PUBLISH / QOS_COMPLETE`、PUBREC/PUBREL/PUBCOMP。
4. **理解连接状态**：读 `docs/session.md`（CleanSession、Keep Alive、保留消息、遗嘱），
   跑 `./interop/run.sh` 或手工用 `mqttc` 验证保留消息清除、遗嘱、离线队列。
5. **看框架实现**：读 `docs/architecture.md` 第 4 节的 mochi 源码阅读路线，对照 eventlog 事件行
   逐个文件看 `listeners/tcp.go → server.go → clients.go → topics.go → inflight.go → packets/`。
6. **看互通验证**：`interop/README.md` 的矩阵输出说明了每种行为如何被标准客户端验证。

## 依赖与许可证

| 依赖 | 版本 | 用途 | 许可证 |
|---|---|---|---|
| `github.com/mochi-mqtt/server/v2` | v2.7.9 | broker 协议核心（连接/会话/QoS/订阅/保留/遗嘱） | MIT（Copyright (c) 2023 Mochi-MQTT Organisation；2019, 2022, 2023 Jonathan Blake (mochi-co)） |
| `github.com/eclipse/paho.mqtt.golang` | v1.5.0 | `cmd/mqttc` 客户端、`interop/paho_test.go`、部分集成测试 | EPL-2.0 与 EDL-1.0 双许可 |
| `github.com/gorilla/websocket`、`github.com/rs/xid`、`golang.org/x/net`、`golang.org/x/sync` | 间接依赖 | mochi / paho 的传递依赖 | 各自仓库许可证（BSD-3-Clause / MIT 等） |

我们自己的代码（`broker/mqtt`、`cmd/*`、`internal/*`、`interop/*`）只使用 Go 标准库 + 上表依赖；
`broker/mqtt` 这个包本身零第三方依赖。

## 互通测试矩阵结论（摘要）

`./interop/run.sh` 在 docker `eclipse-mosquitto:2` 下 **20 项全部 PASS**（完整输出见 `interop/README.md`）：

| 类别 | 用例 |
|---|---|
| QoS 双向 | QoS 0/1/2：`mqttc pub → broker → mosquitto_sub` 与 `mosquitto_pub → broker → mqttc sub`（6 项） |
| retain | 双向 `-r` 发布 → 新订阅收到 RETAIN=1；空 payload 清除保留（3 项） |
| 遗嘱 | `kill -9 mosquitto_sub` → `mqttc sub` 观察者收到 will（1 项） |
| 通配符 | `+` 恰好一层；`#` 多层且不匹配 `$SYS/...`（2 项） |
| 会话 | CleanSession=0 离线队列重连补发；重复 ClientId 抢占踢旧连接（2 项） |
| Keep Alive | keepalive=2 → 3.00s 断开（1.5 倍）（1 项） |
| 大 payload | 100KB（102400 字节）双向逐字节一致（2 项） |
| 非法报文 | 非法 PUBLISH topic 被断开；非法 SUBSCRIBE filter 被 SUBACK 0x80 拒绝；`mqttc` 本地校验拒绝（3 项） |

Paho 自动化断言：`go test -race ./interop`（QoS 0/1/2、QoS 降级、retain 及清除、`+`/`#` 与 `$SYS` 规则）。

## 已知简化与差异

- **不在本仓库自写 broker 核心**：会话/QoS/遗嘱/keepalive 状态机由 mochi-mqtt v2.7.9 提供；我们不修改框架源码。
- **空 ClientId + CleanSession=0**：规范 [MQTT-3.1.3-8] 要求 CONNACK `0x02`；mochi v2.7.9 返回 `0x80`
  （`ErrUnspecifiedError` 未映射到 3.1.1 返回码）。连接仍被拒绝。
- **认证失败返回码**：mochi 把 `ErrBadUsernameOrPassword` 映射为 3.1.1 的 `0x05`（未授权），
  而不是 `0x04`（用户名或密码错误）。
- **Keep Alive 计算**：mochi 用 `keepalive + keepalive/2`（整数除法），偶数 keepalive 正好等于规范要求的 1.5 倍，
  奇数会向下取整（如 keepalive=1 → 1s 而非 1.5s）。互通测试用 keepalive=2 验证 3s。
- **非法订阅过滤器**：我们的 `broker/mqtt` 解码阶段严格拒绝；mochi 允许进入业务层后用 SUBACK `0x80` 拒绝订阅。
  两种方式都不会让非法订阅生效。
- **入站 QoS 2 投递时机**：规范允许两种实现；mochi 在收到 PUBLISH 时即投递一次并用 packet id 去重
  （而非等 PUBREL 再投递），eventlog 会看到 `PUBLISHED` 早于 `PUBREC`/`PUBREL`。
- **`OnPacketSent` 的原始字节**：mochi v2.7.9 在调用该回调前已把输出缓冲写空，`b` 通常为空；
  eventlog 用 `FixedHeader.Remaining` 推算字节数，`-trace` 的 raw 十六进制只在 `b` 非空时打印。
  （想要完整原始字节请用 `mqttsniff`。）
- **没有 ACL**：`auth.Hook.OnACLCheck` 一律放行；认证只区分匿名/用户密码。
- **存储**：会话与保留消息都在内存里（mochi 默认无持久化存储 hook），进程重启即清空。
- **监听器**：只启用 TCP listener（`-addr`）；未启用 TLS / WebSocket / Unix socket。
- **协议版本**：`brokerapp` 把 `MinimumProtocolVersion` 设为 4（拒绝 3.1 客户端）；
  mochi 同时实现 MQTT v5，本项目只按 MQTT 3.1.1 使用与验证。
- **`$SYS` 刷新**：mochi 内置 `$SYS/broker/*` 保留消息，`brokerapp` 把刷新间隔从 1s 调成 10s。
