# WebRTC 直播：broker WebSocket 监听 + 网页观看端

一句话：手机（或 Mac 上的 `fakecam.html`）采集音视频，浏览器和摄像头端之间用 **MQTT 传信令**，
**WebRTC 传媒体**；同一 Wi-Fi 下媒体走 P2P 直连，不需要 STUN/TURN，也不需要公网。

涉及代码：

| 位置 | 内容 |
|---|---|
| `cmd/mqttd` / `internal/brokerapp` | broker 增加 `-ws-addr`（默认 `:8086`）与 `listeners.NewWebsocket` 监听 |
| `web/index.html`、`app.js`、`style.css`、`signaling.js` | 网页观看端（mqtt.js + WebRTC，中文界面） |
| `web/fakecam.html`、`fakecam.js` | 开发/自测用「假摄像头」：用 Mac 网页摄像头扮演手机摄像头端 |
| `web/vendor/mqtt.min.js`、`mqtt.LICENSE` | vendor 进仓库的 mqtt.js v5.18.1（MIT），不依赖 CDN |
| `cmd/weblab` | 纯标准库静态文件服务器，把 `web/` 发到 `:8090` |
| `internal/brokerapp/ws_test.go` | Paho 通过 `ws://` 连接 + pub/sub + eventlog 断言 |

---

## 1. 架构图

```mermaid
flowchart LR
    subgraph mac["Mac（同一 Wi-Fi 的电脑）"]
        WEBLAB["weblab :8090<br/>纯标准库静态文件服务"]
        VIEWER["浏览器观看端<br/>index.html + app.js + mqtt.js<br/>RTCPeerConnection"]
        FAKECAM["fakecam.html（自测）<br/>扮演摄像头端"]
    end

    subgraph mqttd["mqttd 进程（broker）"]
        WSL["mochi listeners/websocket.go<br/>WS :8086（任意路径可升级）"]
        TCPL["mochi listeners/tcp.go<br/>TCP :1883"]
        CORE["mochi Server<br/>eventlog / auth hooks"]
    end

    PHONE["手机 App（摄像头端）<br/>Android，另一 worker 负责"]

    VIEWER -->|"HTTP 取页面"| WEBLAB
    FAKECAM -->|"HTTP 取页面"| WEBLAB
    VIEWER -->|"MQTT over WS 信令<br/>offer / candidate / bye"| WSL
    FAKECAM -->|"MQTT over WS 信令<br/>answer / candidate / state / bye"| WSL
    WSL --> CORE
    CORE <--> TCPL
    TCPL <-->|"MQTT over TCP 信令"| PHONE
    VIEWER <==>|"媒体：WebRTC P2P 直连<br/>DTLS-SRTP / UDP host candidate"| FAKECAM
    VIEWER <==>|"媒体：WebRTC P2P 直连<br/>同一 Wi-Fi，不走 broker"| PHONE
```

文字版（对照任务要求的主链）：

```
浏览器观看端 ── WebSocket(:8086) ──> mqttd(broker + hooks) <── TCP(:1883) ── 手机摄像头端
      ▲                                                                          │
      └──────────── WebRTC 媒体（同一 Wi-Fi，UDP host candidate，P2P 直连）────────┘
```

- **信令**走 broker：观看端发到 `webrtc/{camId}/cmd`，摄像头端发到 `webrtc/{camId}/event`；
  `mqttd` 只是 MQTT 转发者，不解析 SDP。浏览器用 WebSocket 连 broker（`:8086`），
  手机用 TCP 连 broker（`:1883`，USB 下可 `adb reverse` 把 1883 映射到电脑）。
- **媒体**不经过 broker：WebRTC 的 ICE 用本机网卡地址（host candidate）在同一 Wi-Fi 直接建 UDP 连接，
  音视频是 DTLS-SRTP 加密的 P2P 流。
- `weblab` 只负责把 `web/` 页面发给浏览器，不参与 MQTT/WebRTC。

---

## 2. 信令协议（共用合同，逐字一致）

> 以下内容与 Android/网页两端共用的合同逐字一致，字段名未改动。`camId` 匹配 `[a-z0-9-]{1,32}`，默认 `phone`。

# 共用：信令协议（两端必须逐字一致，不要自行改动字段名）

## 主题（camId：`[a-z0-9-]{1,32}`，默认 `phone`）

| 主题 | 方向 | 谁订阅 | QoS |
|---|---|---|---|
| `webrtc/{camId}/cmd` | 观看端 → 摄像头端 | 摄像头端 | 1 |
| `webrtc/{camId}/event` | 摄像头端 → 观看端 | 观看端 | 1 |

全部 **retain=false**。payload 是 UTF-8 JSON，每条都带 `v`、`type`、`from`；`to` 用于指明接收方（观看端只处理 `to` 等于自己 viewerId 的消息，`bye`/`state` 也遵守）。

## 消息

```json
{"v":1,"type":"offer","from":"<viewerId>","sdp":"<SDP 原文>"}
{"v":1,"type":"answer","from":"<camId>","to":"<viewerId>","sdp":"<SDP 原文>"}
{"v":1,"type":"candidate","from":"<viewerId|camId>","to":"<camId|viewerId>","candidate":"<cand>","sdpMid":"<mid|null>","sdpMLineIndex":0}
{"v":1,"type":"bye","from":"<谁发的>","to":"<谁收的>","reason":"<可选>"}
{"v":1,"type":"state","from":"<camId>","to":"<viewerId>","value":"connecting|connected|closed|error","detail":"<可选>"}
```

- `offer`/`answer` 的 `sdp` 是 `sessionDescription.sdp` 原文（Android 是 `SessionDescription.description`）。
- `candidate` 为 trickle ICE：每产生一个发一条；`candidate` 为空字符串表示候选收集结束，可以不发。
- viewerId：观看端生成，8 位随机十六进制；摄像头端 `from` 固定用 camId。

## 行为约定

