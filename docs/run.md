# 构建、运行与手机 App 联调手册

环境要求（本机已满足）：Go 1.22+（本机 go1.26.3，`/opt/homebrew/bin/go`）、docker（用于互通测试的
eclipse-mosquitto 镜像；没有 docker 时 `brew install mosquitto`）、python3（互通测试选端口与 raw 探针）。
可选：`gh`（提 PR）。

所有命令都在仓库根目录执行。

---

## 1. 构建

```bash
go build ./...
# 或者把四个可执行文件装到 ./bin/
go build -o bin/mqttd ./cmd/mqttd
go build -o bin/mqttc ./cmd/mqttc
go build -o bin/mqttsniff ./cmd/mqttsniff
go build -o bin/weblab ./cmd/weblab
```

## 2. 运行 broker（mqttd）

```bash
./bin/mqttd -addr :1883 -debug
```

flags：

| flag | 默认值 | 说明 |
|---|---|---|
| `-addr` | `:1883` | TCP 监听地址。只给本机用可写 `127.0.0.1:1883`；给 docker 容器或手机（同一 Wi-Fi）连需要监听所有网卡，用 `:1883` |
| `-ws-addr` | `:8086` | WebSocket（MQTT over WebSocket）监听地址，给浏览器 mqtt.js 用；空字符串 `-ws-addr ""` 关闭。mochi 用 `http.ServeMux` 注册 `"/"`，所以 `ws://主机:8086` 与 `ws://主机:8086/mqtt` 等任意路径都能升级 |
| `-debug` | `false` | 开启 `internal/hooks/eventlog`：每个协议事件打印一行（CONNECT/SUBSCRIBE/PUBLISH/QOS_PUBLISH/DISCONNECT/WILL…） |
| `-trace` | `false` | 在 `-debug` 基础上打印更长的 payload 十六进制、`PACKET_ENCODE` 事件，并把 mochi 自身日志调到 Debug |
| `-allow-anonymous` | `true` | 是否允许不带用户名的连接 |
| `-auth-file` | 空 | 用户文件路径，每行 `user:pass`，`#` 开头为注释；与 `-allow-anonymous=false` 搭配即"必须账号密码" |

示例：

```bash
# 学习模式：看事件日志（同时监听 TCP :1883 与 WebSocket :8086）
./bin/mqttd -addr :1883 -ws-addr :8086 -debug -trace

# 只开 TCP，不要 WebSocket
./bin/mqttd -addr :1883 -ws-addr "" -debug

# 要求账号密码：users.txt 写 alice:secret、bob:pw
./bin/mqttd -addr :1883 -debug -allow-anonymous=false -auth-file users.txt
```

正常停止：`Ctrl-C` 或 `kill -TERM <pid>`，mqttd 会优雅关闭（断开所有连接，不发遗嘱）。

`-debug` 输出长这样（真实输出）：

```
10:15:45.180632 event=CONNECT client="mqttc-pub-573078ea" remote="127.0.0.1:63562" protocol_version=4 clean_session=true keepalive=30 client_id="mqttc-pub-573078ea" username="" will=false
10:15:45.180656 event=AUTH client="mqttc-pub-573078ea" remote="127.0.0.1:63562" username="" password_set=false decision=deferred_to_auth_hook
10:15:45.180714 event=PACKET_SENT client="mqttc-pub-573078ea" type=CONNACK bytes=4 remaining_length=2
10:15:45.181016 event=PACKET_READ client="mqttc-pub-573078ea" type=PUBLISH packet_id=1 topic="demo/t" qos=1 retain=false dup=false payload_len=5 payload=68 65 6c 6c 6f remaining_length=15
10:15:45.181091 event=PUBLISH_RECV client="mqttc-pub-573078ea" type=PUBLISH packet_id=1 topic="demo/t" qos=1 retain=false dup=false payload_len=5 payload=68 65 6c 6c 6f
10:15:45.181148 event=PACKET_SENT client="mqttc-pub-573078ea" type=PUBACK bytes=4 remaining_length=2
10:15:45.181180 event=PUBLISHED client="mqttc-pub-573078ea" type=PUBLISH packet_id=1 topic="demo/t" qos=1 retain=false dup=false payload_len=5 payload=68 65 6c 6c 6f
```

