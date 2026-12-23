# App ↔ Go broker 真机联调记录

联调对象：`android/` 的 MqttLab（Kotlin + Compose + HiveMQ MQTT Client）↔ `cmd/mqttd`（基于 mochi-mqtt 的 MQTT 3.1.1 broker），
中间用 `cmd/mqttsniff` 做过一次全流量抓包，最后还验证了去掉代理直连和同一 Wi-Fi 局域网直连。

- 日期：2026-12-23
- 真机：OnePlus PHK110，序列号 `c0857d8`，Android 16（SDK 36）
- App：debug APK（`android/app/build/outputs/apk/debug/app-debug.apk`，包名 `com.eggacher.mqttlab`，ClientId `android-9fbd1167`）
- Mac：IP `192.168.2.16`；手机 Wi-Fi IP `192.168.2.15`（SSID `HysonLam-5G`，同网段，`ping 192.168.2.16` 通）
- 工具：`go1.26.3`，`bin/mqttd`、`bin/mqttsniff`、`bin/mqttc`（均由 `origin/main` 现场构建）
- 事件日志：`mqttd -debug -trace`（stdout）；抓包日志：`mqttsniff -hex`（stdout）

## 结果矩阵

| # | 验证项 | 结果 | 关键证据 |
|---|---|---|---|
| 1 | `mqttd -addr 127.0.0.1:1883 -debug -trace` 启动，App 经 mqttsniff 连接 | **PASS** | eventlog `CONNECT → AUTH → SESSION_ESTABLISHED → PACKET_SENT CONNACK`；sniff `C->B CONNECT`（含 raw 字节）与 `B->C CONNACK raw[4]=20 02 00 00`；App `Connected / CONNACK: SUCCESS` |
| 2 | App 订阅 `lab/#` QoS 1；`mqttc pub` 发 `lab/to-phone`，App 收到 | **PASS** | eventlog `SUBSCRIBE` / `SUBSCRIBED reason_codes=[1]`；sniff `SUBSCRIBE` + `SUBACK return_codes=[1]`；App 消息时间线出现 `hi from mqttc` |
| 3 | App 发布 QoS 1 到 `lab/from-phone`，`mqttc sub -t 'lab/#' -v` 收到 | **PASS** | eventlog `PUBLISH_RECV → PACKET_SENT PUBACK → QOS_COMPLETE`；`mqttc sub` 收到 JSON 消息；App 显示 `QoS 1 发布成功：收到 PUBACK 确认` |
| 4 | App 发布 QoS 2，eventlog / sniff 看到 PUBREC / PUBREL / PUBCOMP | **PASS** | eventlog `PUBLISH_RECV(qos=2) → PUBREC → PUBREL → PUBCOMP → QOS_COMPLETE`；sniff `PUBLISH flags=0x4`、`PUBREC`、`PUBREL flags=0x2`、`PUBCOMP`；App 显示握手完成 |
| 5 | App 发布 retain 到 `lab/retained`，新 `mqttc sub` 立刻收到；空 payload 清除后收不到 | **PASS** | eventlog `RETAIN_SET result=1`；新 `mqttc sub -t lab/retained -q 1 -v` 收到 `"retain":true`；清除后 `RETAIN_SET result=-1`，新订阅只有“已订阅”无消息 |
| 6 | App 开遗嘱 `lab/will`，force-stop 后 `mqttc sub -t lab/will` 收到；手动 Disconnect 不发遗嘱 | **PASS** | force-stop：`WILL → WILL_SENT → DISCONNECT ... will=true`（修复后），`mqttc sub` 收到 `lab/will android-client-offline`；手动 Disconnect：`DISCONNECT ... will=false`，观察者无消息 |
| 7 | 去掉 mqttsniff，`adb reverse tcp:1883 tcp:1883` 直连重做第 2、3 项 | **PASS** | 直连收到 `hi from mqttc direct`；App 直连发布 QoS 1，另一 `mqttc sub -t 'lab/#' -v` 收到 `lab/from-phone hello from MqttLab`；eventlog 仍有 `PUBLISH_RECV → PUBACK → QOS_COMPLETE` |
| 8 | 局域网直连：`mqttd -addr :1883`，App 快速填充 `192.168.2.16:1883`，重做第 2 项 | **PASS** | eventlog `CONNECT remote="192.168.2.15:38328"`、`SUBSCRIBED ... lab/#@qos1 reason_codes=[1]`；`mqttc pub` 的 `hi from mqttc lan` 出现在 App 时间线 |