**观看端（网页 / 探针）**
1. 连上 broker，订阅 `webrtc/{camId}/event`（QoS 1）。
2. `RTCPeerConnection` 加两个 transceiver：`video` recvonly、`audio` recvonly。
3. `createOffer` → `setLocalDescription` → 发 `offer` → 收到本地候选就发 `candidate`。
4. 收到 `answer`（`to` 是自己）→ `setRemoteDescription`；收到 `candidate` → `addIceCandidate`。
5. `ontrack` 拿到流就播放。挂断：发 `bye`，关闭 PC，退订。
6. 同一时刻只支持一个观看端：新的 offer 到达摄像头端时，旧观看端会收到 `bye`。

**摄像头端（Android）**
1. 用户打开「直播」开关：开始采集（默认后置摄像头，1280×720@30fps，麦克风按开关），显示本地预览，订阅 `webrtc/{camId}/cmd`（QoS 1，登记进现有订阅列表）。
2. 收到 `offer`：若已有观看端，先给它发 `bye`（reason=`replaced`）并关闭旧 PC；新建 PC，加入视频轨道（麦克风开着时加音频轨道），`setRemoteDescription(offer)` → `createAnswer` → `setLocalDescription` → 发 `answer` → trickle `candidate`；发 `state=connecting`，ICE 连上后发 `state=connected`，失败/关闭发 `state=closed|error`。
3. 收到 `candidate`（`to` 是 camId）→ `addIceCandidate`；收到 `bye` → 关 PC。
4. 关闭「直播」开关：给当前观看端发 `bye`，退订，停止采集，释放 PC。
5. 信令消息**不要**进 App 的消息时间线（会被 SDP 刷屏）；订阅页里可以看到这条订阅即可。

## 局域网说明

同一 Wi-Fi 下只需 host candidate（本机网卡地址），**不需要 STUN/TURN**。观看端预留 STUN 配置项（默认空）。手机必须和电脑在同一网段，且路由器不能开「AP 隔离」；`adb reverse` 只对连 broker 有用，媒体流走 Wi-Fi。

---

### 2.1 Mermaid 时序图（offer / answer / candidate / bye）

```mermaid
sequenceDiagram
    autonumber
    participant V as 观看端（网页）
    participant B as mqttd（broker）
    participant C as 摄像头端（fakecam / Android）

    Note over C: 打开直播开关：采集 + 本地预览<br/>订阅 webrtc/{camId}/cmd（QoS 1）
    C->>B: SUBSCRIBE webrtc/phone/cmd
    Note over V: 点「开始观看」：生成 8 位 hex viewerId<br/>订阅 webrtc/{camId}/event（QoS 1）
    V->>B: SUBSCRIBE webrtc/phone/event
    Note over V: 加 video recvonly + audio recvonly transceiver
    V->>B: PUBLISH webrtc/phone/cmd {v:1,type:offer,from:viewerId,sdp}
    B->>C: PUBLISH offer
    Note over C: 若已有旧观看端：先发 bye(reason=replaced)<br/>并关闭旧 PC；新 PC 加视频轨（麦克风开时加音频轨）
    C->>B: PUBLISH webrtc/phone/event {v:1,type:answer,from:camId,to:viewerId,sdp}
    B->>V: PUBLISH answer（to=viewerId）
    V->>V: setRemoteDescription(answer)
    par trickle ICE（观看端 → 摄像头端）
        V->>B: candidate {from:viewerId,to:camId}
        B->>C: candidate
    and trickle ICE（摄像头端 → 观看端）
        C->>B: candidate {from:camId,to:viewerId}
        B->>V: candidate
    end
    C->>B: state {value:connecting,to:viewerId}
    B->>V: state connecting
    Note over V,C: ICE 连通（WebRTC 媒体 P2P 直连，不走 broker）
    C->>B: state {value:connected,to:viewerId}
    B->>V: state connected
    opt 第二个观看端打开（替换）
        Note over V: 新观看端发 offer 到 cmd
        C->>B: bye {from:camId,to:旧 viewerId,reason:replaced}
        B->>V: bye → 旧观看端显示「已被新观看端替换」
        Note over C: 关闭旧 PC，给新观看端建新 PC
    end
    opt 观看端挂断
        V->>B: bye {from:viewerId,to:camId,reason:user_hangup}
        B->>C: bye → 摄像头端关闭 PC（直播继续）
    end
    opt 摄像头端关闭直播开关
        C->>B: bye {from:camId,to:当前 viewerId,reason:camera_stopped}
        B->>V: bye → 观看端显示「摄像头端已停止直播」
        Note over C: 退订 cmd、停止采集、释放 PC
    end
```

---

## 3. broker：WebSocket 监听怎么接的

### 3.1 mochi 的 WebSocket 路径（读源码确认）

我们直接用 mochi 自带的 `listeners.NewWebsocket`（`github.com/mochi-mqtt/server/v2@v2.7.9/listeners/websocket.go`）：

- `NewWebsocket` 的 upgrader：`Subprotocols: []string{"mqtt"}`，`CheckOrigin` 恒为 `true`（局域网实验，不做 Origin 限制）。
- `Init` 里关键是这两行：

  ```go
  mux := http.NewServeMux()
  mux.HandleFunc("/", l.handler)
  ```

  Go 的 `http.ServeMux` 中 `"/"` 是**兜底匹配所有路径**的模式。mochi **没有**单独注册 `/mqtt`；
  所以 `ws://host:8086`、`ws://host:8086/`、`ws://host:8086/mqtt` 都能升级成功。
  网页端默认用不带路径的 `ws://<页面所在主机>:8086`，与源码一致。
- `wsConn` 把 gorilla/websocket 适配成 `net.Conn` 交给 `Server.EstablishConnection`：
  - `Read`：只接受 `websocket.BinaryMessage`，收到文本帧返回 `ErrInvalidMessage`；MQTT 报文按二进制帧收发。
  - `Write`：`WriteMessage(websocket.BinaryMessage, p)`。
  - 升级后的连接在 mochi 里就是普通客户端，走同一套 CONNECT/认证/订阅/发布流程。
- 因为 hooks（`eventlog` / `auth`）挂在 `Server` 上，**对 WebSocket 客户端与 TCP 客户端同样生效**：
  `-debug` 日志能看到浏览器客户端的 `CONNECT` / `AUTH` / `SUBSCRIBE` / `PUBLISH_RECV` / `PUBLISHED`，
  `-allow-anonymous=false` / `-auth-file` 也同样约束 WS 客户端（`internal/brokerapp/ws_test.go` 与真实验证都覆盖）。

