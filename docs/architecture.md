# 架构：我们 = mochi-mqtt + hooks + mqttsniff

## 1. 一张图看清整个项目

```mermaid
flowchart LR
    CLI["mqttc<br/>(Paho CLI)"]
    MOSQ["mosquitto_pub / mosquitto_sub<br/>(docker 或 brew)"]
    APP["Android App<br/>(HiveMQ Client)"]
    SNIFF["cmd/mqttsniff<br/>TCP 代理 + 用 broker/mqtt 逐包打印"]
    BROWSER["浏览器观看端 / 假摄像头<br/>mqtt.js (WebSocket) + WebRTC<br/>web/index.html · fakecam.html"]
    WEBLAB["cmd/weblab :8090<br/>静态文件服务器（标准库）"]

    subgraph mqttd["mqttd 进程"]
        LISTENER["mochi listeners/tcp.go<br/>Accept → EstablishConnection"]
        WSLISTENER["mochi listeners/websocket.go<br/>WS Upgrade → wsConn → EstablishConnection"]
        SERVER["mochi 协议核心<br/>server.go / clients.go / topics.go /<br/>inflight.go / packets/"]
        EV["internal/hooks/eventlog<br/>全部 Hook 回调 → 事件日志"]
        AUTH["internal/hooks/auth<br/>匿名开关 + user:pass 认证"]
    end

    CODEC["broker/mqtt<br/>14 种报文编解码 + 校验 + Describe<br/>（自写，与 mochi 交叉验证）"]

    CLI -->|"TCP（直连 :1883 或经 :1884）"| SNIFF
    APP -->|"adb reverse / 局域网"| SNIFF
    SNIFF -->|"原样转发字节流"| LISTENER
    MOSQ -->|"TCP :1883"| LISTENER
    LISTENER --> SERVER
    BROWSER -->|"HTTP 取页面"| WEBLAB
    BROWSER -->|"MQTT over WebSocket :8086（任意路径可升级）"| WSLISTENER
    WSLISTENER --> SERVER
    EV -. "注册为 mochi Hook（先注册，只记录）" .-> SERVER
    AUTH -. "注册为 mochi Hook（后注册，决定放行）" .-> SERVER
    SNIFF -. "ReadPacket / Describe 解码打印" .-> CODEC
```


**边界划分**（这也是"不重复造轮子"后的分工）：

| 层 | 位置 | 谁写的 | 职责 |
|---|---|---|---|
| 协议核心（broker） | `github.com/mochi-mqtt/server/v2`（依赖，不 vendored） | mochi 社区（MIT） | 连接/会话/QoS/订阅树/保留/遗嘱/keepalive |
| 装配层 | `internal/brokerapp/` | 我们 | 把 mochi Server、hooks、TCP listener 与 WebSocket listener（`-ws-addr`，默认 `:8086`，空字符串关闭）装成 `mqttd` |
| 学习层 1：事件日志 | `internal/hooks/eventlog/` | 我们 | 实现 mochi 全部 Hook 回调，逐条按字段打印协议事件 |
| 学习层 2：认证 | `internal/hooks/auth/` | 我们 | `-allow-anonymous` / `-auth-file` 规则 |
| 学习层 3：抓包代理 | `cmd/mqttsniff/` | 我们 | TCP 代理，用 `broker/mqtt` 解码并逐包打印 |
| 手写编解码 | `broker/mqtt/` | 我们 | 14 种报文编解码、字段校验、`Describe`；交叉验证测试、抓包工具、`mqttc` 本地校验都复用它 |
| 命令行客户端 | `cmd/mqttc/` | 我们（基于 Paho） | `pub` / `sub` |
| 网页观看端 | `web/`（`index.html`、`app.js`、`signaling.js`、`fakecam.html`、`fakecam.js`、`vendor/mqtt.min.js`） | 我们 | 浏览器用 mqtt.js（vendor v5.18.1）经 WebSocket 收发信令，用 WebRTC 播放摄像头画面；fakecam 扮演摄像头端自测 |
| 静态服务器 | `cmd/weblab/` | 我们 | 标准库 `http.FileServer` 托管 `web/`（默认 `:8090`），启动时打印局域网访问地址与默认 WS 地址 |
| 互通测试 | `interop/` | 我们 | Paho 自动化测试 + mosquitto 矩阵（容器）；`internal/brokerapp/ws_test.go` 覆盖 Paho over `ws://` |

