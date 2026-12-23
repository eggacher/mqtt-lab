# MqttLab — MQTT 实验室 Android 客户端

`android/` 下是一个用于学习 MQTT 3.1.1 协议的实验 App：**Kotlin + Jetpack Compose（Material 3）+ HiveMQ MQTT Client**。
单 Activity、5 个底部 Tab（连接 / 订阅 / 发布 / 消息 / 直播），连接 Go 侧基于 mochi-mqtt 的 broker（`cmd/mqttd`）或开发期桩 broker（mosquitto），
把 Clean Session、Keep Alive、遗嘱（Will）、QoS 0/1/2、Retain、SUBACK 等概念直接显示在界面上。
第 5 个 Tab「直播」把手机变成 **WebRTC 摄像头端**：媒体流走 WebRTC（同一 Wi-Fi，不需要 STUN/TURN），信令复用现有 MQTT 连接，
电脑浏览器里就能看到手机摄像头的画面（浏览器观看端见仓库的 `web/`，命令行验证用 `cmd/webrtcprobe`）。

- 应用名：`MqttLab`
- 包名：`com.eggacher.mqttlab`
- `minSdk 26`，`compileSdk / targetSdk 36`
- 协议版本：固定 MQTT 3.1.1（HiveMQ `MqttClient.builder().useMqttVersion3()`，即 `MqttVersion.MQTT_3_1_1`）
- MQTT 库：`com.hivemq:hivemq-mqtt-client:1.4.2`（Maven Central 最新稳定版，纯 Java，支持 Android；不使用已停止维护的 Paho Android Service）

## 功能

### 1. 连接页

- 协议默认 `tcp://`（明文 TCP，`AndroidManifest.xml` 里开了 `usesCleartextTraffic="true"`）
- Host（默认 `127.0.0.1`）、Port（默认 `1883`）、ClientId（默认 `android-<8 位随机>`，可手动改或点「随机」）
- Username / Password（可选）
- **Clean Session** 开关：`true` = 每次新会话，断开后 broker 丢弃订阅与离线消息；`false` = broker 按 ClientId 保存会话
- **Keep Alive**（秒，默认 60）：空闲时客户端每隔这么久发 PINGREQ；broker 在 1.5 倍时间内收不到任何报文就断开并触发遗嘱
- **自动重连**开关：断开后自动重试（首次等 1s，指数退避最长 10s）；手动点 Disconnect 不会重连
- **遗嘱（Will）**：启用开关 + Will Topic / Will Payload / Will QoS / Will Retain
- **Connect / Disconnect** 按钮
- 顶部常驻**连接状态条**：`Disconnected`（灰）/ `Connecting`（琥珀）/ `Connected`（绿）/ `Reconnecting`（橙），
  第二行显示 CONNACK 返回码（`SUCCESS` / `0x01`–`0x05` 等）或异常原因；手动断开也会说明「正常 DISCONNECT 不会触发遗嘱」
- **演示模式**开关：一键填好订阅 `lab/#` 与发布 `lab/from-phone`，连接成功后自动订阅一次 `lab/#`（QoS 1），方便真机 adb 自动化
- 「快速填充」两个按钮：`127.0.0.1:1883 · USB`（adb reverse 模式）和 `192.168.2.16:1883 · Wi-Fi`（Mac 局域网 IP，可改）
- 所有连接参数与遗嘱配置用 `SharedPreferences` 记住上次输入

### 2. 订阅页

- 输入 Topic Filter + 选择 QoS（0/1/2）添加订阅
- 每条订阅展示 **SUBACK 结果**：`SUBACK: 授予 QoS x（请求 QoS y）` 或 `SUBACK: 0x80 失败（broker 拒绝订阅）`
- 列表支持取消订阅（发 UNSUBSCRIBE）；失败的订阅可点「移除」
- 支持通配符说明：`+` 匹配单层、`#` 匹配多层

### 3. 发布页

- Topic、多行 Payload（UTF-8，显示字节数）、QoS 0/1/2、Retain 开关
- Publish 按钮；QoS 0 显示「已发送（不需要确认报文）」，QoS 1 显示「发布成功：收到 PUBACK 确认」，
  QoS 2 显示「发布成功：完成 PUBREC → PUBREL → PUBCOMP 握手」；失败时显示错误原因

### 4. 消息页

- 倒序时间线（最新在前，最多保留 500 条）：方向（收 / 发）、topic、QoS、`retain=true/false`、时间（精确到毫秒）、payload 预览
- 点击任意一条弹出完整 payload 对话框（可选中复制，支持多行与中文）
- **收到的保留消息**（`RETAIN=1`）有醒目样式：琥珀色卡片边框 + `★ 保留消息` 标记 + 说明文字
- 「清空」按钮

### 5. 直播页（WebRTC 摄像头端）

电脑浏览器里看手机摄像头的方案：**WebRTC 传输视频 + MQTT 传输信令**（同一 Wi-Fi，不配 STUN/TURN）。

**功能**

