# MQTT 3.1.1 报文格式：逐字节对照规范

本文对照 MQTT 3.1.1 规范第 1、2、3 章，逐个拆解 14 种控制报文。
阅读时建议同时打开两套代码：

- **我们自己手写的编解码**：`broker/mqtt/`。每种报文一个文件（`connect.go`、`publish.go` …），
  文件名与报文类型一一对应；测试文件里的黄金字节都是手工按规范算出来的。
- **mochi-mqtt 的参照实现**：`github.com/mochi-mqtt/server/v2/packets`，主要看
  `packets/packets.go` 里的 `XxxEncode/XxxDecode`、`packets/fixedheader.go` 与 `packets/codec.go`。
  broker 真正运行时在用的就是 mochi 的编解码，我们的 `broker/mqtt` 负责交叉验证、教学和 `mqttsniff` 抓包。

> 两者的一致性不是靠人眼保证的：`broker/mqtt/cross_mochi_test.go` 用随机字段生成 224 组报文
> 加上 18 组固定样例，验证"我们 Encode 的字节 == mochi Encode 的字节"以及双向解码字段一致。
> 运行：`go test ./broker/mqtt -run Cross -v`。

---

## 1. 报文总结构

所有控制报文都由三部分组成 [MQTT-2.1]：

```
┌──────────────────────┬───────────────────────┬────────────────────┐
│ Fixed Header 固定头   │ Variable Header 可变头 │ Payload 载荷        │
│ 总是存在，2~5 字节      │ 视报文类型而定          │ 视报文类型而定       │
└──────────────────────┴───────────────────────┴────────────────────┘
```

### 1.1 固定头 [MQTT-2.2]

```
 byte 1
┌──────────────┬───────────────┐
│ 报文类型 4 bit │ 标志位 4 bit    │
└──────────────┴───────────────┘
 byte 2..5（变长）：剩余长度 Remaining Length（VarInt，1~4 字节）
```

报文类型编码 [MQTT-2.2.1]：

| 类型值 | 报文 | 方向 | 固定头 flags 要求 | 规范章节 |
|---|---|---|---|---|
| 1 | CONNECT | C→S | `0000` | 3.1 |
| 2 | CONNACK | S→C | `0000` | 3.2 |
| 3 | PUBLISH | 双向 | `DUP(bit3) QoS(bit2-1) RETAIN(bit0)` | 3.3 |
| 4 | PUBACK | 双向 | `0000` | 3.4 |
| 5 | PUBREC | 双向 | `0000` | 3.5 |
| 6 | PUBREL | 双向 | `0010`（必须是 2）[MQTT-3.6.1-1] | 3.6 |
| 7 | PUBCOMP | 双向 | `0000` | 3.7 |
| 8 | SUBSCRIBE | C→S | `0010`（必须是 2）[MQTT-3.8.1-1] | 3.8 |
| 9 | SUBACK | S→C | `0000` | 3.9 |
| 10 | UNSUBSCRIBE | C→S | `0010`（必须是 2）[MQTT-3.10.1-1] | 3.10 |
| 11 | UNSUBACK | S→C | `0000` | 3.11 |
| 12 | PINGREQ | C→S | `0000` | 3.12 |
| 13 | PINGRESP | S→C | `0000` | 3.13 |
| 14 | DISCONNECT | C→S | `0000` | 3.14 |

- 类型 0 与 15 保留，出现即畸形 [MQTT-2.2.1]。
- 除 PUBLISH 外，固定头低 4 位都是常量；写错一个 bit 就是协议错误。
  `broker/mqtt/packet.go` 的 `decodeBody` 会逐个检查；mochi 的 `FixedHeader.Decode`
  （`packets/fixedheader.go`）做同样的事。
- PUBLISH 的 flags 位：

```
 bit3 DUP    : 重传标志；QoS 0 时必须为 0 [MQTT-3.3.1-2]
 bit2-1 QoS  : 0 / 1 / 2；3 非法 [MQTT-3.3.1-4]
 bit0 RETAIN : 保留消息标志
```

### 1.2 剩余长度（Remaining Length）算法 [MQTT-2.2.3]

剩余长度 = 可变头 + 载荷的字节数。用"每字节 7 位数据 + 1 位延续位"的变长整数编码：