> **为什么 broker 核心不再自写**：项目决定把协议状态机交给生产级框架 mochi-mqtt，
> 我们保留学习价值最高的部分：自己写一套编解码（并用 mochi 的 packets 做交叉验证）、
> 事件日志 hooks、抓包代理和文档。
> mochi-mqtt 的许可证是 **MIT**（`LICENSE.md`，Copyright (c) 2023 Mochi-MQTT Organisation，
> 2019/2022/2023 Jonathan Blake (mochi-co)；v2.7.9 实际内容见依赖模块缓存）。

---

## 2. mochi 的 goroutine / channel 模型

```mermaid
flowchart TB
    subgraph listenerG["listener goroutine（每个 listener 一个：TCP / WebSocket）"]
        ACC["net.Listener.Accept() 循环<br/>或 http.Server 的 WS Upgrade → wsConn(net.Conn)"]
    end

    subgraph perConn["每个客户端连接：一个读 goroutine"]
        RD["clients.go Client.Read() 循环<br/>ReadFixedHeader → ReadPacket → 解码<br/>→ receivePacket → processPacket"]
        HOOKS_RD["同步调用 hooks：<br/>OnPacketRead / OnConnect / OnPublish / OnSubscribe /<br/>OnPublished / OnQosPublish / OnQosComplete ..."]
        STATE["会话状态（由 mochi 内部锁保护）<br/>Client.State.Subscriptions<br/>Client.State.Inflight<br/>Server.Clients / Server.Topics"]
    end

    subgraph writeSide["每个客户端连接：outbound channel + 写循环"]
        CH["Client.State.outbound<br/>带缓冲 channel，容量 MaximumClientWritesPending=8192"]
        WR["writeLoop goroutine<br/>取 *packets.Packet → WritePacket 编码 → net.Conn.Write<br/>→ hooks.OnPacketEncode / OnPacketSent"]
    end

    subgraph eventLoop["server eventLoop goroutine（每秒 / 每 10s tick）"]
        LOOP["每 10s: publishSysTopics + hooks.OnSysInfoTick<br/>每 1s: 过期客户端 / inflight / 保留消息 / 延迟遗嘱清理"]
    end

    ACC -->|"EstablishConnection → attachClient"| perConn
    RD --> HOOKS_RD
    RD --> STATE
    STATE -->|"publishToClient：<br/>非阻塞 select send"| CH
    CH --> WR
    WR -->|"TCP 写回客户端"| NET(("socket"))
    RD -->|"直接写 ack（PUBACK/PUBREC 等）"| ENC["WritePacket → 编码 → 写 socket<br/>（先 OnPacketEncode，后 OnPacketSent）"]
    LOOP --> STATE
```

要点：

- **读是每连接一个 goroutine**：`listeners/tcp.go` Accept 后调用
  `Server.EstablishConnection` → `attachClient` → `cl.Read(s.receivePacket)`。
- **WebSocket listener**：`listeners/websocket.go` 单独起 `http.Server`，`Init` 用
  `mux.HandleFunc("/", l.handler)` 兜底注册所有路径（所以 `ws://host:8086` 与 `/mqtt` 都能升级）；
  upgrader 协商 `mqtt` 子协议、只接受二进制帧，升级后把 gorilla `*websocket.Conn` 包成 `wsConn`（实现
  `net.Conn`）交给同一个 `EstablishConnection`。之后的 `attachClient` / 读 goroutine / 写循环 / hooks
  与 TCP 客户端完全一致。
  所有 hook 回调（除 OnPacketSent/OnPacketEncode 在写入路径上）都在读 goroutine 里**同步**执行，
  所以 eventlog 的一行日志与协议处理顺序一致。
- **写路径**：QoS>0 的出站消息先写入 `cl.State.Inflight`，再由 `publishToClient` 放进
  `cl.State.outbound` channel（带缓冲，满时按 `OnPublishDropped` 处理，对应 [MQTT-3.1.2-24] 的思路）；
  `writeLoop` 是每个连接唯一的写者，避免并发写 socket。