没有 SKIP 项。`mqttsniff` 抓包只在第 1～6 项使用（手机 `127.0.0.1:1883` → `adb reverse` → Mac `1884` → `mqttsniff` → `127.0.0.1:1883` `mqttd`）；
第 7 项直连和第 8 项局域网都没有经过代理。

## 联调步骤

### 1. 构建与安装

```bash
# Go 侧（仓库根目录）
go build -o bin/mqttd ./cmd/mqttd
go build -o bin/mqttsniff ./cmd/mqttsniff
go build -o bin/mqttc ./cmd/mqttc

# Android 侧
cd android
export JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home"
./gradlew :app:assembleDebug
adb -s c0857d8 install -r app/build/outputs/apk/debug/app-debug.apk
```

### 2. 经 mqttsniff 的 USB 模式（第 1～6 项）

```bash
# 终端 A：broker
./bin/mqttd -addr 127.0.0.1:1883 -debug -trace

# 终端 B：抓包代理（监听 1884，转发到 broker 的 1883）
./bin/mqttsniff -listen :1884 -upstream 127.0.0.1:1883 -hex

# 终端 C：手机 USB 反向代理
adb -s c0857d8 reverse tcp:1883 tcp:1884
```

App 连接页：Host `127.0.0.1`、Port `1883`、Clean Session `true`、Keep Alive `60`、自动重连开、遗嘱启用 `lab/will` / QoS 1 / `android-client-offline`、打开演示模式（自动填好订阅 `lab/#` QoS 1 与发布 `lab/from-phone`）。

### 3. 直连模式（第 7 项）

```bash
# 停掉 mqttsniff，把手机 1883 直接映射到 Mac 1883
adb -s c0857d8 reverse --remove-all
adb -s c0857d8 reverse tcp:1883 tcp:1883
```

App 重新点 Connect（demo 模式会自动重新订阅 `lab/#`）。

### 4. 局域网模式（第 8 项）

```bash
# broker 监听所有网卡
./bin/mqttd -addr :1883 -debug -trace

# 确保没有残留 reverse，避免误走 USB
adb -s c0857d8 reverse --remove-all
```

App 连接页点快速填充按钮 `192.168.2.16:1883 Wi-Fi`（把 Host/Port 改成 Mac 局域网 IP），再点 Connect。
手机侧确认：`adb -s c0857d8 shell ip -4 addr show wlan0` → `192.168.2.15/24`；`ping 192.168.2.16` 通。

## 逐项记录与证据

### 1. 连接（CONNECT → CONNACK）

操作：启动 `mqttd -addr 127.0.0.1:1883 -debug -trace` 与 `mqttsniff`，App 连接 `127.0.0.1:1883`。

结果：App 状态条变绿 `Connected`，第二行 `CONNACK: SUCCESS（0x00）· Session Present=false（新会话）`；mqttsniff 代理建立并抓到完整 CONNECT（带遗嘱）。

eventlog 摘录（`mqttd` 日志 10:48:58）：