```
编码（EncodeRemainingLength）:
  do:
    byte = X MOD 128
    X = X DIV 128
    if X > 0: byte = byte OR 128   // 最高位置 1，表示后面还有字节
    output byte
  while X > 0

解码（DecodeRemainingLength）:
  multiplier = 1, value = 0
  最多读 4 个字节:
    byte = next()
    value += (byte AND 127) * multiplier
    if (byte AND 128) == 0: 结束，返回 value
    multiplier *= 128
  第 4 个字节仍带延续位 -> 畸形/超长，报错
```

| 字节数 | 能表示的范围 | 示例 |
|---|---|---|
| 1 | 0 .. 127 | `0` → `00`；`127` → `7F` |
| 2 | 128 .. 16,383 | `128` → `80 01`；`16383` → `FF 7F` |
| 3 | 16,384 .. 2,097,151 | `16384` → `80 80 01`；`100005` → `A5 8D 06` |
| 4 | 2,097,152 .. 268,435,455 | `2097152` → `80 80 80 01`；`268435455` → `FF FF FF 7F` |

校验要点（`broker/mqtt/packet.go` 的 `EncodeRemainingLength` / `DecodeRemainingLength` / `readRemainingLength`）：

- 上限是 268,435,455（0x0FFFFFFF）；超过返回 `ErrRemainingLengthTooLong`。
- 第 4 个字节还带延续位（即实际超过 4 字节）→ 报错。
- 读到一半对端关闭（截断）→ 报错，不会 panic。
- 我们额外限制单个报文最大 16 MiB（`MaxBodySize`），防止恶意剩余长度把内存吃光；
  100KB 大 payload 测试在这个限制内。
- 交叉验证：`TestRemainingLengthCrossMochi` 用 mochi 的 `packets.DecodeLength` 与
  `FixedHeader.Encode` 对照了包括 `100005` 在内的 10 个值。

> 手算小技巧：`100005 = 0x186A5`。低 7 位 `0x25` 加延续位 → `0xA5`；右移 7 位得 `0x30D`，
> 低 7 位 `0x0D` 加延续位 → `0x8D`；再右移 7 位得 `6` → `0x06`。所以是 `A5 8D 06`。

---

## 2. 通用字段编码

### 2.1 UTF-8 编码字符串 [MQTT-1.5.3]

```
┌───────────────────────┬─────────────────────────────┐
│ 2 字节长度（大端）       │ 内容（该长度的 UTF-8 字符串）   │
└───────────────────────┴─────────────────────────────┘
```

校验（`broker/mqtt/validate.go` 的 `ValidateUTF8`）：

- 必须是合法 UTF-8 [MQTT-1.5.3-1]；
- 不能包含 U+0000（字符串终止符）[MQTT-1.5.3-2]；
- 不能包含 UTF-16 代理项 U+D800..U+DFFF；
- 长度字段必须与实际字节数一致，声明长度超过剩余字节即截断报错。

mochi 的 `packets/codec.go` 里 `decodeString/validUTF8` 做同样校验。

### 2.2 二进制数据（Binary Data）[MQTT-1.5.2]

格式与 UTF-8 字符串相同（2 字节长度 + 内容），但**不做** UTF-8 校验。
遗嘱 payload、CONNECT 的 Password、PUBLISH 的 payload 都是二进制数据。

### 2.3 Packet Identifier [MQTT-2.3.1]

2 字节大端整数，范围 1..65535，**不能为 0** [MQTT-2.3.1-1]。
需要 packet id 的报文：QoS 1/2 的 PUBLISH、PUBACK、PUBREC、PUBREL、PUBCOMP、
SUBSCRIBE、SUBACK、UNSUBSCRIBE、UNSUBACK。

### 2.4 主题名与主题过滤器

- **Topic Name**（PUBLISH / Will）[MQTT-3.3.2]：至少 1 个字符 [MQTT-4.7.3-1]，
  不能包含通配符 `+` `#` [MQTT-3.3.2-2]。
- **Topic Filter**（SUBSCRIBE / UNSUBSCRIBE）[MQTT-4.7.3]：
  - 至少 1 个字符；
  - `#` 只能是最后一层，且必须独占一层（`sport/#` 合法，`sport#`、`a/#/b` 非法）[MQTT-4.7.3-2]；
  - `+` 必须独占一层（`sport/+/x` 合法，`sport+` 非法）[MQTT-4.7.3-3]。
- 匹配规则 [MQTT-4.7.1]：`+` 匹配恰好一层；`#` 匹配零层或多层（`sport/#` 也匹配父级 `sport`）。
- `$` 开头的主题不被首层通配符匹配 [MQTT-4.7.2-1]：`#`、`+/x` 不匹配 `$SYS/x`，但 `$SYS/#` 可以。