- **WebSocket 客户端同样走 hooks**：`auth` 的匿名/账号密码规则与 `eventlog` 的 CONNECT/SUBSCRIBE/PUBLISH
  对 WS 客户端全部生效；WS 断开时 eventlog 的 `DISCONNECT` 常见 `error="websocket: close 1005 ..."`。
- **共享状态**：`Server.Clients`、`Server.Topics`、`Client.State.*` 各有自己的锁；
  mochi 的 `Hooks` 用 `atomic.Value` 存 hook 列表。
- **优雅关闭**：`Server.Close()` 关闭 done channel、关闭 listener 并断开所有客户端
  （`closeListenerClients` → `DisconnectClient(ErrServerShuttingDown)`，不会发遗嘱），
  最后调用 `hooks.OnStopped()`。
- **我们的并发安全**：`internal/hooks/eventlog` 自身无状态（只读 Options），`log.Logger` 线程安全；
  `internal/hooks/auth` 在 `Init` 后只读用户表，无需加锁；`cmd/mqttsniff` 每个连接一对转发
  goroutine，日志用 mutex 串行化。

---

## 3. Hooks：mochi 事件 → eventlog 一行日志

`internal/hooks/eventlog` 内嵌 `mqtt.HookBase`，`Provides` 声明覆盖除 `Stored*`（持久化存储）外的
全部回调。事件名与回调对应关系：

| mochi 回调 | eventlog 事件名 | 关键字段 | 触发时机 / 对应规范 |
|---|---|---|---|
| `OnStarted` | `STARTED` | — | `Server.Serve()` 启动 listener 后 |
| `OnStopped` | `STOPPED` | — | `Server.Close()` 优雅关闭后 |
| `OnSysInfoTick` | `SYSINFO` | clients/messages/subscriptions/retained/bytes | 每 10s 刷新 `$SYS/broker/*` |
| `OnConnectAuthenticate` | `AUTH` | client, username, password_set | CONNECT 认证 [MQTT-3.1.4]（固定返回 false，只记录） |
| `OnACLCheck` | `ACL` | client, topic, write | 发布/订阅前的主题权限检查 |
| `OnConnect` | `CONNECT` | client, remote, protocol_version, clean_session, keepalive, client_id, username, will_* | 收到 CONNECT 并通过基础校验 [MQTT-3.1] |
| `OnSessionEstablish` | `SESSION_ESTABLISH` | client, clean_session, keepalive | 认证通过、继承会话之前 |
| `OnSessionEstablished` | `SESSION_ESTABLISHED` | client, clean_session, keepalive, subscriptions, inflight | CONNACK 发送、会话建立 [MQTT-3.2] |
| `OnDisconnect` | `DISCONNECT` | client, error, expire, clean_session, will | 连接结束（异常时触发遗嘱）[MQTT-3.14.4-3] |
| `OnAuthPacket` | `AUTH_PACKET` | 报文摘要 | v5 AUTH（3.1.1 不出现） |
| `OnPacketRead` | `PACKET_READ` | client, type, packet_id, topic, qos, retain, dup, payload_len, payload, remaining_length | 解码完成后、处理之前 |
| `OnPacketEncode` | `PACKET_ENCODE` | 报文摘要 | 编码前；仅 `-trace` 打印 |
| `OnPacketSent` | `PACKET_SENT` | client, type, bytes, remaining_length；`-trace` 加 raw 十六进制 | 报文写入 socket 后 |
| `OnPacketProcessed` | `PACKET_PROCESSED` | client, type, packet_id, error | 处理完入站报文后 |
| `OnSubscribe` | `SUBSCRIBE` | client, packet_id, subscriptions | 收到 SUBSCRIBE [MQTT-3.8] |
| `OnSubscribed` | `SUBSCRIBED` | client, packet_id, subscriptions, reason_codes | 订阅生效、发 SUBACK 前 [MQTT-3.9] |
| `OnSelectSubscribers` | `SELECT_SUBSCRIBERS` | topic, qos, subscribers | 选出订阅者后（mochi 只在有共享订阅时调用） |
| `OnUnsubscribe` | `UNSUBSCRIBE` | client, packet_id, filters | 收到 UNSUBSCRIBE [MQTT-3.10] |
| `OnUnsubscribed` | `UNSUBSCRIBED` | client, packet_id, filters | 取消订阅生效 [MQTT-3.11] |
| `OnPublish` | `PUBLISH_RECV` | client, type, packet_id, topic, qos, retain, dup, payload_len, payload | 收到 PUBLISH 后、投递前 [MQTT-3.3]；可修改/拒绝 |
| `OnPublished` | `PUBLISHED` | 同上 | 消息处理完成（已投递/已入队） |
| `OnPublishDropped` | `PUBLISH_DROPPED` | client, topic, qos, packet_id | 出站队列满丢消息 [MQTT-3.1.2-24] |
| `OnRetainMessage` | `RETAIN_SET` | client, topic, qos, payload_len, payload, result | 保存/清除保留消息 [MQTT-3.3.1-5/10] |
| `OnRetainPublished` | `RETAIN_SENT` | client, topic, qos, retain, packet_id, payload | 向新订阅者补发保留消息 [MQTT-3.3.1-8] |
| `OnQosPublish` | `QOS_PUBLISH` | client, type, topic, qos, retain, dup, packet_id, sent, resends | QoS 1/2 消息进入 inflight |
| `OnQosComplete` | `QOS_COMPLETE` | client, type, topic, qos, packet_id | 收到 PUBACK/PUBCOMP，inflight 完成 |
| `OnQosDropped` | `QOS_DROPPED` | client, type, topic, qos, packet_id | inflight 被丢弃 |
| `OnPacketIDExhausted` | `PACKET_ID_EXHAUSTED` | client, topic | packet id 1..65535 用尽 |
| `OnWill` | `WILL` | client, topic, qos, retain, payload_len, payload | 发布遗嘱前 [MQTT-3.1.2-8]；可修改遗嘱 |
| `OnWillSent` | `WILL_SENT` | 报文摘要 | 遗嘱发布后 |
| `OnClientExpired` | `CLIENT_EXPIRED` | client | 持久会话过期清理 |
| `OnRetainedExpired` | `RETAIN_EXPIRED` | topic | 保留消息过期清理 |