- 顶部状态卡：`Disconnected · 空闲` / `Waiting · 直播中 · 等待观看端` / `Connecting · 连接中…` /
  `Connected · 观看中`（显示 `viewerId` 与连接时长）/ `错误`（含原因），第二行显示 `camId`、麦克风状态与最近一次事件
- 本地预览：`libwebrtc` 的 `SurfaceViewRenderer`（全局共享一个 `EglBase`，放在 16:9 的方框里）
- 控件：
  - **camId** 输入（默认 `phone`，必须匹配 `[a-z0-9-]{1,32}`，会记到 `SharedPreferences`；开播后不可改）
  - **开始直播** 开关：打开 → 开始采集 + 本地预览 + 订阅 `webrtc/{camId}/cmd`（QoS 1，登记进「订阅」页列表）；关闭 → 给观看端发 `bye`、退订、停止采集、释放 `PeerConnection`
  - **麦克风** 开关（默认关）：打开后收到 offer 时会多挂一条音频轨道（Opus）；观看中切换只 `setEnabled(false/true)`，不重新协商
  - **切换前/后置摄像头** 按钮（观看中可用，`CameraVideoCapturer.switchCamera`，不断流）
- 未连接 broker 时点开关会直接拒绝并提示；camId 非法会在输入框下标红并拒绝开播
- 采集参数：默认后置摄像头，`1280×720@30fps`（libwebrtc 自带 `Camera2Enumerator` + `CameraVideoCapturer` + `SurfaceTextureHelper`，不引 CameraX）

**权限**

- `CAMERA`（必需）、`RECORD_AUDIO`（开麦克风时）、`MODIFY_AUDIO_SETTINGS`（音频路由，普通权限）
- 运行时用 `ActivityResultContracts.RequestMultiplePermissions` 申请；拒绝时状态栏给出提示（相机被拒 → 无法开播；麦克风被拒 → 本次不带声音）

**信令协议要点**（与网页观看端 / `cmd/webrtcprobe` 共用的合同，字段名逐字一致）

| 主题 | 方向 | 谁订阅 | QoS |
|---|---|---|---|
| `webrtc/{camId}/cmd` | 观看端 → 摄像头端 | 摄像头端（App） | 1 |
| `webrtc/{camId}/event` | 摄像头端 → 观看端 | 观看端 | 1 |

全部 `retain=false`，payload 是 UTF-8 JSON，每条都带 `v(=1)`、`type`、`from`，`to` 指明接收方：

```json
{"v":1,"type":"offer","from":"<viewerId>","sdp":"<SDP 原文>"}
{"v":1,"type":"answer","from":"<camId>","to":"<viewerId>","sdp":"<SDP 原文>"}
{"v":1,"type":"candidate","from":"<viewerId|camId>","to":"<camId|viewerId>","candidate":"<cand>","sdpMid":"<mid|null>","sdpMLineIndex":0}
{"v":1,"type":"bye","from":"<谁发的>","to":"<谁收的>","reason":"<可选>"}
{"v":1,"type":"state","from":"<camId>","to":"<viewerId>","value":"connecting|connected|closed|error","detail":"<可选>"}
```

摄像头端（App）的行为：

1. 打开开关 → 开始采集 + 预览 + 订阅 `webrtc/{camId}/cmd`（QoS 1）
2. 收到 `offer` → 若已有观看端，先给它发 `bye(reason=replaced)` 并关掉旧 PC（**同一时刻只支持一个观看端**）
   → 新建 `RTCPeerConnection`（Unified Plan）→ 加视频轨道（麦克风开着时加音频轨道）
   → `setRemoteDescription(offer)` → `createAnswer` → `setLocalDescription` → 发 `answer`
   → 发 `state=connecting` → trickle `candidate`（answer 发出前攒下的候选在 answer 之后补发）
3. ICE `CONNECTED/COMPLETED` → 发 `state=connected`；`FAILED` → `state=error`；`CLOSED` / 断开 5 秒未恢复 → 发 `state=closed`，释放 PC 回到等待状态
4. 收到 `candidate`（`to` 是 camId）→ `addIceCandidate`（`remoteDescription` 未设置完时先缓冲）
5. 收到 `bye` → 关 PC；关开关 → 给当前观看端发 `bye(reason=stopped)`、退订、停采集、释放 PC
6. 信令**不进**「消息」时间线：`MqttManager` 按 `webrtc/` 前缀把入站消息交给 `WebrtcController`，不再写入时间线；
   「订阅」页里可以正常看到 `webrtc/phone/cmd` 这条订阅及其 `SUBACK`

**实现结构**

- `MqttManager` 新增三个最小通用能力：`publishRaw(topic, payloadBytes, qos, retain, onResult)`（不进发布页结果、不进时间线）、
  `addTopicHandler(prefix, handler)` / `removeTopicHandler(prefix)`（按主题前缀分发入站消息，命中后不进时间线）、`isConnected`