每个事件的字段含义见 `docs/architecture.md` 第 3 节。

## 3. 命令行客户端（mqttc）

`mqttc` 基于 Eclipse Paho；发布/订阅参数与常见 mosquitto 客户端类似。

### 订阅

```bash
./bin/mqttc sub -h 127.0.0.1:1883 -t 'demo/#' -q 1 -v
```

| flag | 说明 |
|---|---|
| `-h` | broker 地址 `HOST:PORT`，默认 `127.0.0.1:1883` |
| `-t` | 主题过滤器，支持 `+` / `#`（本地用 `broker/mqtt.ValidateTopicFilter` 校验） |
| `-q` | 请求 QoS 0/1/2，默认 0 |
| `-v` | 以 JSON 打印 `topic/qos/retain/dup/packet_id/payload/bytes`；不加 `-v` 只打印 payload 原文 |
| `-i` | ClientId，默认随机生成 |
| `-u` / `-P` | 用户名 / 密码（配合 `-auth-file` 使用） |
| `-debug` | 打印 Paho 客户端内部调试日志 |

`-v` 输出示例（收到一条 QoS 1 实时投递）：

```json
{"topic":"demo/hello","qos":1,"retain":false,"dup":false,"packet_id":1,"payload":"hello mqtt","bytes":10}
```

`Ctrl-C` 会正常发送 `DISCONNECT` 后退出（broker 不发布遗嘱）。

### 发布

```bash
# QoS 1 发布，等待 PUBACK 后退出
./bin/mqttc pub -h 127.0.0.1:1883 -t demo/hello -m 'hello mqtt' -q 1

# 保留消息（空 payload 表示清除保留）
./bin/mqttc pub -h 127.0.0.1:1883 -t demo/retain -m 'v1' -q 1 -r
./bin/mqttc pub -h 127.0.0.1:1883 -t demo/retain -m '' -q 1 -r

# 带遗嘱发布（连接异常断开时由 broker 代发）
./bin/mqttc pub -h 127.0.0.1:1883 -t demo/hello -m hi -q 1 \
  -will-topic demo/will -will-payload 'client died' -will-qos 1 -will-retain
```

| flag | 说明 |
|---|---|
| `-t` / `-m` / `-q` | 主题 / payload / QoS；`-q 1` 等 PUBACK，`-q 2` 等 PUBREC→PUBREL→PUBCOMP |
| `-r` | RETAIN=1；`-m ''` 清除该 topic 的保留消息 |
| `-i` | ClientId，默认随机 |
| `-will-topic` `-will-payload` `-will-qos` `-will-retain` | 遗嘱（topic 与 payload 必须同时给） |
| `-u` `-P` `-debug` | 同 sub |

## 4. 抓包工具（mqttsniff）：把每个报文看明白

`mqttsniff` 是一个能看懂 MQTT 的 TCP 代理：客户端连它，它把字节原样转给 broker，
同时用我们自己的 `broker/mqtt` 编解码把每个报文按字段打印出来（`-hex` 再打原始字节）。
这是 `broker/mqtt` 的实际用途之一，也是学习协议最快的办法。

```bash
# 终端 1：broker
./bin/mqttd -addr 127.0.0.1:1883 -debug

# 终端 2：代理（自己监听 1884，把流量原样转到 1883 的 broker）
./bin/mqttsniff -listen :1884 -upstream 127.0.0.1:1883 -hex

# 终端 3：客户端连 sniff 的端口
./bin/mqttc sub -h 127.0.0.1:1884 -t 'demo/#' -q 1 -v -i phone-demo
./bin/mqttc pub -h 127.0.0.1:1884 -t demo/hello -m 'hello mqtt' -q 1 -r -i mqttc-pub
```

一次完整 **CONNECT → SUBSCRIBE → PUBLISH → PUBACK → DISCONNECT** 的实际抓包输出
（订阅者和发布者都经过 mqttsniff；`conn=1` 是订阅者，`conn=2` 是发布者）：