**mochi v2.7.9 的几处实现细节/怪癖**（写 hook 时踩过，记下来）：

1. `Client.WritePacket` 先把缓冲区 `WriteTo(conn)` 再调用 `OnPacketSent(cl, pk, buf.Bytes())`，
   此时 `buf` 已被清空，所以 `b` 通常是空切片。eventlog 在 `b` 为空时用
   `pk.FixedHeader.Remaining` 计算总字节数；`-trace` 的 raw 十六进制只在 `b` 非空时能打。
2. `OnConnectAuthenticate` / `OnACLCheck` 是"或"关系：按注册顺序调用，第一个返回 true 就放行。
   因此 eventlog 必须注册在 auth 之前且返回 false，否则会绕过认证。
3. `OnSelectSubscribers` 只在 topic 存在共享订阅（`$share/...`）时被调用。
4. `OnQosPublish` 除了 PUBLISH 也会被 PUBACK/PUBREC 等 ack 包触发（mochi 把它当 inflight 记录）。
5. 入站 QoS 2 的 PUBLISH 在 mochi 里是**立即 `publishToSubscribers`** 的（`processPublish` 对 QoS 2
   也先 `publishToSubscribers`，再等 PUBREL 清理 inflight）——不是规范里"收到 PUBREL 才投递"的
   Method A，而是另一种合规实现（接收方在 PUBLISH 时投递一次、用 packet id 去重）。
   所以 eventlog 里看到 `PUBLISH_RECV → PUBLISHED` 发生在 PUBREC/PUBREL 之前。

---

## 4. mochi 源码阅读路线（v2.7.9，按顺序读）

> 依赖代码在本机模块缓存：`~/go/pkg/mod/github.com/mochi-mqtt/server/v2@v2.7.9/`。
> 也可以直接 `go doc github.com/mochi-mqtt/server/v2` 或 `go mod download -json github.com/mochi-mqtt/server/v2@v2.7.9` 找路径。

