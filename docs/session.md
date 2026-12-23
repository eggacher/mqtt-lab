# 会话、Keep Alive、保留消息与遗嘱

本文把 MQTT 3.1.1 里围绕"连接状态"的几个概念放在一起讲：会话（Session / CleanSession）、
ClientId 规则与抢占、Keep Alive、保留消息（Retained Message）、遗嘱（Will）。
每条语义都标出规范条目，并说明 mochi-mqtt（broker 实现）在哪个函数里处理、如何用 `-debug` 日志观察。

---

## 1. 会话（Session）与 CleanSession [MQTT-3.1.2-4]

会话是 broker 为某个 ClientId 保存的状态，包含：

- 客户端的订阅关系（topic filter → 授予 QoS）；
- 已发给客户端但还没完成确认的 QoS 1/2 消息（inflight）；
- 客户端离线期间排队等待发送的 QoS 1/2 消息；
- 从客户端收到但还没完成 PUBREL 的 QoS 2 消息（入站 inflight）；
- （v5 才有 Session Expiry 等，3.1.1 没有）。

`CONNECT` 里的 **CleanSession** 位决定会话生命周期：

| CleanSession | 行为 | 重连后 Session Present |
|---|---|---|
| `1` | 丢弃旧会话，新建临时会话；断开时删除全部订阅/队列/inflight | 必须是 `0` [MQTT-3.2.2-2] |
| `0` | 复用同 ClientId 的持久会话；断开后保留订阅与 QoS1/2 离线消息 | 首次 `0`，恢复时为 `1` [MQTT-3.2.2-2] |

相关校验：

- 返回码非 0 时 Session Present 必须为 0 [MQTT-3.2.2-4]。
- `CleanSession=0` 且 ClientId 为空：服务端必须回 CONNACK `0x02` 并关闭 [MQTT-3.1.3-8]。
- `CleanSession=1` 且 ClientId 为空：服务端可以分配一个唯一 Id [MQTT-3.1.3-6/7]。
- ClientId 只要求合法 UTF-8；服务端至少应支持 1~23 个字母数字字符 [MQTT-3.1.3-5]。

**mochi 实际行为（有意的已知差异）**：

- 空 ClientId + CleanSession=0：`server.go validateConnect` 返回 `ErrUnspecifiedError`，
  该 v5 原因码没有映射到 3.1.1 的 `0x02`，所以实际 CONNACK 返回码是 `0x80`（而非规范要求的 `0x02`）。
  客户端仍然会被拒绝；要严格 0x02 需要改框架或加 hook（目前未做，记录在此）。
- 快速验证：`docs/run.md` 的 `mqttsniff` 或原始 socket 都能看到这个返回码。

**mochi 代码位置**：

- 会话恢复 / 抢占：`server.go inheritClientSession`（`[MQTT-3.1.2-4]` 注释就在这段代码里）
- 断开时是否清理：`server.go attachClient` 末尾的 `expire := ... cl.Properties.Clean`，
  然后 `OnDisconnect(cl, err, expire)`；
- 会话对象：`clients.go Client.Properties.Clean`、`Client.State.Subscriptions`、`Client.State.Inflight`。

---

## 2. ClientId 重复连接抢占 [MQTT-3.1.4-2]

同一个 ClientId 只允许一个活跃连接。新连接到来时：

1. broker 必须断开旧连接；
2. 如果新连接 CleanSession=1，旧会话状态丢弃；
3. 如果新连接 CleanSession=0 且旧会话是持久的，把订阅与 inflight 继承给新连接。

mochi 在 `inheritClientSession` 里调用 `DisconnectClient(existing, packets.ErrSessionTakenOver)`
踢掉旧连接，并按 CleanSession 决定是否继承 inflight 和订阅。
eventlog 日志会先出现旧连接的
`event=DISCONNECT client="same-id" error="session taken over"`，随后新连接
`event=SESSION_ESTABLISHED client="same-id" ... subscriptions=N`。

互通测试：`interop/run.sh` 的「重复 ClientId 抢占」用例用两个 `mosquitto_sub -i dup-client`
验证旧连接退出、新连接继续收消息。

---