---

## 3. 14 种报文逐字节表解

下面每个报文都给出一组"黄金字节"（与 `broker/mqtt/*_test.go` 里的 `checkGolden` 一致，
并且经过 mochi 交叉验证）。你可以照着字节表自己手算一遍。

### 3.1 CONNECT（类型 1，flags 0）[MQTT-3.1]

可变头：

| 字段 | 长度 | 说明 |
|---|---|---|
| Protocol Name | UTF-8 字符串 | 必须是 `"MQTT"`（`00 04 4D 51 54 54`）[MQTT-3.1.2-1] |
| Protocol Level | 1 字节 | 3.1.1 为 `04` [MQTT-3.1.2-2]；级别 3 的 3.1 客户端应回 CONNACK 0x01 |
| Connect Flags | 1 字节 | 见下方位布局 |
| Keep Alive | 2 字节 | 秒；0 表示不启用 keepalive |

Connect Flags 位布局：

```
 bit7 User Name Flag    bit6 Password Flag    bit5 Will Retain
 bit4-3 Will QoS        bit2 Will Flag        bit1 Clean Session
 bit0 Reserved（必须为 0）[MQTT-3.1.2-3]
```

约束：

- Will Flag=0 时 Will QoS 必须为 0 [MQTT-3.1.2-13]，Will Retain 必须为 0 [MQTT-3.1.2-15]；
- Will QoS 不能为 3 [MQTT-3.1.2-14]；
- User Name Flag=0 时 Password Flag 必须为 0 [MQTT-3.1.2-22]。

载荷（顺序固定）：

| 字段 | 存在条件 | 格式 |
|---|---|---|
| Client Identifier | 总是 | UTF-8 字符串（可为空，见 `docs/session.md`） |
| Will Topic | Will Flag=1 | UTF-8 字符串（按 topic name 校验） |
| Will Message | Will Flag=1 | 二进制数据 |
| User Name | User Name Flag=1 | UTF-8 字符串 |
| Password | Password Flag=1 | 二进制数据 |

**实际字节示例**（ClientId=`mqtt-lab`，CleanSession=1，KeepAlive=60，无遗嘱/无认证）：

```
10 14                         固定头：类型 1<<4 | flags 0 = 0x10；剩余长度 0x14 = 20
00 04 4D 51 54 54             协议名：长度 4，"MQTT"
04                            协议级别 4
02                            Connect Flags：CleanSession=1（bit1）
00 3C                         Keep Alive = 60
00 08 6D 71 74 74 2D 6C 61 62  ClientId：长度 8，"mqtt-lab"
```

总长 22 字节：固定头 2 字节 + 剩余 20 字节。可变头 10 字节 + 载荷 10 字节 = 20 ✓。

带遗嘱 + 用户名密码的示例（`broker/mqtt/connect_test.go`）：

```
10 1E 00 04 4D 51 54 54 04 EC 00 0A 00 02 63 31
      00 03 77 2F 74 00 03 62 79 65 00 01 75 00 01 70
```

`flags=0xEC = 1110 1100`：UserName=1、Password=1、WillRetain=1、WillQoS=1(01)、
WillFlag=1、CleanSession=0。载荷依次是 `c1`、`w/t`、`bye`、`u`、`p`。

实现对照：

- 我们：`broker/mqtt/connect.go`（`Connect.Encode/decodeConnect`）
- mochi：`packets/packets.go` 的 `ConnectEncode/ConnectDecode/ConnectValidate`
- 服务端处理：mochi `server.go` 的 `validateConnect`、`inheritClientSession`、`processConnect`

### 3.2 CONNACK（类型 2，flags 0）[MQTT-3.2]

固定头 `0x20`，剩余长度固定 2：

| Byte | 字段 | 说明 |
|---|---|---|
| 1 | Connect Acknowledge Flags | bit0 = Session Present；bit7-1 保留必须为 0 [MQTT-3.2.2-1] |
| 2 | Connect Return Code | 见下表 |

| 返回码 | 含义 |
|---|---|
| `00` | 连接接受 |
| `01` | 不支持的协议版本 |
| `02` | Client Identifier 被拒绝 |
| `03` | 服务端不可用 |
| `04` | 用户名或密码错误 |
| `05` | 未授权 |

返回码非 0 时 Session Present 必须为 0 [MQTT-3.2.2-4]。