- `webrtc/WebrtcSignaling.kt`：协议编解码（`org.json`，不引 kotlinx.serialization）
- `webrtc/WebrtcController.kt`：PeerConnection 生命周期 + 采集 + 预览 + 信令收发；**所有 PeerConnection 操作串行在主线程执行**
  （HiveMQ 的入站回调、libwebrtc 的 `SdpObserver` / `PeerConnection.Observer` 回调先 `post` 到主线程，避免在 signaling 线程里重入 `createAnswer`）；
  日志 tag `WebrtcController`
- `PeerConnectionFactory` 在直播页首次开播时初始化，App 退出（`ViewModel.onCleared`）时连共享 `EglBase` 一起释放
- 旋转/后台：`Activity` 会重建，但 `WebrtcController` 在 `ViewModel` 里存活 → PC 不断；切后台（`ON_STOP`）只 `stopCapture()`，
  回前台（`ON_START`）恢复采集并把新的 `SurfaceViewRenderer` 重新挂到视频轨道上

**用 `cmd/webrtcprobe` 验证（没有浏览器时）**

`webrtcprobe` 是命令行观看端（`github.com/pion/webrtc/v4` + paho）：按协议发 offer / candidate，收 answer / candidate，
统计 `-dur` 时间内的视频 RTP 包数、帧数与分辨率，退出码 0/1 表示成功/失败。

```bash
# 1) Mac 上起 broker（与网页观看端共用一个 broker）
./bin/mqttd -addr :1883 -debug

# 2) 手机连同一 Wi-Fi，App 「连接」页填 Mac 的局域网 IP（如 192.168.2.16:1883），点 Connect
#    —— 媒体流走 Wi-Fi，adb reverse 只对连 broker 有用，对媒体无效

# 3) 手机「直播」页打开「开始直播」开关（会申请相机权限；默认后置 1280×720@30fps）

# 4) Mac 上跑探针（也可以同时开一个 mqttc sub 看信令流）
./bin/mqttc sub -h 127.0.0.1:1883 -t 'webrtc/#' -q 1 -v
./bin/webrtcprobe -h 127.0.0.1:1883 -cam phone -dur 10s
```

探针预期输出（节选）：

```text
17:20:35.191189 webrtcprobe 启动：broker=tcp://127.0.0.1:1883 camId=phone viewerId=190a4bd0 dur=10s
17:20:35.195970 → offer to=webrtc/phone/cmd（5023 chars），等待 answer…
17:20:35.436123 ← answer from=phone（2680 chars）
17:20:35.436691 ← state value=connecting detail=
17:20:35.436715 ← candidate from=phone candidate:1942214022 1 udp 2122260223 192.168.2.15 48933 typ host ...
17:20:35.437071 ICE 状态：checking
17:20:35.465962 ICE 已连接，开始统计 10s 内的视频 RTP 包…
17:20:35.508237 ← state value=connected detail=
17:20:35.652758 ontrack：收到远端 video 轨道 codec=video/VP8 ssrc=2956428009

================ webrtcprobe 结果 ================
broker             : tcp://127.0.0.1:1883
camId / viewerId   : phone / 190a4bd0
收到 answer        : true
SDP 视频编码器     : VP8, rtx, H264, H265, AV1, VP9
分辨率（从 SDP 读）: SDP 中未携带分辨率（标准 WebRTC SDP 无 imageattr），由 RTP 关键帧兜底解析
分辨率（RTP 关键帧）: 270x480
ICE 已连接         : true
统计时长           : 10.00s
视频 RTP 包数      : 280（162217 字节，约 28.0 包/秒）
视频帧数（VP8 起始包）: 188（约 18.8 帧/秒，关键帧 2）
音频 RTP 包数      : 0
远端 candidate 数  : 1
getStats（视频入站）: packetsReceived=255 bytesReceived=153281 packetsLost=0 framesDecoded=0 framesRendered=0 framesDropped=0 frameSize=0x0
state 消息         : connecting → connected
收到 bye           : false
结果               : 成功（连接成功并收到视频 RTP 包）
=================================================
```

> `pion/webrtc` 不做解码，所以 `getStats` 里 `framesDecoded/frameSize` 恒为 0（探针把能拿到的都打印出来），
> 真实帧数用 VP8 载荷描述符的起始包（S 位）统计，分辨率用 VP8 关键帧头解析（暗场景下 libwebrtc 会按带宽自适应降到 270×480/540×960，亮场景会回到 720p）。

其他可验证的行为：

- **单观看端替换**：探针 A 连接中，再起一个探针 B → A 收到 `← bye from=phone to=<A> reason=replaced` 并提前结束（退出码仍为 0，因为已经收到视频包），B 正常收流
- **关闭开关**：探针运行中关掉「开始直播」→ 探针输出 `← bye from=phone to=<viewer> reason=stopped`，`收到 bye : true（reason=stopped）`
- **切前摄**：探针运行中点「切换到前置摄像头」→ App 日志 `切换摄像头完成：front=true`，探针不断流、继续累计包数
- **切后台 / 旋转**：App 日志 `切后台：已暂停相机采集（PeerConnection 保持）` → `回前台：已恢复相机采集`，探针期间不断流（只丢少量包）