```text
10:48:58.066931 event=PACKET_READ client="" type=CONNECT packet_id=0 topic="" qos=0 retain=false dup=false remaining_length=62
10:48:58.067005 event=CONNECT client="android-9fbd1167" remote="127.0.0.1:58376" protocol_version=4 clean_session=true keepalive=60 client_id="android-9fbd1167" username="" will=true will_topic="lab/will" will_qos=1 will_retain=false will_payload_len=22 will_payload=61 6e 64 72 6f 69 64 2d 63 6c 69 65 6e 74 2d 6f 66 66 6c 69 6e 65
10:48:58.067064 event=AUTH client="android-9fbd1167" remote="127.0.0.1:58376" username="" password_set=false decision=deferred_to_auth_hook
10:48:58.067089 event=SESSION_ESTABLISH client="android-9fbd1167" clean_session=true keepalive=60
10:48:58.067149 event=PACKET_SENT client="android-9fbd1167" type=CONNACK bytes=4 remaining_length=2
10:48:58.067166 event=SESSION_ESTABLISHED client="android-9fbd1167" clean_session=true keepalive=60 subscriptions=0 inflight=0
```

sniff 摘录（10:48:58，`conn=1`）：

```text
10:48:58.065092 conn=1 已建立代理: 127.0.0.1:58375 ↔ 127.0.0.1:1883
10:48:58.066700 conn=1 C->B CONNECT flags=0x0 remaining_length=62 protocol=MQTT/4 clean_session=true keep_alive=60 client_id="android-9fbd1167" username=false password=false will={topic="lab/will" qos=1 retain=false payload_len=22 ...}
10:48:58.066768 conn=1 C->B raw[64]=10 3e 00 04 4d 51 54 54 04 0e 00 3c 00 10 61 6e 64 72 6f 69 64 2d 39 66 62 64 31 31 36 37 00 08 6c 61 62 2f 77 69 6c 6c 00 16 61 6e 64 72 6f 69 64 2d 63 6c 69 65 6e 74 2d 6f 66 66 6c 69 6e 65
10:48:58.067198 conn=1 B->C CONNACK flags=0x0 remaining_length=2 session_present=false return_code=0x00(accepted)
10:48:58.067221 conn=1 B->C raw[4]=20 02 00 00
```

对照规范：`10` 是 CONNECT 固定头，`3e` = 剩余长度 62，`00 04 4d 51 54 54` = "MQTT"，`04` = 协议级别 4（MQTT 3.1.1），`0e` = flags（CleanSession + Will Flag + Will QoS 1），`00 3c` = Keep Alive 60，后面是 ClientId 与 Will Topic/Payload。

截图：`integration/01-connected.png`（Connected + CONNACK + 遗嘱配置）。

### 2. App 订阅 `lab/#`，`mqttc pub` → App 收到

操作：连接时演示模式自动订阅 `lab/#` QoS 1；随后执行

```bash
./bin/mqttc pub -h 127.0.0.1:1883 -t lab/to-phone -m 'hi from mqttc' -q 1
```

输出：`mqttc pub: 已发布 topic="lab/to-phone" qos=1 retain=false payload_len=13`。

结果：订阅列表显示 `SUBACK: 授予 QoS 1（请求 QoS 1）`；消息时间线出现 `收 lab/to-phone / QoS 1 / retain=false / hi from mqttc`。

eventlog 摘录：

```text
10:48:58.078215 event=PACKET_READ client="android-9fbd1167" type=SUBSCRIBE packet_id=65526 ... filters=[lab/#@qos1] remaining_length=10
10:48:58.078316 event=SUBSCRIBE client="android-9fbd1167" packet_id=65526 subscriptions=[lab/#@qos1]
10:48:58.078385 event=SUBSCRIBED client="android-9fbd1167" packet_id=65526 subscriptions=[lab/#@qos1] reason_codes=[1]
10:48:58.078434 event=PACKET_SENT client="android-9fbd1167" type=SUBACK bytes=5 remaining_length=3
10:50:01.605260 event=PUBLISH_RECV client="mqttc-pub-56215c2c" type=PUBLISH packet_id=1 topic="lab/to-phone" qos=1 retain=false dup=false payload_len=13 payload=68 69 20 66 72 6f 6d 20 6d 71 74 74 63
10:50:01.605383 event=QOS_PUBLISH client="android-9fbd1167" type=PUBLISH topic="lab/to-phone" qos=1 retain=false dup=false packet_id=1 ...
10:50:01.605574 event=PACKET_SENT client="android-9fbd1167" type=PUBLISH bytes=31 remaining_length=29
10:50:01.618592 event=PACKET_READ client="android-9fbd1167" type=PUBACK packet_id=1 ...
10:50:01.618626 event=QOS_COMPLETE client="android-9fbd1167" type=PUBACK topic="" qos=0 packet_id=1
```