黄金字节：`20 02 01 00`（Session Present=1，接受）；`20 02 00 02`（ClientId 被拒）。
实现对照：`broker/mqtt/connack.go` ↔ mochi `ConnackEncode/ConnackDecode`、`server.go` 的 `SendConnack`。

### 3.3 PUBLISH（类型 3）[MQTT-3.3]

固定头第 1 字节：`0x30 | DUP<<3 | QoS<<1 | RETAIN`。

可变头：

| 字段 | 条件 | 说明 |
|---|---|---|
| Topic Name | 总是 | UTF-8 字符串；非空、不含通配符 [MQTT-3.3.2-1/2] |
| Packet Identifier | QoS > 0 | 2 字节，非 0 [MQTT-2.3.1] |

载荷：剩余全部字节，可以是 0 字节；空 payload 且 RETAIN=1 表示清除该 topic 的保留消息 [MQTT-3.3.1-10]。

黄金字节：

```
QoS 0，topic "a/b"，payload "hi"：
30 07 00 03 61 2F 62 68 69

QoS 1 + RETAIN，topic "sport/tennis"，packet id 10，payload "x"：
33 11 00 0C 73 70 6F 72 74 2F 74 65 6E 6E 69 73 00 0A 78

QoS 2 + DUP，topic "t"，packet id 1，空 payload：
3C 05 00 01 74 00 01
```

> 注意第二组：`"sport/tennis"` 是 12 个字符（5+1+6），长度是 `0x0C`；
> 剩余长度 = 2 + 12 + 2 + 1 = 17 = `0x11`。这组字节与 mochi 编码结果逐字节相同。

实现对照：`broker/mqtt/publish.go` ↔ mochi `PublishEncode/PublishDecode/PublishValidate`。

### 3.4 PUBACK / PUBREC / PUBCOMP（类型 4/5/7，flags 0）[MQTT-3.4/3.5/3.7]

固定头分别为 `0x40` / `0x50` / `0x70`，剩余长度固定 2，报文体只有 2 字节 Packet Identifier。

黄金字节（packet id = 10 = `0x000A`）：`40 02 00 0A`、`50 02 00 0A`、`70 02 00 0A`。

实现对照：`broker/mqtt/puback.go`、`pubrec.go`、`pubcomp.go` ↔ mochi `encodePubAckRelRecComp`。

### 3.5 PUBREL（类型 6，flags 必须为 2）[MQTT-3.6]

固定头 `0x62`（`0110 0010`）[MQTT-3.6.1-1]，剩余长度 2，Packet Identifier。
flags 写成 `0x60` 或带 DUP 位都是畸形。

黄金字节：`62 02 00 0A`。实现对照：`broker/mqtt/pubrel.go`。

### 3.6 SUBSCRIBE（类型 8，flags 必须为 2）[MQTT-3.8]

固定头 `0x82`（`1000 0010`）[MQTT-3.8.1-1]。

| 字段 | 长度 | 说明 |
|---|---|---|
| Packet Identifier | 2 字节 | 非 0 |
| Payload | 至少 1 对 | 每对 = Topic Filter（UTF-8 字符串）+ 请求 QoS（1 字节） |

请求 QoS 字节：高 6 位保留必须为 0，低 2 位只能是 0/1/2 [MQTT-3.8.3-4]；
至少要有 1 个过滤器 [MQTT-3.8.3-3]。

黄金字节：packet id 1，`a/b`@QoS1、`c/#`@QoS2：

```
82 0E 00 01 00 03 61 2F 62 01 00 03 63 2F 23 02
```

实现对照：`broker/mqtt/subscribe.go` ↔ mochi `SubscribeEncode/SubscribeDecode`。

### 3.7 SUBACK（类型 9，flags 0）[MQTT-3.9]

固定头 `0x90`，Packet Identifier + 每个过滤器一个返回码（顺序与 SUBSCRIBE 相同）：

| 返回码 | 含义 |
|---|---|
| `00` / `01` / `02` | 授予的最大 QoS |
| `80` | 失败 [MQTT-3.9.3-2] |

黄金字节：`90 04 00 01 01 80`（第 1 项授予 QoS1，第 2 项失败）。
实现对照：`broker/mqtt/suback.go`。

### 3.8 UNSUBSCRIBE（类型 10，flags 必须为 2）[MQTT-3.10]

固定头 `0xA2` [MQTT-3.10.1-1]，Packet Identifier + 一个或多个 Topic Filter（UTF-8 字符串）。

黄金字节：packet id 7，取消 `a/b` 与 `c/#`：

```
A2 0C 00 07 00 03 61 2F 62 00 03 63 2F 23
```