```
10:17:29.053542 conn=1 已建立代理: 127.0.0.1:64226 ↔ 127.0.0.1:18831
10:17:29.053940 conn=1 C->B CONNECT flags=0x0 remaining_length=22 protocol=MQTT/4 clean_session=true keep_alive=30 client_id="phone-demo" username=false password=false will=none
10:17:29.053981 conn=1 C->B raw[24]=10 16 00 04 4d 51 54 54 04 02 00 1e 00 0a 70 68 6f 6e 65 2d 64 65 6d 6f
10:17:29.054210 conn=1 B->C CONNACK flags=0x0 remaining_length=2 session_present=false return_code=0x00(accepted)
10:17:29.054237 conn=1 B->C raw[4]=20 02 00 00
10:17:29.054625 conn=1 C->B SUBSCRIBE flags=0x2 remaining_length=11 packet_id=1 subscriptions=[demo/#@qos1]
10:17:29.054644 conn=1 C->B raw[13]=82 0b 00 01 00 06 64 65 6d 6f 2f 23 01
10:17:29.054867 conn=1 B->C SUBACK flags=0x0 remaining_length=3 packet_id=1 return_codes=[1]
10:17:29.054886 conn=1 B->C raw[5]=90 03 00 01 01
10:17:29.496377 conn=2 已建立代理: 127.0.0.1:64228 ↔ 127.0.0.1:18831
10:17:29.496515 conn=2 C->B CONNECT flags=0x0 remaining_length=21 protocol=MQTT/4 clean_session=true keep_alive=30 client_id="mqttc-pub" username=false password=false will=none
10:17:29.496535 conn=2 C->B raw[23]=10 15 00 04 4d 51 54 54 04 02 00 1e 00 09 6d 71 74 74 63 2d 70 75 62
10:17:29.496788 conn=2 B->C CONNACK flags=0x0 remaining_length=2 session_present=false return_code=0x00(accepted)
10:17:29.496819 conn=2 B->C raw[4]=20 02 00 00
10:17:29.497267 conn=2 C->B PUBLISH flags=0x3 remaining_length=24 dup=false qos=1 retain=true packet_id=1 topic="demo/hello" payload_len=10 payload=68 65 6c 6c 6f 20 6d 71 74 74
10:17:29.497290 conn=2 C->B raw[26]=33 18 00 0a 64 65 6d 6f 2f 68 65 6c 6c 6f 00 01 68 65 6c 6c 6f 20 6d 71 74 74
10:17:29.497498 conn=2 B->C PUBACK flags=0x0 remaining_length=2 packet_id=1
10:17:29.497515 conn=2 B->C raw[4]=40 02 00 01
10:17:29.497553 conn=1 B->C PUBLISH flags=0x2 remaining_length=24 dup=false qos=1 retain=false packet_id=1 topic="demo/hello" payload_len=10 payload=68 65 6c 6c 6f 20 6d 71 74 74
10:17:29.497566 conn=1 B->C raw[26]=32 18 00 0a 64 65 6d 6f 2f 68 65 6c 6c 6f 00 01 68 65 6c 6c 6f 20 6d 71 74 74
10:17:29.497693 conn=2 C->B DISCONNECT flags=0x0 remaining_length=0
10:17:29.497721 conn=2 C->B raw[2]=e0 00
10:17:29.497865 conn=2 代理结束
10:17:29.498324 conn=1 C->B PUBACK flags=0x0 remaining_length=2 packet_id=1
10:17:29.498349 conn=1 C->B raw[4]=40 02 00 01
10:17:30.010864 conn=1 C->B DISCONNECT flags=0x0 remaining_length=0
10:17:30.011007 conn=1 C->B raw[2]=e0 00
10:17:30.011988 conn=1 代理结束
```

都可以对着规范读：