sniff 摘录：

```text
10:48:58.077899 conn=1 C->B SUBSCRIBE flags=0x2 remaining_length=10 packet_id=65526 subscriptions=[lab/#@qos1]
10:48:58.078047 conn=1 C->B raw[12]=82 0a ff f6 00 05 6c 61 62 2f 23 01
10:48:58.078468 conn=1 B->C SUBACK flags=0x0 remaining_length=3 packet_id=65526 return_codes=[1]
10:48:58.078489 conn=1 B->C raw[5]=90 03 ff f6 01
10:50:01.605764 conn=1 B->C PUBLISH flags=0x2 remaining_length=29 dup=false qos=1 retain=false packet_id=1 topic="lab/to-phone" payload_len=13 payload=68 69 20 66 72 6f 6d 20 6d 71 74 74 63
10:50:01.618429 conn=1 C->B PUBACK flags=0x0 remaining_length=2 packet_id=1
```

截图：`integration/02-subscribe-suback.png`、`integration/03-incoming-message.png`。

### 3. App 发布 QoS 1 到 `lab/from-phone`，`mqttc sub -t 'lab/#' -v` 收到

操作：启动观察者

```bash
./bin/mqttc sub -h 127.0.0.1:1883 -t 'lab/#' -v
# mqttc sub: 已订阅 "lab/#"，授予 QoS 0（Ctrl-C 退出）
```

App 发布页 Topic `lab/from-phone`、Payload `hello from MqttLab`、QoS 1、Retain off，点 Publish。

结果：App 显示 `发布确认 / QoS 1 发布成功：收到 PUBACK 确认`；`mqttc sub` 输出（因为 `mqttc sub` 默认请求 QoS 0，按 MQTT 规范 QoS 降级为 0 投递）：

```json
{"topic":"lab/from-phone","qos":0,"retain":false,"dup":false,"packet_id":0,"payload":"hello from MqttLab","bytes":18}
```

eventlog 摘录（10:50:41，App 作为发布者）：

```text
10:50:41.033597 event=PACKET_READ client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/from-phone" qos=1 retain=false dup=false payload_len=18 payload=68 65 6c 6c 6f 20 66 72 6f 6d 20 4d 71 74 74 4c 61 62 remaining_length=36
10:50:41.033636 event=PUBLISH_RECV client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/from-phone" qos=1 retain=false dup=false payload_len=18 ...
10:50:41.033711 event=PACKET_SENT client="android-9fbd1167" type=PUBACK bytes=4 remaining_length=2
10:50:41.033721 event=QOS_COMPLETE client="android-9fbd1167" type=PUBACK topic="" qos=0 packet_id=1
10:50:41.033785 event=PUBLISHED client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/from-phone" qos=1 retain=false dup=false payload_len=18 ...
```

sniff 摘录：

```text
10:50:41.033405 conn=1 C->B PUBLISH flags=0x2 remaining_length=36 dup=false qos=1 retain=false packet_id=1 topic="lab/from-phone" payload_len=18 ...
10:50:41.033752 conn=1 B->C PUBACK flags=0x0 remaining_length=2 packet_id=1
10:50:41.033881 conn=1 B->C PUBLISH flags=0x2 remaining_length=36 dup=false qos=1 retain=false packet_id=2 topic="lab/from-phone" payload_len=18 ...
10:50:41.077542 conn=1 C->B PUBACK flags=0x0 remaining_length=2 packet_id=2
```

截图：`integration/04-publish-qos1.png`。

### 4. App 发布 QoS 2

操作：App 发布页选 QoS 2（Topic `lab/from-phone`），点 Publish。

结果：App 显示 `发布确认 / QoS 2 发布成功：完成 PUBREC → PUBREL → PUBCOMP 握手`；日志清楚看到四步握手。