## 工程与版本

| 项 | 版本 / 位置 |
|---|---|
| JDK | Android Studio 自带 JBR：`/Applications/Android Studio.app/Contents/jbr/Contents/Home`（OpenJDK 25.0.2） |
| Gradle | 9.4.1（`./gradlew`，wrapper 已入库） |
| Android Gradle Plugin | 9.0.1（使用 AGP 9 内置 Kotlin 支持） |
| Kotlin Compose 编译器插件 | 2.2.10 |
| Compose BOM | 2025.12.01（Material 3 1.4.0） |
| HiveMQ MQTT Client | 1.4.2 |
| WebRTC（直播页） | `io.getstream:stream-webrtc-android:1.3.10`（Maven Central 预编译 libwebrtc，旧的 `org.webrtc:google-webrtc` 已不可用） |
| 探针 `cmd/webrtcprobe` | `github.com/pion/webrtc/v4` v4.2.30（观看端）+ 已有 paho |
| Android SDK | `/Users/<你>/Library/Android/sdk`，写在 `android/local.properties`（已 gitignore，不入库） |

> `settings.gradle.kts` 把阿里云公共镜像放在 `google()` / `mavenCentral()` **之前**：Gradle 只在上游仓库返回 404 时才试下一个仓库，
> 镜像放在最后无法兜底网络超时/被墙，因此优先走镜像，未命中时再回落到官方仓库。

## 构建

```bash
cd android
export JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home"
./gradlew :app:assembleDebug
```

产物：`android/app/build/outputs/apk/debug/app-debug.apk`（约 **55 MB**，不提交到 git）。
引入 libwebrtc 后 APK 从约 14 MB 涨到 55 MB（debug）/ 44 MB（release 未签名）——4 个 ABI 的 `libjingle_peerconnection_so.so` 就占了约 43 MB。
如果在意体积，可以在 `android/app/build.gradle.kts` 里用 `ndk { abiFilters += listOf("arm64-v8a") }` 只打真机 ABI（约省 30 MB，本仓库为兼容模拟器没有开）。

如果 `local.properties` 不存在（换机器时），手动创建：

```properties
sdk.dir=/Users/<你>/Library/Android/sdk
```

Release 构建（R8 混淆 + 资源压缩，验证 HiveMQ/Netty 与 `org.webrtc.**` 的 keep 规则）：

```bash
./gradlew :app:assembleRelease
```

> Release 构建产物未配置签名，仅用于验证 R8 与 HiveMQ 的兼容性；真机安装请用 debug APK。

## 安装到真机

```bash
cd android
adb -s c0857d8 install -r app/build/outputs/apk/debug/app-debug.apk
adb -s c0857d8 reverse tcp:1883 tcp:1884
adb -s c0857d8 shell am start -n com.eggacher.mqttlab/.MainActivity
```

### 两种连接 broker 的方式

1. **USB + adb reverse（推荐，默认）**
   - 电脑执行 `adb -s c0857d8 reverse tcp:1883 tcp:1884`
   - 手机上的 `127.0.0.1:1883` 会被转发到 Mac 的 `1884`（即桩 mosquitto 映射出的端口）
   - App 里 Host 保持默认 `127.0.0.1`、Port `1883`
   - Go broker 就绪后监听 Mac 的 `1883`，改成 `adb reverse tcp:1883 tcp:1883` 即可
2. **同一 Wi-Fi（局域网直连）**
   - 手机和 Mac 连同一个 Wi-Fi
   - Mac 的 Wi-Fi IP 是 `192.168.2.16`（以实际为准），App 里 Host 填该 IP、Port 填 `1883`
   - 注意：桩 broker 启动命令默认映射到主机 `1884`，如果走 Wi-Fi 需把 `-p 1884:1883` 改成 `-p 1883:1883`，或者直接用监听 1883 的 Go broker
   - Mac 防火墙可能需要允许 mosquitto / Docker 入站

## 开发期桩 broker（mosquitto）

配置文件：`android/dev/mosquitto.conf`（`listener 1883` + `allow_anonymous true`）。

```bash
# 在仓库根目录执行（注意 -v 挂载路径）
docker run -d --name mqttlab-mosquitto -p 1884:1883 \
  -v "$PWD/android/dev/mosquitto.conf:/mosquitto/config/mosquitto.conf" \
  eclipse-mosquitto
```

用 1884 是为了避开之后的 Go broker（1883）。

```bash
# 看 App 发的消息
docker exec mqttlab-mosquitto mosquitto_sub -t '#' -v

# 给 App 发一条
docker exec mqttlab-mosquitto mosquitto_pub -t 'lab/to-phone' -m hi

# 测完清理
docker rm -f mqttlab-mosquitto
```

## 真机验证结果（OnePlus PHK110，序列号 c0857d8，Android 16 / SDK 36）

验证环境：mosquitto 2.1.4 桩 broker 跑在 Docker（`-p 1884:1883`），`adb -s c0857d8 reverse tcp:1883 tcp:1884`，App 连 `127.0.0.1:1883`。