- `C->B CONNECT` 那行后面 `raw[24]` 是完整字节：`10` 固定头，`16` 剩余长度 22，
  `00 04 4d 51 54 54` = "MQTT"，`04` 协议级别，`02` flags（CleanSession=1），`00 1e` KeepAlive=30，
  `00 0a` ClientId 长度 10，后面是 `phone-demo`。
- `C->B PUBLISH flags=0x3` = `0x30 | QoS1(0x02) | RETAIN(0x01)`；`raw[26]=33 18 ...` 中
  `33` 就是固定头字节，`18` 是剩余长度 24。
- 出站给订阅者的 PUBLISH 是 `flags=0x2`（RETAIN=0），因为它是实时投递而不是订阅补发 [MQTT-3.3.1-9]；
  发布者收到的 `PUBACK` 和订阅者收到的 PUBLISH packet id 是各自独立的编号。

不想要十六进制就去掉 `-hex`：

```bash
./bin/mqttsniff -listen :1884 -upstream 127.0.0.1:1883
```

**解码失败时不会断开连接**：`mqttsniff` 复用 `broker/mqtt` 的严格校验（比 mochi 严格，例如 SUBSCRIBE filter
`a/#/b` 我们判为畸形、mochi 会回 SUBACK `0x80`；剩余长度超过 16MB 我们拒绝、mochi 接受）。
遇到无法解析的报文时，`mqttsniff` 会先打印一行
`conn=N <dir> 无法解析: <err>，转为透传`，把已读出的原始字节原样转发给 broker，
然后这条连接的两个方向都切换为 `io.Copy` 透传直到结束——客户端仍会收到 broker 的真实响应
（如 `90 03 00 01 80`），抓包工具本身不改变 broker 的行为。透传模式下某一端读到 EOF 时，
代理会对目标连接做半关闭（`CloseWrite`）把 EOF 传给对端，所以客户端异常断开（例如 App 被 force-stop、
没发 DISCONNECT）也会立刻传到 broker、触发遗嘱发布，而不是等 Keep Alive 超时。

## 5. 测试与 CI 本地等价命令

```bash
gofmt -l .                 # 应为空
go vet ./...
go test -race ./...
```

`go test -race ./...` 覆盖：

- `broker/mqtt`：14 种报文的黄金字节、往返、畸形输入、fuzz 种子、随机字节不 panic，以及与 mochi 的交叉验证；
- `internal/hooks/auth`、`internal/hooks/eventlog`、`internal/brokerapp`：认证规则、全部事件回调、真实 broker 事件日志；
- `cmd/mqttsniff`：代理 + 抓包打印；
- `cmd/weblab`：静态文件服务器（`/`、`/index.html` 重定向保留查询参数、`no-store`、缺失文件 404）；
- `internal/brokerapp`：除认证/协议版本外，新增 `TestWebsocketPahoPubSub`（Paho 以 `ws://.../mqtt` 连接、订阅发布一条消息、断言 eventlog 记录 WS 客户端的 CONNECT/SUBSCRIBE/PUBLISH）；
- `interop`：Paho 客户端对 QoS 0/1/2、retain、通配符的自动化断言（测试内自起 mochi broker）。

## 6. 互通测试（mosquitto + Paho）

```bash
./interop/run.sh              # 优先 docker eclipse-mosquitto:2；没有 docker 会退回本机 mosquitto
./interop/run.sh --local      # 强制用本机 mosquitto_pub/mosquitto_sub（brew install mosquitto）
KEEP_TMP=1 ./interop/run.sh   # 保留 broker 日志与各客户端输出
```

脚本会自动编译 `mqttd` / `mqttc`、选随机端口启动 broker，然后跑 20 项矩阵
（QoS 0/1/2 双向、retain、遗嘱 kill -9、`+`/`#` 通配符、CleanSession=0 离线队列、
keepalive 超时、重复 ClientId 抢占、100KB 大 payload、非法 topic 被拒）。
完整输出与说明见 `interop/README.md`。

Paho 自动化断言（也可以单独跑）：

```bash
go test -race ./interop -v
```

## 7. 手机 App 如何连（Android，见 `android/` 目录）

App 是另一个 worker/目录在做（`android/`），它只需要一个能连的 broker 地址。