### 3.2 代码改动

- `brokerapp.Config` 增加 `WSAddr string`：空字符串关闭 WebSocket 监听；非空时注册
  `listeners.NewWebsocket(listeners.Config{ID: "ws", Address: cfg.WSAddr})`。
- `App` 增加 `WSListener *listeners.Websocket` 与 `WSAddr()` 方法（`WSListener == nil` 时返回空）。
- `mqttd` 增加 flag：

  | flag | 默认值 | 说明 |
  |---|---|---|
  | `-ws-addr` | `:8086` | MQTT over WebSocket 监听地址；空字符串 `-ws-addr ""` 关闭 |
  | `-addr` | `:1883` | TCP 监听地址（原有） |

- 启动日志会打印 `WebSocket 监听 :8086（ws://<主机>:8086/，路径任意，网页端默认用 ws://<主机>:8086）`；
  关闭时打印 `WebSocket 监听已关闭（-ws-addr 为空）`。
- 端口预检：`brokerapp.New` 在注册 WS listener 前先 `net.Listen("tcp", cfg.WSAddr)` 试绑并立即关闭
  （`:0` 跳过）；绑定失败会返回中文错误 `WebSocket 端口 <addr> 无法绑定（可能被占用）：...；请用 -ws-addr 换端口，或 -ws-addr "" 关闭 WebSocket`，
  不会只留下 mochi slog 里的异步 Error。单测见 `TestWebsocketAddrInUseReturnsClearError`。

### 3.3 网页端 MQTT 客户端（mqtt.js v5）

- 从 npm 包 `mqtt@5.18.1` 提取 `dist/mqtt.min.js`（340 KB）与 `LICENSE.md`，放在
  `web/vendor/mqtt.min.js`、`web/vendor/mqtt.LICENSE`（MIT，Copyright (c) 2015-2016 MQTT.js contributors），
  页面通过 `<script src="vendor/mqtt.min.js">` 加载，**不依赖 CDN、不需要 npm/打包工具**。
- 连接参数固定 `protocolVersion: 4`（MQTT 3.1.1）：brokerapp 把 `MinimumProtocolVersion` 设为 4，
  只按 MQTT 3.1.1 验证；`clean: true`、`keepalive: 30`、`reconnectPeriod: 0`（按钮式重连，状态清晰）。
- 所有信令 `client.publish(topic, JSON.stringify(msg), {qos: 1, retain: false})`，与合同一致。
- 日志面板里的 `sdp` 只显示长度 + 开头 64 字符（换行转义），`candidate` 超过 72 字符截断，避免刷屏。

---

## 4. 为什么同一 Wi-Fi 下不用 STUN/TURN

WebRTC 的 ICE 会收集多种 candidate：

| candidate 类型 | 含义 | 什么时候需要 |
|---|---|---|
| `host` | 本机网卡地址 + 临时 UDP 端口，例如 `192.168.2.16:51815` | **同一局域网直连只需要它** |
| `srflx`（server reflexive） | 经 STUN 服务器看到的公网地址 | 双方隔着 NAT 时，用来发现公网映射 |
| `relay` | 经 TURN 服务器中转 | 双方都在对称 NAT 后、直连打洞失败时兜底 |

我们的场景是「手机和电脑连同一个 Wi-Fi / 同一网段」，两台设备之间没有 NAT，浏览器/手机直接
把各自网卡的 `host` candidate 发给对方，ICE 做连通性检查后就能选出一对可用的 UDP 地址。
所以：

- 观看端预留了「可选 STUN」输入框，**默认空**；留空时 `RTCPeerConnection({iceServers: []})`，
  只会收集 host candidate（本次实测候选里能看到 `192.168.2.16` 的 host UDP/TCP，以及一个
  VPN/utun 的 `198.18.0.1` host UDP；ICE 最终选中局域网地址，视频 `packetsLost=0`）。
- `fakecam` 摄像头端同样固定 `iceServers: []`。
- 如果路由器开了「AP 隔离 / 客户端隔离」，两台设备即使同网段也互相发不了 UDP，
  **加 STUN 也救不了**（STUN 只帮你发现公网地址，不能绕过 AP 隔离）；跨网络远距离观看才需要
  公网 STUN/TURN 或 VPN/中继。
- 少数浏览器会给 host candidate 做 mDNS 混淆（`xxx.local`），同一局域网内仍可解析；实测 Chrome
  直接给出了 `192.168.2.16` 的 host candidate。

---

## 5. 运行步骤（三个终端）

先构建：

```bash
go build -o bin/mqttd ./cmd/mqttd
go build -o bin/weblab ./cmd/weblab
```

### 终端 1：broker（TCP + WebSocket）

```bash
./bin/mqttd -addr :1883 -ws-addr :8086 -debug
```

- `:1883` 给手机 App / `mqttc` / `mqttsniff` 等 TCP 客户端；
- `:8086` 给浏览器 mqtt.js（`ws://192.168.2.16:8086`）；
- `-debug` 打开 eventlog，能看到浏览器 WS 客户端的 `CONNECT` / `SUBSCRIBE` / `PUBLISH`。
- 只想用 TCP 时加 `-ws-addr ""` 关闭 WebSocket。

### 终端 2：静态文件服务器 weblab

```bash
./bin/weblab -addr :8090 -dir ./web
```

启动时会自动探测本机局域网 IP 并打印访问地址（本机真实输出，`192.168.2.16` 为本机 Wi-Fi 地址）：

```
2026/12/23 17:05:28 weblab 正在监听 :8090
2026/12/23 17:05:28 静态目录: <仓库根目录>/web（本机实际输出为绝对路径）
2026/12/23 17:05:28 局域网访问: http://192.168.2.16:8090/  （index.html 默认连 ws://192.168.2.16:8086）
2026/12/23 17:05:28 本机访问:   http://localhost:8090/  （index.html 默认连 ws://localhost:8086）
2026/12/23 17:05:28 网页观看端: http://localhost:8090/index.html?cam=phone
2026/12/23 17:05:28 假摄像头:   http://localhost:8090/fakecam.html  （必须用 localhost/127.0.0.1 打开：浏览器只在安全上下文允许网页摄像头）
2026/12/23 17:05:28 一键自动观看: http://192.168.2.16:8090/index.html?cam=phone&auto=1
2026/12/23 17:05:28 提示: 先启动 mqttd -addr :1883 -ws-addr :8086；浏览器里开两个标签页即可自测
```