| # | 验证项 | 结果 | 证据 |
|---|---|---|---|
| ① | 连接成功后状态条变绿并显示 CONNACK | ✅ `Connected` + `CONNACK: SUCCESS（0x00）· Session Present=false` | `docs/screenshots/01-connected.png` |
| ② | App 订阅 `lab/#`，`mosquitto_pub -t lab/to-phone -m 'hi from mosquitto' -q 1`，时间线出现消息 | ✅ 订阅列表显示 `SUBACK: 授予 QoS 1`，消息页出现 `收 lab/to-phone ... hi from mosquitto` | `docs/screenshots/02-subscribe-suback.png`、`docs/screenshots/02-incoming-message.png` |
| ③ | App 发布 QoS 1 到 `lab/from-phone`，`mosquitto_sub -t 'lab/#' -v` 收到 | ✅ 输出 `lab/from-phone hello from MqttLab`；App 显示 `QoS 1 发布成功：收到 PUBACK 确认` | `docs/screenshots/03-publish-qos1-topic.png`、`docs/screenshots/03-publish-qos1-ack.png` |
| ④ | App 发布 retain 消息后，新的 `mosquitto_sub` 一订阅就收到 | ✅ 发布 `retain=true` 到 `lab/retained`；新 `mosquitto_sub -t lab/retained -C 1` 立刻输出 `lab/retained hello from MqttLab`；重新订阅后 App 时间线出现琥珀色 `★ 保留消息`（`retain=true`） | `docs/screenshots/04-publish-retain.png`、`docs/screenshots/04-incoming-retained.png` |
| ⑤ | App 设置遗嘱 `lab/will`，`adb -s c0857d8 shell am force-stop com.eggacher.mqttlab` 后 `mosquitto_sub` 收到遗嘱 | ✅ `docker exec mqttlab-mosquitto mosquitto_sub -t 'lab/will' -v -C 1` 输出 `lab/will android-client-offline`；另外验证了手动点 Disconnect 走正常 DISCONNECT 报文**不会**触发遗嘱 | `docs/screenshots/05-will-config.png`、`docs/screenshots/09-disconnected-manual.png` |
| ⑥ | QoS 2 发布成功 | ✅ App 显示 `QoS 2 发布成功：完成 PUBREC → PUBREL → PUBCOMP 握手`；`mosquitto_sub` 收到 `lab/from-phone hello from MqttLab` | `docs/screenshots/06-publish-qos2.png` |

其他验证：

- `adb reverse` 断开 broker（`docker stop mqttlab-mosquitto`）后状态条变为橙色 `Reconnecting`，并显示重连次数与异常原因；重新启动 broker 后自动重连成功并恢复订阅（`docs/screenshots/08-reconnecting.png`）
- 手动 Disconnect：状态条变灰 `Disconnected`，显示「已手动断开（发送 DISCONNECT 正常断开，不会触发遗嘱）」
- 点击消息卡片弹出完整 payload 对话框（中文 + 多行）：`docs/screenshots/07-message-detail.png`
- 取消订阅 / 重新添加订阅：订阅列表与 SUBACK 状态正确更新
- `./gradlew :app:assembleRelease` R8 混淆构建成功（HiveMQ/Netty keep 规则生效）

### 直播页真机验证（探针，无浏览器）

验证环境：手机与 Mac（`192.168.2.16`）连同一个 Wi-Fi，手机上次拿到 `192.168.2.15`；App 「连接」页填 `192.168.2.16:1883`；
Mac 上跑 `./bin/mqttd -addr :1883 -debug`，观看端用 `./bin/webrtcprobe -h 127.0.0.1:1883 -cam phone -dur 10s`（媒体流走 Wi-Fi，媒体 UDP 直连手机 `192.168.2.15`）。