eventlog 摘录（10:51:08）：

```text
10:51:08.701033 event=PUBLISH_RECV client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/from-phone" qos=2 retain=false dup=false payload_len=18 ...
10:51:08.701061 event=PACKET_ENCODE client="android-9fbd1167" type=PUBREC packet_id=1 ...
10:51:08.701085 event=PACKET_SENT client="android-9fbd1167" type=PUBREC bytes=4 remaining_length=2
10:51:08.706627 event=PACKET_READ client="android-9fbd1167" type=PUBREL packet_id=1 topic="" qos=1 retain=false dup=false remaining_length=2
10:51:08.706711 event=PACKET_SENT client="android-9fbd1167" type=PUBCOMP bytes=4 remaining_length=2
10:51:08.706727 event=QOS_COMPLETE client="android-9fbd1167" type=PUBREL topic="" qos=1 packet_id=1
```

sniff 摘录：

```text
10:51:08.700760 conn=1 C->B PUBLISH flags=0x4 remaining_length=36 dup=false qos=2 retain=false packet_id=1 topic="lab/from-phone" ...
10:51:08.701129 conn=1 B->C PUBREC flags=0x0 remaining_length=2 packet_id=1
10:51:08.706428 conn=1 C->B PUBREL flags=0x2 remaining_length=2 packet_id=1
10:51:08.706797 conn=1 B->C PUBCOMP flags=0x0 remaining_length=2 packet_id=1
```

截图：`integration/05-publish-qos2.png`。

### 5. Retain 发布 / 新订阅立即收到 / 空 payload 清除

操作：

1. App 发布页把 Topic 改为 `lab/retained`，打开 Retain，点 Publish（QoS 2）。
2. 启动新订阅者：`./bin/mqttc sub -h 127.0.0.1:1883 -t 'lab/retained' -q 1 -v`。
3. 清除保留消息：`./bin/mqttc pub -h 127.0.0.1:1883 -t lab/retained -m '' -q 1 -r`。
4. 再启动一次 `mqttc sub -t 'lab/retained' -q 1 -v` 确认收不到消息。

结果：

- 第 2 步新订阅者立即收到（`retain:true`）：

  ```json
  {"topic":"lab/retained","qos":1,"retain":true,"dup":false,"packet_id":1,"payload":"hello from MqttLab","bytes":18}
  ```

- 第 4 步新订阅者只打印 `mqttc sub: 已订阅 "lab/retained"，授予 QoS 1（Ctrl-C 退出）`，没有收到消息。

eventlog 摘录：

```text
# 发布 retain（10:52:00）
10:52:00.684930 event=PACKET_READ client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/retained" qos=2 retain=true dup=false payload_len=18 ... remaining_length=34
10:52:00.684985 event=PUBLISH_RECV client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/retained" qos=2 retain=true ...
10:52:00.685048 event=RETAIN_SET client="android-9fbd1167" topic="lab/retained" qos=2 retain=true payload_len=18 payload=68 65 6c 6c 6f 20 66 72 6f 6d 20 4d 71 74 74 4c 61 62 result=1
# 新订阅者拿到保留消息（10:52:11）
10:52:11.971576 event=SUBSCRIBED client="mqttc-sub-4af19123" packet_id=1 subscriptions=[lab/retained@qos1] reason_codes=[1]
10:52:11.971827 event=QOS_PUBLISH client="mqttc-sub-4af19123" type=PUBLISH topic="lab/retained" qos=1 retain=true dup=false packet_id=1 ...
10:52:11.971941 event=RETAIN_SENT client="mqttc-sub-4af19123" topic="lab/retained" qos=2 retain=true packet_id=0 payload_len=18 ...
# 清除保留消息（10:52:21）
10:52:21.857374 event=PUBLISH_RECV client="mqttc-pub-8ff22c0e" type=PUBLISH packet_id=1 topic="lab/retained" qos=1 retain=true dup=false payload_len=0 payload=""
10:52:21.857392 event=RETAIN_SET client="mqttc-pub-8ff22c0e" topic="lab/retained" qos=1 retain=true payload_len=0 payload="" result=-1
```