`weblab` 只用 Go 标准库；`-addr` 默认 `:8090`，`-dir` 默认 `./web`，`-ws-addr` 只用于打印默认 WS 地址
（默认 `:8086`，与 `mqttd -ws-addr` 保持一致即可）。

### 终端 3：打开页面（或手机直播）

**用假摄像头自测（不需要手机）：**

```bash
# 1) 假摄像头必须先打开并开始直播（Mac 网页摄像头 + 麦克风）
open "http://localhost:8090/fakecam.html"

# 2) 网页观看端：从 Mac 的 :8090 打开，自动默认 ws://192.168.2.16:8086
open "http://192.168.2.16:8090/index.html?cam=phone"
# 或者打开即开始观看：
open "http://192.168.2.16:8090/index.html?cam=phone&auto=1"
```

> **为什么 fakecam 必须用 `localhost` 打开？** 浏览器只在「安全上下文」开放 `navigator.mediaDevices.getUserMedia`：
> `http://localhost:8090` / `http://127.0.0.1:8090` 算安全上下文，`http://192.168.2.16:8090` 不算（除非 HTTPS）。
> 观看端不使用网页摄像头，所以可以从局域网 IP 打开；假摄像头在 Mac 本机用 `localhost` 打开即可。

**用手机直播：**

1. 手机和电脑连同一个 Wi-Fi（不能开 AP 隔离），确认手机能 `ping 192.168.2.16`。
2. 手机 App（另一 worker 的 Android 直播页）broker 地址填 `192.168.2.16:1883`；
   如果用 USB `adb reverse tcp:1883 tcp:1883`，只解决**信令** TCP，媒体仍然必须走 Wi-Fi。
3. 手机打开直播开关后，在电脑浏览器打开 `http://192.168.2.16:8090/index.html?cam=phone`，camId 与手机端一致。

### URL 参数（观看端 `index.html`）

| 参数 | 默认 | 说明 |
|---|---|---|
| `ws` | `ws://<页面所在主机>:8086` | 可填 `ws://192.168.2.16:8086`，或带 `/mqtt` 路径（mochi 任意路径都接受） |
| `cam` | `phone` | camId，必须匹配 `[a-z0-9-]{1,32}` |
| `auto` | 空 | `auto=1` 或 `auto=true` 时打开即点「开始观看」 |
| `stun` | 空 | 可选 STUN，例如 `stun:stun.l.google.com:19302`；局域网留空 |

`fakecam.html` 额外支持同样的 `ws` / `cam` / `auto=1`，以及 `mic=0`（初始关闭麦克风）。
打开 `http://192.168.2.16:8090/index.html?...` 时 Go 的 `http.FileServer` 会 301 到 `/?...`（保留查询参数），
这是标准库行为，直接访问 `/?ws=...` 也一样。

### 页面上的状态与日志

- **观看端**：MQTT 状态、PC 连接状态、摄像头 `state`、viewerId；`<video>` 播放；每 2 秒
  `pc.getStats()` 刷新 `framesReceived` / `framesDecoded` / 帧率 / 分辨率 / `packetsLost` / `bytesReceived`；
  日志面板显示 TX/RX 信令（SDP 截断）。
- **假摄像头**：开始直播 / 麦克风开关；本地预览（muted）；MQTT / PC / 当前观看端 / 本地轨道状态；
  信令日志。摄像头端 `from` 固定用 camId；所有 `answer`/`candidate`/`state`/`bye` 发到 `webrtc/{camId}/event`。
- 浏览器自动播放策略：手动点「开始观看」有用户手势，可带声音直接播放；`?auto=1` 没有手势时
  Chrome 可能拦截带声音播放，页面会自动静音兜底并提示「点视频控件可取消静音」（实测行为）。

---

## 6. 本机验证记录（附证据）

日期：2026-12-23；机器：Apple M1 Mac（macOS），局域网 IP `192.168.2.16`，Go 1.26.3，Chrome 159.0.8154.113。
构建均为当前分支现场 `go build -o bin/mqttd ./cmd/mqttd`、`go build -o bin/weblab ./cmd/weblab`。

### 6.1 环境说明（验证时的实际情况；默认端口已在评审后改为 `:8086`）

1. **端口**：验证当时本机默认 WS 端口被一个无关的 Node/Expo 开发服务器占用（同时 8083 也被占），
   `:1883` 也已有另一个旧 `mqttd` 进程在监听；评审后默认端口已改为 `:8086`（本机确认空闲）。
   本次验证仍保留当时的实际命令（`:18084`）：
   ```bash
   ./bin/mqttd -addr :11883 -ws-addr :18084 -debug
   open "http://localhost:8090/fakecam.html?ws=ws://localhost:18084&cam=phone&auto=1"
   open "http://192.168.2.16:8090/index.html?ws=ws://192.168.2.16:18084&cam=phone&auto=1"
   ```
   代码里 `mqttd -ws-addr` 默认是 `:8086`、`-addr` 默认 `:1883`；端口空闲时按第 5 节命令即可，
   不需要 `?ws=`。`weblab` 仍按默认 `-addr :8090 -dir ./web` 运行，启动输出现实为 `192.168.2.16`。