| 顺序 | 文件 | 先看什么 | 对应规范 | 和我们哪块对照 |
|---|---|---|---|---|
| 1 | `listeners/tcp.go` | `Init`（net.Listen）、`Serve`（Accept 循环 → `establish(id, conn)`） | 4.2 网络连接 | `cmd/mqttsniff` 的 Accept/代理循环 |
| 2 | `server.go`：`Serve` → `EstablishConnection` → `attachClient` | 一个连接怎么从 TCP 变成 Client：建对象 → 读首个 CONNECT → `validateConnect` → `OnConnect` → 认证 → `SendConnack` → 重发 inflight → `cl.Read` 循环 → 断开时 `sendLWT`/`OnDisconnect` | 3.1 CONNECT、3.2 CONNACK、3.1.2.5 Keep Alive、3.14.4-3 遗嘱 | `docs/session.md` 第 1~5 节，`internal/hooks/eventlog` 的 CONNECT/SESSION/DISCONNECT 事件 |
| 3 | `server.go`：`validateConnect`、`inheritClientSession` | CleanSession/ClientId/协议版本校验；同 ClientId 抢占与持久会话继承 | 3.1.2-1/2、3.1.3-7/8、3.1.4-2、3.2.2-2 | `broker/mqtt/connect.go` 的字段校验、`docs/session.md` 第 1~2 节 |
| 4 | `clients.go` | `ReadFixedHeader`/`ReadPacket`（先读 1 字节 flags，再 `DecodeLength`，再按类型 `XxxDecode`）、`WritePacket`（按类型 `XxxEncode` + outbound channel）、`Read`（循环 + `refreshDeadline`）、`ResendInflightMessages` | 2.2 固定头、2.2.3 剩余长度、3.1.2.5 Keep Alive、4.3/4.4 QoS 重传 | `broker/mqtt/packet.go` 的 `ReadPacket`/`DecodeRemainingLength`；`docs/qos.md` |
| 5 | `topics.go` | `TopicsIndex.Subscribe/Unsubscribe/Subscribers`（订阅表与通配符匹配）、`RetainMessage`/`Messages`（保留消息）、`Subscriptions`（每客户端订阅合并） | 4.7 主题与通配符、3.3.1 保留消息、3.8.4 订阅授予 | `interop` 的通配符与 retain 用例 |
| 6 | `inflight.go` | `Inflight.Set/Get/Delete/GetAll/NextImmediate`（map[uint16]Packet + 配额） | 2.3.1 packet id、4.3 QoS 状态 | `docs/qos.md` 的 inflight 说明 |
| 7 | `server.go`：`processPacket` 分派 + `processPublish`/`processPuback`/`processPubrec`/`processPubrel`/`processPubcomp`/`processSubscribe`/`processUnsubscribe` | 每种入站报文的处理与 ack 生成、QoS 状态迁移、`publishToSubscribers`/`publishToClient`/`publishRetainedToClient`、`buildAck` | 3.3~3.11、4.3 | `docs/qos.md` 时序图 |
| 8 | `packets/fixedheader.go`、`packets/codec.go`、`packets/packets.go` | `FixedHeader.Encode/Decode`（类型 + flags 校验）、`encodeLength`/`DecodeLength`（VarInt）、14 种报文的 `XxxEncode/XxxDecode/XxxValidate` | 2.2 固定头、2.2.3 剩余长度、3.x 各报文格式 | `broker/mqtt/` 全部文件（一一对应）、`docs/protocol.md` |
| 9 | `hooks.go` + `server.go` 里的 `s.hooks.OnXxx(...)` 调用点 | Hook 接口定义、HookBase、每个回调在什么时机被调用；对照我们 `eventlog.Provides` 清单 | 各章事件时机 | `internal/hooks/eventlog/eventlog.go`（每个方法都有注释） |
| 10 | `server.go`：`eventLoop`、`publishSysTopics`、`Close` | $SYS 统计刷新、过期清理、优雅关闭顺序 | 3.1.2-23 会话清理、4.7.2 `$SYS` | `docs/session.md` 第 7 节 |

补充：**WebSocket 客户端**额外读 `listeners/websocket.go`——`NewWebsocket` 的 upgrader（`Subprotocols: ["mqtt"]`、
`CheckOrigin` 放行）、`Init` 的 `mux.HandleFunc("/", l.handler)`（路径任意）、`wsConn.Read/Write`（只收发
`BinaryMessage`，把 WS 帧适配成 `net.Conn` 字节流）。网页端 `web/app.js` / `web/fakecam.js` 与
`internal/brokerapp/ws_test.go` 分别从浏览器和 Go 测试侧验证这条路径。