sniff 摘录：

```text
10:52:00.684661 conn=1 C->B PUBLISH flags=0x5 remaining_length=34 dup=false qos=2 retain=true packet_id=1 topic="lab/retained" payload_len=18 ...
10:52:00.685296 conn=1 B->C PUBLISH flags=0x2 remaining_length=34 dup=false qos=1 retain=false packet_id=4 topic="lab/retained" payload_len=18 ...
```

说明：清除保留消息时，broker 仍会把这条空 payload、`retain=false` 的实时 PUBLISH 投递给当时的在线订阅者（App 时间线会多一条空消息），这是 MQTT 规范行为；
新订阅者不会收到任何保留消息。`RETAIN_SET result=-1` 是 mochi 内部“删除了原有保留消息”的结果码（eventlog 注释已同步修正）。

截图：`integration/06-publish-retain.png`。

### 6. 遗嘱（Will）：force-stop 触发，手动 Disconnect 不触发

操作：

1. App 连接参数启用遗嘱：Topic `lab/will`、Payload `android-client-offline`、QoS 1、Retain off（CONNECT 日志里 `will=true`）。
2. 启动观察者 `./bin/mqttc sub -h 127.0.0.1:1883 -t 'lab/will' -q 1 -v`。
3. 手动点 App 的 Disconnect（发送 DISCONNECT 正常断开）。
4. 重新点 Connect 建立带遗嘱的连接，再启动观察者，执行 `adb -s c0857d8 shell am force-stop com.eggacher.mqttlab`。

结果：

- 手动 Disconnect：观察者只打印“已订阅”，没有遗嘱消息；eventlog：

  ```text
  10:52:45.922502 event=PACKET_READ client="android-9fbd1167" type=DISCONNECT packet_id=0 topic="" qos=0 retain=false dup=false remaining_length=0
  10:52:45.922676 event=DISCONNECT client="android-9fbd1167" error="" expire=true clean_session=true will=false
  ```

- force-stop（修复后，`mqttd-lan2.log` 11:03:20）：`mqttc sub` 收到

  ```json
  {"topic":"lab/will","qos":1,"retain":false,"dup":false,"packet_id":1,"payload":"android-client-offline","bytes":22}
  ```

  eventlog：

  ```text
  11:03:20.501969 event=WILL client="android-9fbd1167" topic="lab/will" qos=1 retain=false payload_len=22 payload=61 6e 64 72 6f 69 64 2d 63 6c 69 65 6e 74 2d 6f 66 66 6c 69 6e 65
  11:03:20.502276 event=WILL_SENT client="android-9fbd1167" type=PUBLISH packet_id=0 topic="lab/will" qos=1 retain=false dup=false payload_len=22 ...
  11:03:20.503078 event=DISCONNECT client="android-9fbd1167" error="read tcp 192.168.2.16:1883->192.168.2.15:47398: read: connection reset by peer" expire=true clean_session=true will=true
  ```

注意事件顺序：mochi 在 `cl.Read` 返回错误后先调用 `sendLWT`（触发 `OnWill` / `OnWillSent`），再调用 `OnDisconnect`，
所以日志顺序是 `WILL` → `WILL_SENT` → `DISCONNECT ... will=true`，而不是先 DISCONNECT。详见下文“踩到的问题 1”。

### 7. 去掉 mqttsniff 直连（`adb reverse tcp:1883 tcp:1883`）

操作：

```bash
kill <mqttsniff pid>                       # 1884 端口关闭
adb -s c0857d8 reverse --remove-all
adb -s c0857d8 reverse tcp:1883 tcp:1883   # UsbFfs tcp:1883 tcp:1883
```

- 重做第 2 项：`./bin/mqttc pub -h 127.0.0.1:1883 -t lab/to-phone -m 'hi from mqttc direct' -q 1`（输出 `已发布 ... payload_len=20`），
  App 时间线出现 `收 lab/to-phone / hi from mqttc direct`。