## 3. Keep Alive [MQTT-3.1.2.5]

- CONNECT 的 Keep Alive 是 2 字节秒数（0 表示关闭）。
- 客户端在没有其他报文要发时，必须保证任意两个报文间隔不超过 Keep Alive；
  否则要发 `PINGREQ`，服务端回 `PINGRESP` [MQTT-3.12/3.13]。
- **服务端如果在 1.5 倍 Keep Alive 时间内没有收到该客户端的任何控制报文，
  必须断开连接** [MQTT-3.1.2-5]。

mochi 的实现：`clients.go refreshDeadline(keepalive)`：

```go
if keepalive > 0 {
    expiry = time.Now().Add(time.Duration(keepalive+(keepalive/2)) * time.Second)
}
_ = cl.Net.Conn.SetDeadline(expiry)
```

即 `keepalive + keepalive/2`（整数除法）。对偶数 keepalive 正好是 1.5 倍；
对奇数（如 1）会向下取整成 1 倍——这是 mochi 的小偏差，所以我们的
`interop/raw_probe.py keepalive` 用 `keepalive=2` 来验证 3 秒断开。

怎么观察：

- 正常：客户端每隔 30s 发 `PINGREQ`，eventlog 打印 `PACKET_READ type=PINGREQ` 与
  `PACKET_SENT type=PINGRESP`。
- 超时：raw_probe 发 `CONNECT(keepalive=2)` 后沉默，3 秒后 broker 断开；
  eventlog 会有 `event=DISCONNECT client="probe-keepalive" error="...i/o timeout"`。

---

## 4. 保留消息（Retained Message）[MQTT-3.3.1]

规则：

1. **存储**：PUBLISH 带 RETAIN=1 时，broker 为该 topic 保存这条消息（每个 topic 只存最新一条）；
   同时它仍然是一次普通发布，会投递给当前订阅者。
2. **补发**：新订阅匹配到某个有保留消息的 topic 时，broker 立即发送，并且 **RETAIN=1** [MQTT-3.3.1-8]。
3. **在线投递**：对已存在的订阅者投递消息时，RETAIN 必须为 0 [MQTT-3.3.1-9]。
   也就是说 `RETAIN=1` 只表示"这是订阅时补发的保留消息"。
4. **清除**：RETAIN=1 且 payload 为 0 字节的 PUBLISH 会删除该 topic 的保留消息 [MQTT-3.3.1-10]；
   这条空 payload 消息本身仍会正常投递给当前订阅者。
5. 保留消息的 QoS 是发布时的 QoS；补发时投递 QoS 取 `min(保留消息 QoS, 订阅授予 QoS)` [MQTT-3.8.4-2]。

mochi 代码：

- 保存/删除：`server.go retainMessage` → `topics.go TopicsIndex.RetainMessage`（空 payload 删除）；
  触发 `hooks.OnRetainMessage`（eventlog 事件 `RETAIN_SET`）。
- 订阅补发：`server.go publishRetainedToClient`（设置 `sub.FwdRetainedFlag=true`，
  使发出的 PUBLISH 带 RETAIN=1）；触发 `hooks.OnRetainPublished`（eventlog 事件 `RETAIN_SENT`）。
- 普通投递：`server.go publishToClient` 里按 `sub.FwdRetainedFlag` 决定 RETAIN 位 [MQTT-3.3.1-9]。

用 `mqttc` 手工验证：

```bash
mqttc pub -h 127.0.0.1:1883 -t demo/retain -m 'v1' -q 1 -r
mqttc sub -h 127.0.0.1:1883 -t demo/retain -q 1 -v   # 立刻收到 retain=true 的 v1
mqttc pub -h 127.0.0.1:1883 -t demo/retain -m '' -q 1 -r   # 清除
mqttc sub -h 127.0.0.1:1883 -t demo/retain -q 1 -v   # 什么也收不到
```

---

## 5. 遗嘱（Will / LWT）[MQTT-3.1.2-7..15, MQTT-3.14.4-3]