| # | 验证项 | 结果 | 证据 |
|---|---|---|---|
| ① | 直播页空闲 | ✅ 状态卡 `Disconnected · 空闲`，预览区提示未开启，开关关闭 | `docs/screenshots/webrtc-01-idle.png` |
| ② | 打开「开始直播」开关（首次弹相机权限） | ✅ `Waiting · 直播中 · 等待观看端`，预览出现本地画面，日志 `直播已开始 camId=phone ... 订阅=webrtc/phone/cmd` | `docs/screenshots/webrtc-02-preview.png` |
| ③ | 探针发 offer → 手机 answer → ICE 连上 | ✅ 探针 `收到 answer : true`、`state 消息: connecting → connected`，10s 收到 **280** 个视频 RTP 包 / 188 帧（VP8）；App 状态卡变绿 `Connected · 观看中`，显示 `viewerId=4e679a46` 与连接时长 | `docs/screenshots/webrtc-03-watching.png` |
| ④ | 观看中切前置摄像头，探针仍正常 | ✅ App 日志 `切换摄像头完成：front=true`，状态不断流；探针 22s 收到 **1335** 包 / 500 帧，分辨率自适应到 540×960 | `docs/screenshots/webrtc-04-front-camera.png` |
| ⑤ | 关闭开关，探针收到 bye | ✅ 探针输出 `← bye from=phone to=890b0602 reason=stopped`、`收到 bye : true（reason=stopped）`；App 回到 `空闲 · 已关闭直播（已退订 webrtc/phone/cmd）` | `docs/screenshots/webrtc-05-stopped-bye.png` |
| ⑥ | 单观看端替换 | ✅ 探针 A 连接中再起探针 B → A 收到 `← bye from=phone ... reason=replaced` 并提前结束（已收 380 包）；B 正常连接收 **1454** 包 | 探针 A/B 输出（见 PR 描述） |
| ⑦ | 信令不进消息时间线 + 订阅可见 | ✅ 「消息」页共 0 条；「订阅」页有 `webrtc/phone/cmd` → `SUBACK: 授予 QoS 1（请求 QoS 1）` | `docs/screenshots/webrtc-06-subscription.png`、`docs/screenshots/webrtc-07-timeline-clean.png` |
| ⑧ | 切后台 / 旋转后保持 | ✅ 日志 `切后台：已暂停相机采集（PeerConnection 保持）` → `回前台：已恢复相机采集`，预览重新绑定；期间探针不断流 | `docs/screenshots/webrtc-08-rotated.png` |
| ⑨ | 麦克风开关 | ✅ 打开麦克风（授权 RECORD_AUDIO）后探针 `ontrack：audio 轨道 codec=audio/opus`，8s 收到 **383** 个音频 RTP 包 | 探针输出（见 PR 描述） |

`./bin/mqttc sub -t 'webrtc/#' -q 1 -v` 看到的信令流（一次完整会话，字段与合同一致）：

```text
webrtc/phone/cmd   qos=1 retain=false type=offer     from=4e679a46 to=-        sdp=5023chars
webrtc/phone/cmd   qos=1 retain=false type=candidate from=4e679a46 to=phone     candidate:2635326945 1 udp ... 192.168.2.16 63989 typ host
webrtc/phone/event qos=1 retain=false type=answer    from=phone    to=4e679a46  sdp=2677chars
webrtc/phone/event qos=1 retain=false type=state     from=phone    to=4e679a46  value=connecting
webrtc/phone/event qos=1 retain=false type=candidate from=phone    to=4e679a46  candidate:1761837873 1 udp ... 192.168.2.15 40587 typ host
webrtc/phone/event qos=1 retain=false type=state     from=phone    to=4e679a46  value=connected
webrtc/phone/cmd   qos=1 retain=false type=bye       from=4e679a46 to=phone     reason=probe-exit
```

## 截图

| 连接成功 | 订阅 + SUBACK | 收到消息 |
|---|---|---|
| ![](docs/screenshots/01-connected.png) | ![](docs/screenshots/02-subscribe-suback.png) | ![](docs/screenshots/02-incoming-message.png) |

| 发布 QoS 1 | PUBACK 确认 | 发布 QoS 2 |
|---|---|---|
| ![](docs/screenshots/03-publish-qos1-topic.png) | ![](docs/screenshots/03-publish-qos1-ack.png) | ![](docs/screenshots/06-publish-qos2.png) |

| 发布 Retain | 收到保留消息 | 遗嘱配置 |
|---|---|---|
| ![](docs/screenshots/04-publish-retain.png) | ![](docs/screenshots/04-incoming-retained.png) | ![](docs/screenshots/05-will-config.png) |

| 消息详情 | 自动重连中 | 手动断开 |
|---|---|---|
| ![](docs/screenshots/07-message-detail.png) | ![](docs/screenshots/08-reconnecting.png) | ![](docs/screenshots/09-disconnected-manual.png) |

直播页（WebRTC 摄像头端，`cmd/webrtcprobe` 真机验证）：

| 空闲 | 开始直播（预览） | 观看中 |
|---|---|---|
| ![](docs/screenshots/webrtc-01-idle.png) | ![](docs/screenshots/webrtc-02-preview.png) | ![](docs/screenshots/webrtc-03-watching.png) |

| 切前置摄像头（探针仍正常） | 关闭开关（探针收到 bye） | 订阅列表里的 webrtc/phone/cmd |
|---|---|---|
| ![](docs/screenshots/webrtc-04-front-camera.png) | ![](docs/screenshots/webrtc-05-stopped-bye.png) | ![](docs/screenshots/webrtc-06-subscription.png) |

| 消息时间线（信令不进时间线） | 横屏旋转后保持推流 |
|---|---|
| ![](docs/screenshots/webrtc-07-timeline-clean.png) | ![](docs/screenshots/webrtc-08-rotated.png) |

## 代码结构