- 重做第 3 项：App 发布页恢复 Topic `lab/from-phone`、QoS 1、Retain off，启动 `./bin/mqttc sub -h 127.0.0.1:1883 -t 'lab/#' -v` 后点 Publish：

  ```json
  {"topic":"lab/from-phone","qos":0,"retain":false,"dup":false,"packet_id":0,"payload":"hello from MqttLab","bytes":18}
  ```

  eventlog（10:57:05，直连，没有 sniff 日志）：

  ```text
  10:57:05.500459 event=PUBLISH_RECV client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/from-phone" qos=1 retain=false dup=false payload_len=18 ...
  10:57:05.500575 event=PACKET_SENT client="android-9fbd1167" type=PUBACK bytes=4 remaining_length=2
  10:57:05.500599 event=QOS_COMPLETE client="android-9fbd1167" type=PUBACK topic="" qos=0 packet_id=1
  ```

### 8. 局域网直连（`mqttd -addr :1883` + `192.168.2.16:1883`）

操作：重启 broker 为 `./bin/mqttd -addr :1883 -debug -trace`，`adb reverse --remove-all`；App 连接页点快速填充 `192.168.2.16:1883 Wi-Fi`（SharedPreferences 里 host 变为 `192.168.2.16`），点 Connect。

结果：App 状态条 `Connected`，`tcp://192.168.2.16:1883`，CONNACK SUCCESS；eventlog 里手机来源地址是 Wi-Fi 的 `192.168.2.15`（不是 `127.0.0.1`）：

```text
11:02:34.975443 event=CONNECT client="android-9fbd1167" remote="192.168.2.15:38328" protocol_version=4 clean_session=true keepalive=60 client_id="android-9fbd1167" username="" will=true will_topic="lab/will" will_qos=1 will_retain=false will_payload_len=22 ...
11:02:34.991199 event=SUBSCRIBED client="android-9fbd1167" packet_id=65526 subscriptions=[lab/#@qos1] reason_codes=[1]
```

重做第 2 项：

```bash
./bin/mqttc pub -h 127.0.0.1:1883 -t lab/to-phone -m 'hi from mqttc lan' -q 1
# mqttc pub: 已发布 topic="lab/to-phone" qos=1 retain=false payload_len=17
```

App 消息时间线出现 `收 lab/to-phone / hi from mqttc lan`；eventlog：

```text
11:02:47.443815 event=ACL client="android-9fbd1167" topic="lab/to-phone" write=false
11:02:47.443824 event=QOS_PUBLISH client="android-9fbd1167" type=PUBLISH topic="lab/to-phone" qos=1 retain=false dup=false packet_id=1 ...
11:02:47.443936 event=PACKET_ENCODE client="android-9fbd1167" type=PUBLISH packet_id=1 topic="lab/to-phone" qos=1 retain=false dup=false payload_len=17 payload=68 69 20 66 72 6f 6d 20 6d 71 74 74 63 20 6c 61 6e
```

另外在局域网连接上验证了手动 Disconnect → Connect 会重新订阅（修复后）：

```text
11:03:01.293871 event=DISCONNECT client="android-9fbd1167" error="" expire=true clean_session=true will=false
11:03:01.293918 event=UNSUBSCRIBED client="android-9fbd1167" packet_id=0 filters=[lab/#]
11:03:02.885186 event=CONNECT client="android-9fbd1167" remote="192.168.2.15:47398" ...
11:03:02.893905 event=SUBSCRIBED client="android-9fbd1167" packet_id=65526 subscriptions=[lab/#@qos1] reason_codes=[1]
```

## 踩到的问题与修复

### 1. Go 侧 eventlog：`DISCONNECT` 的 `will` 字段在遗嘱发布后误报 `will=false`

- 现象：`adb -s c0857d8 shell am force-stop com.eggacher.mqttlab` 后 eventlog 一起出现了 `WILL` 与 `WILL_SENT`，但紧随其后的 `DISCONNECT ... will=false`，与预期不符。
- 原因：mochi `sendLWT` 在发布遗嘱后执行 `atomic.StoreUint32(&cl.Properties.Will.Flag, 0)`，之后才调用 `OnDisconnect`；
  eventlog 的 `OnDisconnect` 直接读 `cl.Properties.Will.Flag`，此时永远是 0。