2. **摄像头设备**：这台 Mac 的 AVFoundation 没有暴露物理摄像头/麦克风（`system_profiler SPCameraDataType`
   无输出，`ffmpeg -f avfoundation -list_devices true -i ""` 只列出 `[0] Capture screen 0` 和音频设备），
   因此本次用 Chrome 自带的假摄像头设备 + 一段 ffmpeg 生成的 1280×720@30fps testsrc2 Y4M 作为
   「Mac 网页摄像头」完成端到端验证：
   ```bash
   ffmpeg -f lavfi -i 'testsrc2=size=1280x720:rate=30' -t 2 -pix_fmt yuv420p \
     -f yuv4mpegpipe /tmp/fakecam-720p.y4m
   open -na "Google Chrome" --args --user-data-dir=/tmp/chrome-webrtc \
     --remote-debugging-port=19222 --use-fake-ui-for-media-stream \
     --use-fake-device-for-media-stream \
     --use-file-for-fake-video-capture=/tmp/fakecam-720p.y4m \
     --no-first-run --no-default-browser-check --window-size=1600,900 about:blank
   ```
   走的是和真实摄像头完全相同的 `navigator.mediaDevices.getUserMedia` 与 WebRTC 代码路径
   （设备 label 显示 `/tmp/fakecam-720p.y4m`，本地轨道 1280×720 · 30 fps · video=1 · audio=1）。
   在有物理摄像头的 Mac 上，去掉 `--use-fake-*` 三个 flag、正常打开 `fakecam.html` 并允许摄像头/麦克风权限即可，
   页面和代码不需要改动；**本次未能验证真实物理摄像头画面（设备不存在）**。
3. **截图方式**：本机 `screencapture -x` 直接由当前进程调用会报 `could not create image from display`
   （屏幕录制权限问题），所以通过 Terminal 执行 `screencapture -x`（Terminal 有屏幕录制权限）截全屏，
   仍是用 `open` 打开 Chrome 页面后截的 Mac 屏幕。

### 6.2 验证结果

| # | 验证项 | 结果 | 关键证据 |
|---|---|---|---|
| 1 | `mqttd` 启用 WS listener，`eventlog` 能看到浏览器 WS 客户端 CONNECT/SUBSCRIBE/PUBLISH | **PASS** | 启动日志 `attached listener id=ws protocol=ws address=:18084`；eventlog 见下方摘录：`fakecam-phone-48fe`（`[::1]`）与 `viewer-phone-6a828852`（`192.168.2.16`）的 CONNECT/SUBSCRIBE/PUBLISH；`DISCONNECT error="websocket: close 1005"` 确认是 WS 连接 |
| 2 | 假摄像头打开直播：采集 1280×720@30fps + 麦克风，本地预览，订阅 `webrtc/phone/cmd` QoS 1 | **PASS** | 假摄像头页面状态：`本地轨道: 1280×720 · 30 fps · video=1 · audio=1（麦克风开）`；日志 `已订阅 webrtc/phone/cmd（授予 QoS 1）`；截图 01 |
| 3 | 观看端通过 MQTT 信令（WS）与假摄像头建立 WebRTC，播放画面 | **PASS** | 观看端 `MQTT: 已连接`、`PC: 已连接`、`摄像头: 已连接`，video `960×540` 播放中；截图 02 |
| 4 | `getStats` 面板数字（每 2 秒刷新） | **PASS** | 20 秒左右：`framesReceived=535`、`framesDecoded=530`、帧率 `30.0 fps`、分辨率 `960×540`、`packetsLost=0`、`bytesReceived=2.43 MB`；截图 02 时刻：`framesReceived=1554`、`framesDecoded=1547`、帧率 `30.0 fps`、分辨率 `960×540`、`packetsLost=0`、`bytesReceived=10.56 MB`（启动阶段 BWE 从 `320×180` 爬升到 `960×540`） |
| 5 | 第二个观看端打开时，第一个收到 `bye(reason=replaced)` 并显示「已被新观看端替换」 | **PASS** | 旧 viewer `6a828852` 显示 `已被新观看端替换`，日志 `RX bye ... {"reason":"replaced"}` 后 `退订 webrtc/phone/event`；新 viewer `7d475c0b` `PC: 已连接`；截图 03；eventlog 有 `bye` 与 `UNSUBSCRIBED` |
| 6 | 观看端挂断：发 `bye`、关 PC、退订 | **PASS** | 实测 viewer `a276333f` 点击挂断：日志 `TX bye → webrtc/phone/cmd ... reason=user_hangup` → `bye 已发布（QoS 1）` → `退订 webrtc/phone/event`；假摄像头日志 `收到 bye ... user_hangup → 关闭 PC；直播继续，等待下一个 offer` |
| 7 | 摄像头端关闭直播：给观看端发 `bye`、退订、停止采集、释放 PC | **PASS** | 实测关闭开关后 viewer `5405ecd0` 显示 `摄像头端已停止直播`，日志 `RX bye ... reason=camera_stopped`；假摄像头 `停止本地采集` → `bye(camera_stopped)` → `已退订 webrtc/phone/cmd` |
| 8 | Paho 通过 `ws://` 连 broker 并 pub/sub（单测） | **PASS** | `go test -race ./internal/brokerapp -run TestWebsocketPahoPubSub -v`；见下方测试输出 |
| 9 | 全仓检查 | **PASS** | `gofmt -l .` 为空；`go vet ./...` 通过；`go test -race ./...` 全绿（见提交前本地输出） |

### 6.3 截图证据（`screencapture -x`，均 < 1MB）

1. `docs/webrtc/01-fakecam.png`（621 KB）：假摄像头已直播，本地预览 1280×720@30fps，状态栏
   `MQTT: 已连接 / PC: 已连接 / 观看端: 6a828852 / 本地轨道: 1280×720 · 30 fps · video=1 · audio=1（麦克风开）`，
   日志显示收到 offer、发送 answer、state=connected。
2. `docs/webrtc/02-viewer.png`（647 KB）：网页观看端通过 `192.168.2.16:8090` 打开，WS 填
   `ws://192.168.2.16:18084`，画面播放中，统计面板显示 `framesReceived 1554 / framesDecoded 1547 /
   30.0 fps / 960×540 / packetsLost 0 / 10.56 MB`，日志显示 `state=connected`、`addIceCandidate 成功`、
   `WARN 浏览器拦截了带声音自动播放：已自动静音播放（点视频控件取消静音）`（`auto=1` 无用户手势的正常兜底）。
3. `docs/webrtc/03-replaced.png`（526 KB）：第二个观看端打开后，第一个观看端（viewer `6a828852`）
   状态栏 `MQTT: 已断开 / PC: 已关闭`，横幅 `已被新观看端替换`，日志显示
   `RX bye ← webrtc/phone/event {"reason":"replaced"}` → `退订 webrtc/phone/event`。