```
android/
├── app/
│   ├── build.gradle.kts              # minSdk 26 / compileSdk 36 / Compose / HiveMQ 1.4.2 / stream-webrtc-android 1.3.10
│   ├── proguard-rules.pro            # HiveMQ / Netty / RxJava / org.webrtc keep 规则（release R8）
│   └── src/main/
│       ├── AndroidManifest.xml       # INTERNET + CAMERA/RECORD_AUDIO/MODIFY_AUDIO_SETTINGS + usesCleartextTraffic=true
│       └── java/com/eggacher/mqttlab/
│           ├── MainActivity.kt       # 单 Activity + Compose
│           ├── MqttLabViewModel.kt   # 表单/草稿状态 + SharedPreferences + WebrtcController
│           ├── PrefsStore.kt         # SharedPreferences 读写
│           ├── MqttManager.kt        # HiveMQ 3.1.1 连接、订阅、发布、收包、主题前缀分发与状态机
│           ├── Models.kt             # UI 数据模型（含 LiveUiState / LivePhase）
│           ├── webrtc/
│           │   ├── WebrtcSignaling.kt    # 信令协议编解码（org.json）
│           │   └── WebrtcController.kt   # PeerConnection 生命周期 + 采集 + 预览 + 共享 EglBase
│           └── ui/
│               ├── MqttLabApp.kt     # 顶部状态条 + 底部 6 Tab + 前后台切换
│               ├── ConnectionScreen.kt
│               ├── SubscribeScreen.kt
│               ├── PublishScreen.kt
│               ├── MessagesScreen.kt
│               ├── LiveScreen.kt     # 第 5 个 Tab：直播（WebRTC 摄像头端）
│               ├── Components.kt     # 状态条、QoS 选择器、Badge、时间格式化
│               └── theme/Theme.kt
├── dev/mosquitto.conf                # 开发期桩 broker 配置
├── docs/screenshots/                 # 真机验证截图（单张 < 1MB）
├── gradle/wrapper/                   # Gradle 9.4.1 wrapper
└── local.properties                  # 本机 SDK 路径（gitignored）
```

## P2P 直播 Tab

第六个 Tab 复用直播采集和信令，默认 camId 为 `phone-p2p`；旧直播默认 `phone`。两个 Tab 不能同时推流，启动一个会停止另一个。先连接 MQTT broker，配置 STUN（每行一个 URL；默认 `stun:stun.miwifi.com:3478` 和 `stun:stun.chat.bilibili.com:3478`），按需填写 TURN URL、username 和 credential，然后开启直播。配置保存在设备私有 SharedPreferences；TURN 凭据明文存储，实验时请使用短期凭据。

默认启用「使用观看端下发的 ICE 服务器」：offer 含 `iceServers` 时，本次会话使用该列表；缺少字段或关闭开关时使用 App 配置。旧直播仍只使用 host 候选。更改配置需先停止直播；一个摄像头同时只支持一个观看端。

诊断面板展示信令交换的本地和远端候选，以及每两秒从 getStats 读取的选中候选对、RTT、字节数和带毫秒时间的 ICE 状态变化。两端 host 为「局域网直连」；有 srflx/prflx 且无 relay 为「打洞直连」；任一端 relay 为「TURN 中继」。候选类型不保证连接成功；实际连接还取决于双方 NAT、防火墙和 TURN 配置。候选地址可能被 WebRTC 隐藏。

局域网验证：手机和电脑连接同一网络，App 连接 `192.168.2.16:1883`，开启 P2P 直播，在观看端连接该 broker 并选择 `phone-p2p`。4G 验证：手机关闭 Wi-Fi 并连接 `broker.emqx.io:1883`，电脑观看端使用 `wss://broker.emqx.io:8084/mqtt`，双方配置 STUN，观察视频及候选对；结束后恢复 Wi-Fi 和本地 broker。公共 broker 上信令公开，仅供实验，勿传敏感信息。STUN 不能保证所有 NAT 可直连，必要时配置可用 TURN。

Mac 上运行 `go run ./cmd/stuncheck` 可检查 STUN Binding；本次网络测试两个默认服务器及 Google 备选均有响应。

2026-12-23 局域网实测：手机 Wi-Fi 和 Mac 使用本地 broker，`go run ./cmd/webrtcprobe -h 127.0.0.1:1883 -cam phone-p2p -dur 60s` 收到 1,226 个 VP8 帧，选中 `host 192.168.2.15:39628 ↔ host 192.168.2.16:57919`，手机显示「局域网直连」、RTT 约 7 ms（[截图](docs/screenshots/p2p-lan.png)）。

2026-12-24 移动网络实测：手机关闭 Wi-Fi 使用蜂窝网络，Mac 使用带 `-stun` 选项的 P2P 版本探针执行 `webrtcprobe -h broker.emqx.io:1883 -cam phone-p2p -stun stun:stun.miwifi.com:3478,stun:stun.chat.bilibili.com:3478 -dur 15s`。MQTT 信令及 answer 成功，但 ICE checking 后失败，未选中候选对，未收到 RTP。Mac 观察到 srflx `120.229.31.75:6127`、`120.229.31.75:6126`；手机观察到 host `10.86.43.40:40184`、蜂窝 IPv6 host，以及 srflx `223.104.79.23:50099`、`223.104.79.11:33101`（[失败状态](docs/screenshots/p2p-4g-ice-failed.png)、[候选列表](docs/screenshots/p2p-4g-candidates.png)）。不同映射与端口相关映射或运营商 CGNAT 相符，可能造成打洞失败，但单次测试不足以单独证明 NAT 类型或排除其他网络限制。Mac 当时没有可用的全局 IPv6；FlClash 的 TUN 接口仍出现在候选中。本次使用探针记录；当前代理环境下浏览器未能完成公共 broker 的 WSS 连接，因此未验证浏览器画面。