- CONNECT 时可携带：Will Topic、Will Message、Will QoS、Will Retain（`Will Flag=0` 时后面三项必须为 0）。
- broker 只在**异常断开**时发布遗嘱 [MQTT-3.1.2-8]：
  - 网络错误 / TCP 被 reset / 客户端进程被 `kill -9`；
  - Keep Alive 超时；
  - 协议错误被 broker 断开；
  - 被同 ClientId 的新连接抢占（也属于服务端断开旧连接）。
- 客户端发送 `DISCONNECT` 后正常断开：**不能**发布遗嘱 [MQTT-3.14.4-3]；
  mochi 在 `attachClient` 里读循环正常返回后执行 `cl.Properties.Will = Will{}` 清掉遗嘱。
- 遗嘱消息如果 `Will Retain=1`，发布时同时写入保留消息；QoS 按 `Will QoS` 投递。
- broker 自己关闭（SIGTERM / `Server.Close`）不算客户端异常，不会发布遗嘱。

mochi 代码：

- 保存遗嘱：`server.go attachClient`（`cl.Properties.Will` 从 CONNECT 复制）；
- 发布遗嘱：`server.go sendLWT`（`hooks.OnWill` 可修改遗嘱 → 发布 → `hooks.OnWillSent`）；
- 调用点：`attachClient` 里 `cl.Read(...)` 返回非 nil 错误时 `s.sendLWT(cl)`；
- eventlog 观察：`event=WILL client=... topic=... qos=... retain=...` → `event=WILL_SENT ...`。

互通测试：`interop/run.sh` 的遗嘱用例启动一个带 `--will-topic/--will-payload` 的
`mosquitto_sub`，随后用 `docker kill -s KILL`（等价 `kill -9`）杀进程，观察者（`mqttc sub -v`）
收到 `{"topic":"interop/will/std",...,"payload":"std-killed-by-9"}`。

---

## 6. 认证：-allow-anonymous 与 -auth-file

`internal/hooks/auth` 实现 mochi 的 `OnConnectAuthenticate`：

| 连接情况 | `-allow-anonymous=true`（默认） | `-allow-anonymous=false` |
|---|---|---|
| 不带用户名 | 放行 | 拒绝 |
| 带用户名，未配置任何用户 | 放行 | 拒绝 |
| 带用户名，用户表里有且密码正确 | 放行 | 放行 |
| 带用户名，用户不存在或密码错误 | 拒绝 | 拒绝 |

- 用户文件格式：每行 `user:pass`，`#` 开头是注释，空行忽略；密码里可以再有冒号（只按第一个冒号切）。
- **注册顺序很关键**：mochi 的 `Hooks.OnConnectAuthenticate` 按注册顺序遍历提供该回调的 hook，
  遇到第一个返回 `true` 就放行。`internal/brokerapp` 先注册 `eventlog`（只记录、固定返回 `false`），
  再注册 `auth`（真正决定放行），这样日志不会绕过认证。
- 认证失败返回码：mochi 对 3.1.1 把 `ErrBadUsernameOrPassword`(0x86) 映射成 `0x05`（未授权）；
  `0x04`（用户名或密码错误）在本实现中不会出现，记录为已知差异。
- ACL：`auth.Hook.OnACLCheck` 一律返回 `true`，不做主题级权限。

eventlog 观察：`event=AUTH client="..." username="alice" password_set=true decision=deferred_to_auth_hook`。

---

## 7. `$SYS` 主题与 `$` 规则

- mochi 内置发布 `$SYS/broker/*` 统计（`server.go publishSysTopics`）：
  `clients/connected`、`clients/total`、`messages/received`、`messages/sent`、`subscriptions`、
  `retained`、`inflight`、`bytes/received`、`bytes/sent` 等 20 个保留消息。
  间隔由 `Options.SysTopicResendInterval` 决定，`brokerapp` 设为 **10 秒**（mochi 默认 1 秒太吵）。
- eventlog 的 `OnSysInfoTick` 每次会打一行 `event=SYSINFO ...`。
- 规则 [MQTT-4.7.2-1]：以 `$` 开头的主题不被首层通配符匹配——订阅 `#` 或 `+/broker/#` 收不到
  `$SYS/...`，必须显式订阅 `$SYS/#`。互通测试的 `#` 用例验证了这一点。