![假摄像头已开始直播（本地预览 1280x720@30fps）](webrtc/01-fakecam.png)

![网页观看端正在播放 WebRTC 视频，统计面板与信令日志](webrtc/02-viewer.png)

![第二个观看端打开后，第一个收到 bye reason=replaced 并显示“已被新观看端替换”](webrtc/03-replaced.png)

### 6.4 `mqttd -debug` eventlog 摘录

启动日志（证明 WS listener 已挂上）：

```
time=2026-12-23T17:13:22.129+08:00 level=INFO msg="attached listener" id=tcp protocol=tcp address=[::]:11883
time=2026-12-23T17:13:22.129+08:00 level=INFO msg="attached listener" id=ws protocol=ws address=:18084
2026/12/23 17:13:22 mqttd 正在监听 [::]:11883（协议 MQTT 3.1.1 / mochi-mqtt v2.7.9）
2026/12/23 17:13:22 WebSocket 监听 :18084（ws://<主机>:18084/，路径任意，网页端默认用 ws://<主机>:8086）
```

以下为真实 eventlog 摘录（`-debug`，payload 字段按 eventlog 默认只打印前 16 字节 + 总长度）：

```
17:13:28.124297 event=CONNECT client="fakecam-phone-48fe" remote="[::1]:52573" protocol_version=4 clean_session=true keepalive=30 client_id="fakecam-phone-48fe" username="" will=false
17:13:28.131116 event=SUBSCRIBE client="fakecam-phone-48fe" packet_id=25392 subscriptions=[webrtc/phone/cmd@qos1]
17:13:28.131292 event=SUBSCRIBED client="fakecam-phone-48fe" packet_id=25392 subscriptions=[webrtc/phone/cmd@qos1] reason_codes=[1]
17:13:31.936363 event=CONNECT client="viewer-phone-6a828852" remote="192.168.2.16:52600" protocol_version=4 clean_session=true keepalive=30 client_id="viewer-phone-6a828852" username="" will=false
17:13:31.941219 event=SUBSCRIBE client="viewer-phone-6a828852" packet_id=49288 subscriptions=[webrtc/phone/event@qos1]
17:13:31.941260 event=SUBSCRIBED client="viewer-phone-6a828852" packet_id=49288 subscriptions=[webrtc/phone/event@qos1] reason_codes=[1]
17:13:31.954325 event=PUBLISH_RECV client="viewer-phone-6a828852" type=PUBLISH packet_id=49289 topic="webrtc/phone/cmd" qos=1 retain=false dup=false payload_len=7614 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 6f...(共 7614 字节)
17:13:31.954519 event=PUBLISHED client="viewer-phone-6a828852" type=PUBLISH packet_id=49289 topic="webrtc/phone/cmd" qos=1 retain=false dup=false payload_len=7614 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 6f...(共 7614 字节)
17:13:31.959378 event=PUBLISH_RECV client="viewer-phone-6a828852" type=PUBLISH packet_id=49290 topic="webrtc/phone/cmd" qos=1 retain=false dup=false payload_len=238 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 63...(共 238 字节)
17:13:31.960163 event=PUBLISHED client="viewer-phone-6a828852" type=PUBLISH packet_id=49290 topic="webrtc/phone/cmd" qos=1 retain=false dup=false payload_len=238 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 63...(共 238 字节)
17:13:31.977945 event=PUBLISH_RECV client="fakecam-phone-48fe" type=PUBLISH packet_id=25393 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=6046 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 61...(共 6046 字节)
17:13:31.978013 event=PUBLISHED client="fakecam-phone-48fe" type=PUBLISH packet_id=25393 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=6046 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 61...(共 6046 字节)
17:13:31.979968 event=PUBLISH_RECV client="fakecam-phone-48fe" type=PUBLISH packet_id=25394 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=74 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 73...(共 74 字节)
17:13:31.980085 event=PUBLISHED client="fakecam-phone-48fe" type=PUBLISH packet_id=25394 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=74 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 73...(共 74 字节)
17:13:32.042817 event=PUBLISH_RECV client="fakecam-phone-48fe" type=PUBLISH packet_id=25397 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=73 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 73...(共 73 字节)
17:13:32.043012 event=PUBLISHED client="fakecam-phone-48fe" type=PUBLISH packet_id=25397 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=73 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 73...(共 73 字节)
17:14:41.652232 event=CONNECT client="viewer-phone-7d475c0b" remote="192.168.2.16:53027" protocol_version=4 clean_session=true keepalive=30 client_id="viewer-phone-7d475c0b" username="" will=false
17:14:41.658304 event=SUBSCRIBE client="viewer-phone-7d475c0b" packet_id=26517 subscriptions=[webrtc/phone/event@qos1]
17:14:41.658434 event=SUBSCRIBED client="viewer-phone-7d475c0b" packet_id=26517 subscriptions=[webrtc/phone/event@qos1] reason_codes=[1]
17:14:41.669441 event=PUBLISH_RECV client="viewer-phone-7d475c0b" type=PUBLISH packet_id=26518 topic="webrtc/phone/cmd" qos=1 retain=false dup=false payload_len=7614 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 6f...(共 7614 字节)
17:14:41.685079 event=PUBLISH_RECV client="fakecam-phone-48fe" type=PUBLISH packet_id=25398 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=71 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 62...(共 71 字节)
17:14:41.685248 event=PUBLISHED client="fakecam-phone-48fe" type=PUBLISH packet_id=25398 topic="webrtc/phone/event" qos=1 retain=false dup=false payload_len=71 payload=7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 62...(共 71 字节)
17:14:41.691339 event=UNSUBSCRIBED client="viewer-phone-6a828852" packet_id=49292 filters=[webrtc/phone/event]
17:14:41.694119 event=DISCONNECT client="viewer-phone-6a828852" error="websocket: close 1005 (no status)" expire=true clean_session=true will=false
```

字段对照：

