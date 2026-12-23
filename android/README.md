# MqttLab — MQTT 实验室 Android 客户端

`android/` 下是一个用于学习 MQTT 3.1.1 协议的实验 App：**Kotlin + Jetpack Compose（Material 3）+ HiveMQ MQTT Client**。
单 Activity、4 个底部 Tab（连接 / 订阅 / 发布 / 消息），连接 Go 侧基于 mochi-mqtt 的 broker（`cmd/mqttd`）或开发期桩 broker（mosquitto），
把 Clean Session、Keep Alive、遗嘱（Will）、QoS 0/1/2、Retain、SUBACK 等概念直接显示在界面上。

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

## 工程与版本

| 项 | 版本 / 位置 |
|---|---|
| JDK | Android Studio 自带 JBR：`/Applications/Android Studio.app/Contents/jbr/Contents/Home`（OpenJDK 25.0.2） |
| Gradle | 9.4.1（`./gradlew`，wrapper 已入库） |
| Android Gradle Plugin | 9.0.1（使用 AGP 9 内置 Kotlin 支持） |
| Kotlin Compose 编译器插件 | 2.2.10 |
| Compose BOM | 2025.12.01（Material 3 1.4.0） |
| HiveMQ MQTT Client | 1.4.2 |
| Android SDK | `/Users/<你>/Library/Android/sdk`，写在 `android/local.properties`（已 gitignore，不入库） |

> `settings.gradle.kts` 把阿里云公共镜像放在 `google()` / `mavenCentral()` **之前**：Gradle 只在上游仓库返回 404 时才试下一个仓库，
> 镜像放在最后无法兜底网络超时/被墙，因此优先走镜像，未命中时再回落到官方仓库。

## 构建

```bash
cd android
export JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home"
./gradlew :app:assembleDebug
```

产物：`android/app/build/outputs/apk/debug/app-debug.apk`（约 14 MB，不提交到 git）。

如果 `local.properties` 不存在（换机器时），手动创建：

```properties
sdk.dir=/Users/<你>/Library/Android/sdk
```

Release 构建（R8 混淆 + 资源压缩，验证 HiveMQ/Netty 的 keep 规则）：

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

## 代码结构

```
android/
├── app/
│   ├── build.gradle.kts              # minSdk 26 / compileSdk 36 / Compose / HiveMQ 1.4.2
│   ├── proguard-rules.pro            # HiveMQ / Netty / RxJava keep 规则（release R8）
│   └── src/main/
│       ├── AndroidManifest.xml       # INTERNET + usesCleartextTraffic=true
│       └── java/com/eggacher/mqttlab/
│           ├── MainActivity.kt       # 单 Activity + Compose
│           ├── MqttLabViewModel.kt   # 表单/草稿状态 + SharedPreferences
│           ├── PrefsStore.kt         # SharedPreferences 读写
│           ├── MqttManager.kt        # HiveMQ 3.1.1 连接、订阅、发布、收包与状态机
│           ├── Models.kt             # UI 数据模型
│           └── ui/
│               ├── MqttLabApp.kt     # 顶部状态条 + 底部 4 Tab
│               ├── ConnectionScreen.kt
│               ├── SubscribeScreen.kt
│               ├── PublishScreen.kt
│               ├── MessagesScreen.kt
│               ├── Components.kt     # 状态条、QoS 选择器、Badge、时间格式化
│               └── theme/Theme.kt
├── dev/mosquitto.conf                # 开发期桩 broker 配置
├── docs/screenshots/                 # 真机验证截图（单张 < 1MB）
├── gradle/wrapper/                   # Gradle 9.4.1 wrapper
└── local.properties                  # 本机 SDK 路径（gitignored）
```

## 已知限制

- **没有前台服务**：App 只在前台保持连接；切到后台后系统可能冻结或回收进程，连接会断开（Clean Session=true 时重新打开 App 需重新连接）。
- **不显示 packet identifier**：HiveMQ 的 MQTT 3.1.1 公共 API（`Mqtt3Publish`）没有暴露 PUBLISH 报文的 packet identifier，因此 QoS 1/2 发布结果展示的是确认结果（收到 PUBACK / 完成 PUBREC→PUBREL→PUBCOMP）或错误信息，而不是 packet id。
- **仅支持 MQTT 3.1.1 明文 TCP**：`tcp://`，未做 TLS/WebSocket 配置；协议版本固定 3.1.1，不支持 MQTT 5。用户名/密码仅在 broker 要求时使用，界面不会保存到日志。
- **遗嘱只在连接时配置**：修改遗嘱字段后需要断开重连才会生效（这是 MQTT 协议本身的语义：Will 在 CONNECT 报文里携带）。
- **消息时间线只在内存里**：最多保留 500 条，进程被杀后清空；不做本地持久化。
- **Clean Session=false 的离线消息**：由 broker 缓存并在重连后投递 QoS 1/2 消息；App 端不做额外的离线队列展示，且订阅列表是进程内状态，重新打开 App 后需重新添加订阅或使用演示模式自动订阅。
- **释放版本未签名**：仓库里不包含签名配置；`assembleRelease` 生成的未签名 APK 仅用于验证 R8 混淆可过。
- **账号密码存储与备份**：按实验 App 的定位，连接参数（含可选密码）明文保存在 App 私有的 SharedPreferences 中，不用于生产环境；`AndroidManifest.xml` 已设置 `android:allowBackup="false"`，避免 SharedPreferences 被 Auto Backup 带入云备份。
- **依赖镜像**：`settings.gradle.kts` 把阿里云公共镜像放在 `google()` / `mavenCentral()` 之前优先使用；如果网络环境不需要可自行删掉或调整顺序。
