# QoS：三种消息投递语义与时序图

MQTT 的 QoS 定义的是**消息从发布者到订阅者**的可靠程度（不是端到端事务）：

| QoS | 名称 | 语义 | 握手 |
|---|---|---|---|
| 0 | At most once | 最多一次，可能丢，不会重复 | PUBLISH |
| 1 | At least once | 至少一次，可能重复 | PUBLISH → PUBACK |
| 2 | Exactly once | 恰好一次，不丢不重 | PUBLISH → PUBREC → PUBREL → PUBCOMP |

规范章节：3.3（PUBLISH）、4.3（QoS 交付协议）、4.4（消息重传）。

> 当前 broker 的 QoS 状态机由 mochi-mqtt 实现，不是我们自写；本文用**规范视角**讲清流程，
> 并标出 mochi 源码里对应的函数，以及用 `internal/hooks/eventlog` 观察时应该看到哪些事件。
> 我们自己手写的 `broker/mqtt` 负责这些报文的编解码（见 `docs/protocol.md`）。

---

## 1. QoS 0：最多一次

```mermaid
sequenceDiagram
    autonumber
    participant P as 发布者 Client
    participant B as broker (mochi)
    participant S as 订阅者 Client
    P->>B: PUBLISH (QoS0, no packet id, DUP=0)
    B->>S: PUBLISH (QoS0, RETAIN=0)
    Note over B,S: 发出去就不管了，没有确认、没有重传
```

- 固定头 QoS 位为 0；**没有 packet id**；DUP 必须为 0 [MQTT-3.3.1-2]。
- broker 直接转发给匹配的订阅者；如果订阅者离线，QoS 0 消息不进入离线队列（直接丢）。
- mochi 代码：`server.go processPublish` 中 `if pk.FixedHeader.Qos == 0 { s.publishToSubscribers(pk); ... }`。
- eventlog 观察：`PUBLISH_RECV` → `PUBLISHED` → 对每个订阅者 `PACKET_SENT type=PUBLISH`。

## 2. QoS 1：至少一次

```mermaid
sequenceDiagram
    autonumber
    participant P as 发布者 Client
    participant B as broker (mochi)
    participant S as 订阅者 Client
    P->>B: PUBLISH (QoS1, packet id=10, DUP=0)
    B->>S: PUBLISH (QoS1, packet id=1, DUP=0)
    B-->>P: PUBACK (packet id=10)
    S-->>B: PUBACK (packet id=1)
    Note over B: 删除 inflight[1]，QoS1 完成

    Note over P,B: 假如 PUBACK 丢了或连接断了
    P->>B: 重连后重发 PUBLISH (packet id=10, DUP=1) [MQTT-4.4.0-1]
    B-->>P: PUBACK (packet id=10)
    Note over S: 可能收到重复消息（至少一次）
```

- packet id 由**发送方**分配，在未确认期间不能复用 [MQTT-2.3.1]。
- 收到 PUBLISH 的 broker 必须先记录/回复 PUBACK，再（或同时）把消息投递给订阅者：
  mochi 在 `processPublish` 里先 `WritePacket(ack)`，再 `publishToSubscribers(pk)`。
- 订阅者必须回 PUBACK；如果没回就断线，broker 在**持久会话**（CleanSession=0）里保留
  inflight 记录，重连后以 `DUP=1` 重发，直到收到 PUBACK [MQTT-4.4.0-1]。
- mochi 代码：
  - 入站：`server.go processPublish`（构建 PUBACK，`OnQosPublish`/`OnQosComplete`）
  - 出站：`server.go publishToClient`（分配 packet id、写入 `cl.State.Inflight`）
  - 确认：`server.go processPuback`（`Inflight.Delete`）
  - 重连重发：`clients.go ResendInflightMessages`（把 `DUP` 置 true 再发）
- eventlog 观察事件：`QOS_PUBLISH`（进入 inflight）→ `PACKET_READ type=PUBACK` → `QOS_COMPLETE`。

## 3. QoS 2：恰好一次