- `7614` 字节的 payload 以 `7b 22 76 22 3a 31 2c 22 74 79 70 65 22 3a 22 6f...` 开头，即
  `{"v":1,"type":"o...` = **offer**（viewer → cmd）；
- `6046` 字节以 `{"v":1,"type":"a...` = **answer**（fakecam → event）；
- `238/239` 字节以 `{"v":1,"type":"c...` = **candidate**；
- `73/74` 字节以 `{"v":1,"type":"s...` = **state**（connecting / connected）；
- `71` 字节以 `{"v":1,"type":"b...` = **bye**（reason=replaced，发给旧 viewer）；
- `fakecam-phone-48fe` / `viewer-phone-6a828852` 的 `CONNECT` 后面紧跟各自的 `SUBSCRIBE`（cmd / event，均 QoS 1），
  浏览器客户端断开时 `DISCONNECT error="websocket: close 1005 (no status)"`，证明走的是 WebSocket listener。

### 6.5 自动化测试输出

```
$ go test -race ./internal/brokerapp -run TestWebsocketPahoPubSub -v
=== RUN   TestWebsocketPahoPubSub
--- PASS: TestWebsocketPahoPubSub (0.01s)
PASS
ok      github.com/eggacher/mqtt-lab/internal/brokerapp
```

该测试用 Paho 以 `ws://127.0.0.1:<port>/mqtt` 建立两条连接（带 `/mqtt` 路径，验证 mochi 任意路径可升级），
订阅 `webrtc/phone/event` QoS 1、发布一条信令 payload，断言收到 topic/payload/QoS 1/retain=false，
并断言 eventlog 记录了 WS 客户端的 `CONNECT` / `SUBSCRIBE` / `PUBLISH_RECV`。
全仓 `go test -race ./...`、`go vet ./...`、`gofmt -l .` 在提交前均通过（详见 PR 检查）。

---

## 7. 排障

按「先信令、再 ICE、再媒体」顺序查：

| 现象 | 可能原因 | 处理 |
|---|---|---|
| 观看端 `MQTT: 错误` / `已断开` | `mqttd` 没加 `-ws-addr`（或传了空字符串）；WS 地址写错；`:8086` 被别的进程占用；页面是 `https://` 却连 `ws://`（混合内容被拦） | `lsof -nP -iTCP:8086 -sTCP:LISTEN` 看占用；换 `-ws-addr :18084` 并在页面/`?ws=` 改成 `ws://主机:18084`；`curl`/浏览器控制台看原因，或看启动日志的中文错误提示 |
| MQTT 连上了但设备互相收不到信令 | 两端 camId 不一致；摄像头端没订阅 `webrtc/{camId}/cmd`；订阅主题写错；QoS 不对；用 `mqttc sub -t 'webrtc/#' -v` 观察 | 对照 `mqttd -debug` 的 `CONNECT/SUBSCRIBE/PUBLISH_RECV/PUBLISHED`；确认 `retain=false`、QoS 1；确认 `from` 是 camId、`to` 是 viewerId（`bye`/`state` 也要对） |
| 摄像头端点开始直播失败 | 页面用 `http://192.168.2.16:8090/fakecam.html` 打开（非安全上下文，`navigator.mediaDevices` 不存在）；浏览器拒绝摄像头/麦克风权限；摄像头被其他 App 占用；机器没有摄像头设备 | **fakecam 必须用 `http://localhost:8090/fakecam.html` 或 `127.0.0.1` 打开**；点地址栏权限图标允许摄像头+麦克风；关掉占用摄像头的 App（Zoom/Meet/Photo Booth）；`system_profiler SPCameraDataType` 确认系统真的有摄像头 |
| 连上了但一直黑屏；`getStats` 一直是 `—` / 0 帧 | ICE 没连通：不在同一 Wi-Fi/网段；路由器 AP 隔离；防火墙拦 UDP；误以为 `adb reverse` 也能传媒体；STUN 填错；浏览器自动播放策略 | 看日志是否有 `state=connecting` 但没有 `state=connected`；在两端浏览器/手机确认 IP 同网段（`192.168.2.x`）；`ping` 对端；路由器关闭「AP 隔离/客户端隔离」；macOS 防火墙允许 `mqttd`/浏览器入站；`adb reverse` 只映射 TCP 1883，**媒体必须同一 Wi-Fi**；清空 STUN 再试；点视频播放按钮 |
| 只有画面没有声音 | `fakecam` 麦克风开关是关的（默认开，但启动后开关会被禁用）；`auto=1` 被浏览器静音兜底；手机端麦克风开关/权限没开 | 假摄像头停止直播后重新打开并勾选麦克风；观看端点视频控件取消静音（有用户手势时可带声音自动播放）；检查 `audio=1` 轨道与 `state=connected` |
| 第二个观看页打开，第一个还在转圈 | 正常行为：摄像头端只支持一个观看端，新 offer 会替换旧会话 | 旧观看端应收到 `bye(reason=replaced)` 并显示「已被新观看端替换」；看日志是否收到 `bye`；确认旧页面在 `to=viewerId` 过滤下能匹配 |
| `screencapture` 报 `could not create image from display` | 当前终端/进程没有屏幕录制权限 | 在系统设置 → 隐私与安全性 → 屏幕录制里授权；本机实测由 Terminal 执行 `screencapture -x` 可工作 |
| fakecam 能直播但观看端无画面，且两端不同网段 | 手机用 USB `adb reverse` 只通 1883 信令；手机连的是 5G/其他 Wi-Fi | 让手机和 Mac 连同一个 Wi-Fi；或给观看端配置 STUN/TURN 做跨网（本项目默认不做） |

防火墙补充：macOS 防火墙如果开启「阻止所有传入连接」，手机发来的 UDP/ICE 包到不了浏览器，
表现为 `state=connecting` 后 `error/closed`；需要在防火墙里允许 `mqttd`（信令）和浏览器（媒体 UDP）或关闭
「阻止所有传入连接」。手机侧也要允许 App 使用本地网络（iOS 有本地网络权限；Android 注意省电/后台限制）。

---

## 8. 和涂鸦 / 小米摄像头「信令 + P2P」的对应关系