**建议的阅读方法**：开一个终端跑 `mqttd -debug -trace`，另一个终端跑 `mqttc pub/sub`，
对照 eventlog 的每一行去上表对应文件里找触发它的代码。eventlog 事件名就是天然的书签。

---

## 5. 启动与关闭流程（mqttd）

```
main()
 ├─ flag 解析: -addr -ws-addr -debug -trace -allow-anonymous -auth-file
 ├─ brokerapp.New(cfg)
 │    ├─ mochi.New(&Options{Logger, SysTopicResendInterval:10, Capabilities.MinimumProtocolVersion:4})
 │    ├─ if Debug: srv.AddHook(eventlog.New(...))   // 先注册，只记录
 │    ├─ srv.AddHook(auth.Hook{}, &auth.Options{...}) // 后注册，真正放行/拒绝
 │    ├─ srv.AddListener(listeners.NewTCP(Config{ID:"tcp", Address: addr}))
 │    └─ if cfg.WSAddr != "": srv.AddListener(listeners.NewWebsocket(Config{ID:"ws", Address: cfg.WSAddr}))
 ├─ app.Serve()  → mochi 启动所有 listener goroutine（TCP + WS）、eventLoop、$SYS、hooks.OnStarted()
 └─ 等待 SIGTERM / SIGINT
      └─ app.Close() → Server.Close(): 停止 TCP/WS listener、断开所有客户端（不发遗嘱）、hooks.OnStopped()
```

---

## 6. 网页端的装配：weblab + mqtt.js + WebRTC

网页观看链路分成三层，彼此解耦：

| 层 | 进程/文件 | 职责 |
|---|---|---|
| 页面托管 | `cmd/weblab/`（默认 `:8090`，`-dir ./web`） | 纯标准库 `http.FileServer` 托管 `web/`，加 `Cache-Control: no-store`；启动时探测本机局域网 IP 并打印 `http://<LAN-IP>:8090/` 与默认 WS 地址 `ws://<LAN-IP>:8086`。只发静态文件，不参与 MQTT/WebRTC |
| 信令 | `web/app.js`、`web/fakecam.js`、`web/signaling.js` + `web/vendor/mqtt.min.js`（mqtt.js v5.18.1，MIT） | 浏览器用 mqtt.js 以 `ws://<页面主机>:8086`（可被 `?ws=` 覆盖）连 broker；订阅/发布 `webrtc/{camId}/cmd|event`（QoS 1、retain=false），协议见 [`docs/webrtc.md`](webrtc.md) |
| 媒体 | 浏览器原生 `RTCPeerConnection` | 观看端加 `video`/`audio` recvonly transceiver，发 offer、收 answer/candidate、`ontrack` 播放；摄像头端加本地音视频轨、回 answer/candidate；同一 Wi-Fi 下只用 host candidate，不配 STUN/TURN |

```mermaid
flowchart LR
    PAGE["web/index.html / fakecam.html"] -->|"HTTP :8090"| WEBLAB["cmd/weblab<br/>http.FileServer"]
    PAGE -->|"MQTT over WS :8086<br/>offer/answer/candidate/state/bye"| MQTTD["mqttd<br/>listeners.NewWebsocket + TCP"]
    PAGE <==>|"WebRTC 媒体<br/>host candidate P2P（不经 broker）"| PEER["另一端的 RTCPeerConnection<br/>（fakecam / 手机摄像头端）"]
```

- 页面不需要构建工具：`vendor/mqtt.min.js` 直接 `<script>` 引入；`signaling.js` 是两端共用的小工具
  （viewerId 生成、SDP/candidate 日志截断、QoS 1 发布、状态栏更新）。
- `fakecam.html` 用 `getUserMedia` 采集 Mac 摄像头/麦克风扮演摄像头端，必须从 `http://localhost:8090`
  打开（浏览器只在安全上下文开放网页摄像头）；观看端不采集本地设备，可从 `http://192.168.2.16:8090` 打开。
- 详细协议、时序图、ICE 说明、运行步骤、验证记录与排障见 [`docs/webrtc.md`](webrtc.md)。