```mermaid
sequenceDiagram
    autonumber
    participant P as 发布者 Client
    participant B as broker (mochi)
    participant S as 订阅者 Client
    P->>B: PUBLISH (QoS2, packet id=7, DUP=0)
    Note over B: 收到 PUBLISH 只记录 packet id/消息，<br/>先不投递（或只投递一次）[MQTT-4.3.3]
    B-->>P: PUBREC (packet id=7)
    Note over P,B: 假如 PUBREC 丢了：P 重发 PUBLISH DUP=1，B 再回 PUBREC
    P->>B: PUBREL (packet id=7, flags=0x2)
    Note over B: 收到 PUBREL 才把消息投递给订阅者（只投一次）
    B-->>P: PUBCOMP (packet id=7)
    Note over B: 删除 packet id 状态，流程结束

    Note over B,S: 对订阅者的出站 QoS2 是同样的一套握手
    B->>S: PUBLISH (QoS2, packet id=1, DUP=0)
    S-->>B: PUBREC (packet id=1)
    B->>S: PUBREL (packet id=1, flags=0x2)
    S-->>B: PUBCOMP (packet id=1)
```

四步握手 [MQTT-4.3.3]：

1. **PUBLISH**：发送方分配 packet id 并保存消息；接收方收到后记录 packet id，回 **PUBREC**。
   重复收到相同 packet id 的 PUBLISH（DUP=1）时，只再回 PUBREC，不重复记录。
2. **PUBREC**：发送方收到后丢弃原 PUBLISH 内容、改为等待 PUBCOMP，并发送 **PUBREL**；
   重传的 PUBLISH 不再发，而是重发 PUBREL。
3. **PUBREL**：接收方收到后把消息"交给应用/转发给订阅者"（恰好一次），回 **PUBCOMP**。
   重复收到 PUBREL 时仍回 PUBCOMP，但不能再投递一次。
4. **PUBCOMP**：发送方收到后删除该 packet id 的状态，流程结束。

- PUBREL 的固定头 flags 必须是 `0b0010`（字节 `0x62`）[MQTT-3.6.1-1]。
- 重传规则 [MQTT-4.4.0-1]：CleanSession=0 的会话重连后，未完成的出站消息要重发——
  还在等 PUBACK/PUBREC 的重发 PUBLISH（`DUP=1`），已经发过 PUBREL 等 PUBCOMP 的重发 PUBREL。
- mochi 代码：
  - 入站：`server.go processPublish`（QoS2 时回 PUBREC 并把 ack 存 inflight）→
    `processPubrel`（查 inflight、`publishToSubscribers`、回 PUBCOMP 并删除）
  - 出站：`publishToClient`（存 inflight）→ `processPubrec`（发 PUBREL、状态更新）→
    `processPubcomp`（删除 inflight）
  - 状态存储：`inflight.go` 的 `Inflight`（map[packet id]Packet）
  - 重连：`clients.go ResendInflightMessages`
- eventlog 观察：`QOS_PUBLISH`（PUBACK/PUBREC 等 ack 包也会进来）→ `QOS_COMPLETE`；
  能看到两次 `PACKET_READ/WRITE` 的 PUBREC/PUBREL/PUBCOMP。

## 4. 订阅 QoS 与 QoS 降级

- 订阅时客户端请求一个最大 QoS；broker 在 SUBACK 里返回**授予 QoS**（≤ 请求值；失败为 0x80）[MQTT-3.9.3]。
- 实际投递 QoS = `min(发布消息 QoS, 订阅授予 QoS)` [MQTT-3.8.4-2]。
  例如订阅 QoS 1、发布 QoS 2 → 订阅者收到 QoS 1 的 PUBLISH。
  mochi 代码：`server.go publishToClient` 里的 `sub.Qos` 与 `pk.FixedHeader.Qos` 取小。
- 同一个 topic 被多个订阅匹配时只投递一次，QoS 取匹配订阅里最大的授予值 [MQTT-3.3.5-1]。
  mochi 在 `topics.go` 的 `Subscribers` 里按 clientId 合并订阅（`Subscription.Merge`）。

## 5. 用 interop 观察 QoS

`interop/run.sh` 的 QoS 矩阵同时验证了三个 QoS 双向互通：

```
mqttc pub (QoS 0/1/2)  → broker → mosquitto_sub
mosquitto_pub (QoS 0/1/2) → broker → mqttc sub
```

其中 `mqttc pub -q 1/2` 会等到 Paho token 完成（QoS1 等 PUBACK；QoS2 等 PUBREC→PUBREL→PUBCOMP）
才退出，`mqttc sub -v` 打印收到的 QoS。想看逐包细节，把客户端连到 `mqttsniff` 上（见 `docs/run.md`）。