涂鸦（Tuya）和小米/米家摄像头的实时观看，本质上都是「**信令通道 + P2P 媒体**」两段式；我们的实验
把云端部分换成本地 MQTT broker，把 P2P 媒体换成标准 WebRTC：

| 概念 | 涂鸦 / 小米摄像头（典型做法） | 本项目（mqtt-lab） |
|---|---|---|
| 设备标识 | 设备 ID / DID / 序列号，App 用设备 ID 找到摄像头 | `camId`（`[a-z0-9-]{1,32}`，默认 `phone`） |
| 信令通道 | 云道长连接 / MQTT / 私有 TCP 长连接，向设备下发会话和信令 | **MQTT**：`webrtc/{camId}/cmd` ↔ `webrtc/{camId}/event`，QoS 1、retain=false；浏览器经 **WebSocket :8086** 连 broker，手机经 TCP :1883 |
| 会话协商 | App 发起观看请求，设备回会话参数；云端做鉴权/转发 | `offer` → `answer`（SDP），逐条 `candidate`（trickle ICE），`state` 报告连接状态 |
| NAT 穿透 / P2P | 云端下发 STUN/TURN 与打洞策略，局域网优先直连（LAN 模式），跨网走公网 P2P 或 TURN 中转 | 同 Wi-Fi 只用 `host` candidate 直连（`iceServers: []`）；观看端预留 `stun` 输入框但不填；没有 TURN |
| 媒体传输 | 私有 P2P 协议 / RTP / 厂商封装，端到端加密 | 标准 **WebRTC**（DTLS-SRTP，VP8/VP9/H264/Opus 由浏览器协商） |
| 单观看端/抢占 | 一个摄像头通常只服务一个实时观看会话，第二个观看者抢占时旧连接收到结束通知 | 新 `offer` 到达摄像头端 → 给旧观看端发 `bye(reason=replaced)` 并关旧 PC |
| 结束会话 | 挂断/关闭直播由信令通知对端释放 | 观看端 `bye(user_hangup)`；摄像头端 `bye(camera_stopped)`；摄像头端收到 `bye` 关 PC 但直播继续 |
| 状态上报 | 在线/离线、连接中/已连接/失败 | MQTT 保持连接 + `state=connecting\|connected\|closed\|error` + eventlog |
| 鉴权/安全 | 账号绑定、设备密钥、云端鉴权、TLS | 实验版：匿名或 `user:pass` 认证 hook、明文 WS/TCP；WebRTC 媒体层本身是加密的。生产化需要 WSS/TLS、Token/ACL、设备授权 |
| 「局域网直连」模式 | 米家/涂鸦在手机和摄像头同 Wi-Fi 时优先局域网直连，减少云端流量 | 天生就是局域网 host candidate 直连，broker 只转发几百字节信令，视频不走 broker |

对应到真实手机接入：Android 端（另一 worker 实现）把「直播」开关映射为摄像头端 1~4 步，
订阅 `webrtc/{camId}/cmd`、发布 `webrtc/{camId}/event`；网页观看端已经是这个协议的浏览器实现，
两者可以不做任何协议改动直接互通。要接入云端/跨网时，在现有协议上增加 TURN/中继和鉴权即可，
信令字段（`offer`/`answer`/`candidate`/`bye`/`state`）不需要改。

---

## 9. 已知限制

- **只支持局域网（同一 Wi-Fi/网段）**：没有配置 STUN/TURN，跨网/NAT 后无法直连；`stun` 输入框只是预留。
- **同一时刻只支持一个观看端**：新 offer 会替换旧观看端（旧端收到 `bye(reason=replaced)` 并显示提示）。
- **信令明文**：`mqttd` 的 TCP/WS 都是明文，没有 TLS/WSS；实验仓库默认 `-allow-anonymous=true`。
  生产化需要 WSS、账号/Token、设备级 ACL。
- **`fakecam` 只是开发/测试替身**：它用网页 `getUserMedia` 模拟摄像头端，默认用 Mac 默认摄像头/麦克风
  （不指定后置摄像头，Android 才默认后置）；麦克风开关在直播期间被禁用，需要停止直播后切换再开。
- **网页摄像头需要安全上下文**：`fakecam.html` 必须通过 `http://localhost:8090` 或 `127.0.0.1` 打开；
  观看端不采集本地设备，可从局域网 IP 打开。
- **自动播放策略**：`?auto=1` 无用户手势时 Chrome 可能拦截带声音播放，页面自动静音播放并提示点视频取消静音；
  手动点「开始观看」可带声音直接播放。
- **WebRTC 分辨率自适应**：受带宽估计影响，实测从 `320×180` 爬升到 `960×540`（虽然 fakecam 本地轨道是
  1280×720@30fps）；这是浏览器 BWE 的正常行为，不是采集失败。
- **网页端不重新协商/自动重连**：MQTT 断开或需要重启会话时重新点「开始观看」/重新打开直播开关；
  `fakecam` 收到 `bye` 会关 PC 但保持直播和订阅，等待下一个 offer。
- **没有测试真实物理摄像头**：本次验证机器无物理摄像头设备，使用 Chrome 假摄像头设备验证了完整信令与媒体链路；
  代码里的 `getUserMedia` 约束（理想 1280×720@30fps）与真实设备一致，仍需在有摄像头的 Mac / 真机上做一次目视确认。
- **浏览器/设备兼容性**：以 Chrome 159 验证；Safari/Firefox 理论上支持同一套 WebRTC + mqtt.js，但未逐项验证。
- **信令不进消息时间线**：网页端只有信令日志（SDP 截断），没有聊天/消息时间线；Android 端的对应要求由另一 worker 保证。

---

## 10. 相关文件与命令

```bash
# 单元/集成测试（含 Paho WS 测试）
gofmt -l .
go vet ./...
go test -race ./...

# 只跑 WS 单测
go test -race ./internal/brokerapp -run TestWebsocketPahoPubSub -v

# 网页文件自检（不需要构建工具）
node --check web/app.js
node --check web/fakecam.js
node --check web/signaling.js
```

相关文档：[`docs/architecture.md`](architecture.md)（新增 WebSocket listener 与网页端）、
[`docs/run.md`](run.md)（「网页看直播」一节）、根 [`README.md`](../README.md)。