### 方式 A：USB + `adb reverse`（推荐，不用管 Wi-Fi）

```bash
# 1. 启动 broker（监听本机所有网卡即可，也可只监听 127.0.0.1）
./bin/mqttd -addr :1883 -debug

# 2. 把手机的 1883 端口反向映射到 Mac 的 1883
adb reverse tcp:1883 tcp:1883

# 3. App 里 broker 地址填：
#    127.0.0.1:1883
```

`adb reverse` 让手机上的 `127.0.0.1:1883` 直接通到电脑的 1883 端口；断开 USB 后映射失效，重插要重新执行。
如果想看 App 发的每个报文，把第 2 步映射到 `mqttsniff` 的端口即可：

```bash
./bin/mqttsniff -listen :1884 -upstream 127.0.0.1:1883 -hex &
adb reverse tcp:1883 tcp:1884
# App 仍填 127.0.0.1:1883，流量会经过 mqttsniff 打印出来
```

（或者 `adb reverse tcp:1884 tcp:1884`，App 填 `127.0.0.1:1884`；两种都行，关键是两端端口对齐。）

### 方式 B：同一 Wi-Fi 局域网

1. 确认 Mac 的局域网 IP 是 `192.168.2.16`（系统设置 → 网络 → Wi-Fi → 详细信息 → IP 地址；
   或者 `ipconfig getifaddr en0`）。
2. broker 必须监听所有网卡：`./bin/mqttd -addr :1883 -debug`（不要只写 `127.0.0.1:1883`）。
3. 手机和 Mac 连同一个 Wi-Fi，App 里 broker 地址填 `192.168.2.16:1883`。
4. macOS 可能弹出防火墙提示，需要允许 `mqttd` 接受传入连接。
5. 想在局域网下抓包：`./bin/mqttsniff -listen :1884 -upstream 127.0.0.1:1883 -hex`，App 地址填
   `192.168.2.16:1884`。

### App 连不上时的排查顺序

```bash
# 1. broker 活着吗？
nc -z 127.0.0.1 1883 && echo broker-ok
# 2. 用 mqttc 从电脑上连一下，确认用户名/密码/匿名设置
./bin/mqttc sub -h 127.0.0.1:1883 -t '#' -q 0 -v
# 3. 看 mqttd -debug 有没有 CONNECT / AUTH 日志：
#    event=CONNECT client="..." ... 说明 TCP 和 CONNECT 都到了
#    只有 AUTH 后没有 SESSION_ESTABLISH，多半是 -allow-anonymous=false 却没带账号
# 4. adb reverse --list 确认映射还在
```

## 8. 网页看直播（浏览器 + mqtt.js + WebRTC）

电脑浏览器看手机摄像头（或 Mac 假摄像头）直播：MQTT 走 WebSocket 传信令，WebRTC 传视频，同一 Wi-Fi 下媒体 P2P 直连，不需要 STUN/TURN。完整协议、时序图、验证截图和排障见 [`docs/webrtc.md`](webrtc.md)。

### 三个终端

```bash
# 终端 1：broker（TCP :1883 + WebSocket :8086）
./bin/mqttd -addr :1883 -ws-addr :8086 -debug

# 终端 2：静态文件服务器（把 web/ 发到 :8090，启动时打印局域网 IP 与默认 WS 地址）
./bin/weblab -addr :8090 -dir ./web
```

终端 3 用 Mac 浏览器打开页面（假摄像头自测，不需要手机）：

```bash
# 假摄像头：必须用 localhost/127.0.0.1 打开（浏览器只在安全上下文开放网页摄像头）
open "http://localhost:8090/fakecam.html"
# 观看端：从 Mac 的 :8090 打开，默认 WS 自动是 ws://192.168.2.16:8086
open "http://192.168.2.16:8090/index.html?cam=phone"
# 或者打开即开始观看（auto=1）
open "http://192.168.2.16:8090/index.html?cam=phone&auto=1"
```