- 修复（`internal/hooks/eventlog/eventlog.go`）：在 `OnWill` 时用 `sync.Map` 标记该连接已触发遗嘱，`OnDisconnect` 读取并消费这个标记。
  这样手动 DISCONNECT（没有 `OnWill`）仍输出 `will=false`，force-stop/异常断开输出 `will=true`。
- 测试：`internal/hooks/eventlog/eventlog_test.go` 新增 `TestDisconnectReportsPublishedWill`，模拟 mochi 清 0 后再 OnDisconnect。
- 附带修正 `OnRetainMessage` 注释：mochi 的结果码是 `1`（保存）/ `-1`（清除原有保留消息）/ `0`（无需清除），原注释把清除写成了 `0`。

### 2. Android App：手动断开再重连后没有重新 SUBSCRIBE（本地订阅列表“假已订阅”）

- 现象：第 8 项局域网连接时，App 订阅列表显示 `lab/#` 已授予 QoS 1，但 `mqttd` 日志里新连接 `subscriptions=0`，且没有任何 `SUBSCRIBE`，导致 `mqttc pub` 的消息到不了 App。
- 原因：App 手动 Disconnect 后不清空本地订阅列表；重新 Connect 会创建新的 HiveMQ client（Clean Session=true，broker 端旧订阅已丢），
  而 `MqttManager.connect()` 只在演示模式且本地“没有已授予订阅”时才自动订阅，结果因为列表里还留着 `lab/#` 而跳过订阅。
- 修复（`android/app/src/main/java/com/eggacher/mqttlab/MqttManager.kt`）：每次 CONNECT 成功（拿到 CONNACK）后，把本地订阅列表里状态为 `Granted` 的订阅全部重新 `SUBSCRIBE` 一遍；
  演示模式的自动订阅在列表里没有时也会补上（持久会话下重复 SUBSCRIBE 也是幂等合法的）。
- 验证：修复后重装 APK，在局域网连接上手动 Disconnect → Connect，日志出现 `CONNECT` 后紧跟 `SUBSCRIBED ... lab/#@qos1 reason_codes=[1]`（见第 8 项摘录）。

### 3. 测试环境噪声：手机被同时使用

- 联调期间手机被 owner 同时使用（微信/淘宝切到前台），出现过 App 在后台时 TCP 被系统重置（`connection reset by peer`）、
  App 自动重连的情况；重新打开 App 后自动重连成功，并且修复 2 后重新订阅也正常。
- `mqttc sub` 默认请求 QoS 0，所以第 3 项观察者收到的消息 JSON 里 `qos` 是 0（QoS 降级），但 App 发布侧仍然完成了 QoS 1 的 `PUBREC/PUBACK` 流程；
  要观察 QoS 1 投递可以加 `-q 1`（第 5 项保留消息观察者即用 `-q 1` 收到 `qos:1`）。

## 清理

联调结束后已执行：

```bash
kill <mqttd pid> <mqttsniff pid>
pkill -f 'bin/mqttc sub'            # 清理所有临时订阅进程
adb -s c0857d8 reverse --remove-all
```

测试脚本没有残留 `mqttd` / `mqttsniff` / `mqttc` 进程，端口 1883/1884 均已释放。

## 截图

| 连接成功（含遗嘱配置） | 订阅 + SUBACK | App 收到 mqttc 消息 |
|---|---|---|
| ![01](integration/01-connected.png) | ![02](integration/02-subscribe-suback.png) | ![03](integration/03-incoming-message.png) |

| 发布 QoS 1（PUBACK） | 发布 QoS 2（握手完成） | 发布 Retain |
|---|---|---|
| ![04](integration/04-publish-qos1.png) | ![05](integration/05-publish-qos2.png) | ![06](integration/06-publish-retain.png) |