实现对照：`broker/mqtt/unsubscribe.go`。

### 3.9 UNSUBACK（类型 11，flags 0）[MQTT-3.11]

固定头 `0xB0`，剩余长度 2，只有 Packet Identifier。黄金字节：`B0 02 00 07`。

### 3.10 PINGREQ / PINGRESP（类型 12/13，flags 0）[MQTT-3.12/3.13]

固定头 `0xC0` / `0xD0`，剩余长度 0。黄金字节：`C0 00`、`D0 00`。

### 3.11 DISCONNECT（类型 14，flags 0）[MQTT-3.14]

固定头 `0xE0`，剩余长度 0。黄金字节：`E0 00`。
收到 DISCONNECT 后服务端必须丢弃遗嘱，不能发布 [MQTT-3.14.4-3]。

---

## 4. 畸形报文校验清单

`broker/mqtt` 的测试对每种报文都覆盖了截断、超长、保留位错误；`fuzz_test.go` 的
`FuzzDecode` 用任意字节流保证 Decode 不 panic。规则汇总：

| 规则 | 规范 | 我们的处理（`broker/mqtt`） | mochi 的处理（broker 实际运行时） |
|---|---|---|---|
| 固定头保留位/flags 错误 | [MQTT-2.2.2] | `decodeBody` 报错 | `FixedHeader.Decode` 报错 → 断开 |
| 剩余长度 >4 字节 / 截断 | [MQTT-2.2.3] | `ErrRemainingLengthTooLong` / `ErrMalformedPacket` | `DecodeLength` 报错 → 断开 |
| UTF-8 非法 / 含 U+0000 | [MQTT-1.5.3] | `ValidateUTF8` 报错 | `decodeString` 报错 → 断开 |
| PUBLISH topic 空/含通配符 | [MQTT-3.3.2-1/2] | 解码时报错 | `PublishValidate` 报错 → 断开（日志 `topic contains wildcards`） |
| SUBSCRIBE filter 非法（如 `a/#/b`） | [MQTT-4.7.3-2] | 解码时报错 | 回 SUBACK `0x80` 拒绝该订阅（见下） |
| packet id = 0 | [MQTT-2.3.1-1] | `requirePacketID` 报错 | 各 Decode/Validate 报错 → 断开 |
| QoS 3 / QoS0 带 DUP | [MQTT-3.3.1-2/4] | 报错 | `FixedHeader.Decode`/`PublishValidate` 报错 → 断开 |

一处**有意的差异**：对非法订阅过滤器 `a/#/b`，我们的编解码包在解码阶段就拒绝（因为
`ValidateTopicFilter` 很严格）；mochi 允许它走到业务层，然后用 SUBACK 失败码 `0x80`
拒绝该订阅（互通测试 `interop/run.sh` 的 bad-filter 用例实际观察到的字节是
`90 03 00 01 80`）。两种做法都不会让非法订阅生效，只是错误反馈方式不同。

---

## 5. 交叉验证测试（我们 vs mochi）

文件：`broker/mqtt/cross_mochi_test.go`。

- `TestCrossGoldenWithMochi`：18 组固定样例（覆盖全部 14 种报文，含遗嘱、认证、多过滤器、空 payload）：
  1. 我们的 `Encode` 字节与 mochi 编码结果**逐字节相同**；
  2. 用 mochi 解码我们的字节，字段一致；
  3. 用我们的 `Decode` 解码 mochi 的字节，字段一致。
- `TestCrossRandomWithMochi`：随机生成 224 组报文（14 种类型 × 16 组，覆盖随机 QoS/RETAIN/DUP、
  随机 topic/filter、二进制 payload、遗嘱/用户名密码组合等），做同样三步校验。
- `TestRemainingLengthCrossMochi`：10 个边界值（含 100005、268435455）与 mochi 的 `DecodeLength` 互相对照。

运行输出：

```
$ go test ./broker/mqtt -run Cross -v
=== RUN   TestCrossGoldenWithMochi
--- PASS: TestCrossGoldenWithMochi (0.00s)
=== RUN   TestCrossRandomWithMochi
    cross_mochi_test.go:573: 交叉验证通过：224 组随机报文 + 18 组固定样例，覆盖全部 14 种报文，字节与字段均与 mochi 一致
--- PASS: TestCrossRandomWithMochi (0.00s)
=== RUN   TestRemainingLengthCrossMochi
--- PASS: TestRemainingLengthCrossMochi (0.00s)
PASS
```