- 先在假摄像头页打开「开始直播」开关（可勾选麦克风），再在观看端点「开始观看」；页面应显示 Mac 画面、`PC: 已连接`，每 2 秒刷新 `framesReceived/framesDecoded/帧率/分辨率/packetsLost`。
- 打开 `http://192.168.2.16:8090/index.html?...` 时 Go `http.FileServer` 会 301 到 `/?...`（查询参数保留），直接开 `/?ws=...` 也一样。
- URL 参数：`?ws=ws://主机:8086`（默认从页面所在主机推导）、`?cam=phone`（camId，`[a-z0-9-]{1,32}`）、`?auto=1`（打开即开始观看）、`?stun=...`（可选，局域网留空）。`fakecam.html` 支持同样的 `ws/cam/auto` 和 `mic=0`。
- 端口被占用时（例如 Expo 等开发服务器）换端口并在页面里改 WS 地址或加 `?ws=ws://主机:18084`：`./bin/mqttd -addr :1883 -ws-addr :18084 -debug`；默认 `:8086` 绑不上时启动会打印中文错误，提示换端口或 `-ws-addr ""` 关闭。

**用手机直播**：手机和 Mac 连同一个 Wi-Fi，App 里 broker 填 `192.168.2.16:1883`（`adb reverse tcp:1883 tcp:1883` 只解决信令 TCP，**媒体流必须走同一 Wi-Fi**）；手机打开直播开关后，电脑浏览器打开 `http://192.168.2.16:8090/index.html?cam=phone`。

**第二个观看页**：同一时刻只支持一个观看端。再开一个观看页时，摄像头端会给旧观看端发 `bye(reason=replaced)`，旧页面显示「已被新观看端替换」；关闭直播开关或观看端挂断时，对端也会收到对应 `bye`。

**常见现象**：

| 现象 | 处理 |
|---|---|
| 连不上 broker（MQTT 错误） | 确认 `mqttd` 有 `-ws-addr` 且没被占用；`lsof -nP -iTCP:8086 -sTCP:LISTEN`；页面是 `https://` 时不能连 `ws://`（混合内容被拦）；本实验页面走 `http://` |
| `fakecam` 提示不是安全上下文 / 没有摄像头 | 用 `http://localhost:8090/fakecam.html` 打开；地址栏允许摄像头和麦克风；关闭占用摄像头的 App |
| 有信令但黑屏、`getStats` 无帧 | 两端不在同一 Wi-Fi/网段，或路由器开了 AP 隔离；macOS 防火墙拦截 UDP；误用 `adb reverse` 当媒体通道；点视频播放按钮（自动播放策略） |
| 没声音 | 假摄像头停止直播后重新打开并勾选麦克风；观看端点视频控件取消静音（`auto=1` 时浏览器可能自动静音兜底） |
| 端口 8086 被别的程序占用 | 换 `-ws-addr :18084`，页面 WS 地址同步改（或 `?ws=ws://主机:18084`） |

## 9. 常见问题

- **docker 容器连不上 broker**：容器里的 `127.0.0.1` 是容器自己。`interop/run.sh` 用
  `host.docker.internal`（并加 `--add-host=host.docker.internal:host-gateway`）访问宿主机；
  broker 必须监听 `:端口` 而不是 `127.0.0.1:端口`。
- **`go test ./...` 很慢 / 卡住**：单独跑 `go test ./broker/mqtt`、`go test ./internal/...`、`go test ./interop` 定位；
  互通脚本用 `KEEP_TMP=1` 保留日志。
- **端口被占用**：换 `-addr :1884`（或 `:0` 让系统挑），`mqttsniff` 的 `-listen` 与客户端 `-h` 一起改。

## 公网部署后的用法

浏览器打开 `https://<域名>/`，MQTT WebSocket 地址默认是同域 `wss://<域名>/mqtt`；在观看端或 fakecam 填写 MQTT 用户名和密码。手机 App 的 broker 填 `<域名>:1883`，并填写同一账号密码。

网页会将账号密码保存到浏览器 localStorage。实验时也可通过 `?u=用户名&P=密码` 填入；URL 参数会留在浏览器历史里，只在实验时使用。