下一步可按仓库 `docs/turn.md` 部署 coturn 到公网 IDC，在 P2P Tab 填 TURN URL 和凭据后重试，若选中 relay 候选应显示「TURN 中继」；或让 Mac 获得可达的全局 IPv6 后重试 IPv6 host 直连。两种方案均尚未实测。

## 已知限制

### 直播页（WebRTC）

- **同一时刻只支持一个观看端**：新的 `offer` 到达时会给旧观看端发 `bye(reason=replaced)` 并关掉旧 PC；不做多观看端/合流。
- **仅局域网**：不配 STUN/TURN。手机和电脑必须在同一网段，路由器不能开「AP 隔离」（有线/无线隔离、访客 Wi-Fi 也会挡）；
  手机开热点时电脑连热点也能通。`adb reverse` 只对连 broker 有用，**对媒体流无效**（媒体是手机 → 电脑的 UDP 直连）。
  电脑防火墙（macOS 入站防火墙）需要放行 `webrtcprobe`/浏览器的 UDP 端口。
- **APK 体积**：libwebrtc 带来 4 个 ABI 的 `.so`，debug APK 从约 14 MB 涨到约 55 MB、release 约 44 MB；
  可以用 `ndk { abiFilters += listOf("arm64-v8a") }` 只保留真机 ABI。安装后首次进入直播页会加载 `.so`，有短暂延迟。
- **采集分辨率与发送分辨率不同**：采集固定 `1280×720@30fps`，但 libwebrtc 的带宽自适应/质量缩放器会根据画面内容与码率降分辨率
  （暗场景下实测降到 270×480 / 540×960，亮场景会回到更高分辨率）；发送码率限制在 300 kbps – 2.5 Mbps。
- **没有前台服务 / 后台不采集**：切后台（`ON_STOP`）会主动 `stopCapture()`（Android 会收回相机），只保留 PeerConnection；
  回前台恢复采集后画面可能中断一两秒（探针会看到少量丢包）。App 被系统杀掉时推流直接结束（不发 bye）。
- **麦克风中途打开要对端重连**：offer 里有没有音频轨道在收到 offer 时就定了；观看中打开麦克风只对下一位观看端生效（状态栏会提示）。
- **探针不解码**：`cmd/webrtcprobe` 只统计 RTP（pion 不做解码，`getStats` 的 `framesDecoded/frameSize` 恒为 0），
  帧数按 VP8 起始包统计、分辨率按 VP8 关键帧头解析，所以只能看到 VP8 的分辨率；浏览器观看端才是最终画面验收。

### 其他

- **没有前台服务**：App 只在前台保持连接；切到后台后系统可能冻结或回收进程，连接会断开（Clean Session=true 时重新打开 App 需重新连接）。
- **不显示 packet identifier**：HiveMQ 的 MQTT 3.1.1 公共 API（`Mqtt3Publish`）没有暴露 PUBLISH 报文的 packet identifier，因此 QoS 1/2 发布结果展示的是确认结果（收到 PUBACK / 完成 PUBREC→PUBREL→PUBCOMP）或错误信息，而不是 packet id。
- **仅支持 MQTT 3.1.1 明文 TCP**：`tcp://`，未做 TLS/WebSocket 配置；协议版本固定 3.1.1，不支持 MQTT 5。用户名/密码仅在 broker 要求时使用，界面不会保存到日志。
- **遗嘱只在连接时配置**：修改遗嘱字段后需要断开重连才会生效（这是 MQTT 协议本身的语义：Will 在 CONNECT 报文里携带）。
- **消息时间线只在内存里**：最多保留 500 条，进程被杀后清空；不做本地持久化。
- **Clean Session=false 的离线消息**：由 broker 缓存并在重连后投递 QoS 1/2 消息；App 端不做额外的离线队列展示，且订阅列表是进程内状态，重新打开 App 后需重新添加订阅或使用演示模式自动订阅。
- **释放版本未签名**：仓库里不包含签名配置；`assembleRelease` 生成的未签名 APK 仅用于验证 R8 混淆可过。
- **账号密码存储与备份**：按实验 App 的定位，连接参数（含可选密码）明文保存在 App 私有的 SharedPreferences 中，不用于生产环境；`AndroidManifest.xml` 已设置 `android:allowBackup="false"`，避免 SharedPreferences 被 Auto Backup 带入云备份。
- **依赖镜像**：`settings.gradle.kts` 把阿里云公共镜像放在 `google()` / `mavenCentral()` 之前优先使用；如果网络环境不需要可自行删掉或调整顺序。
