# 互通测试（interop）

目的：用**别人写的标准 MQTT 客户端**（mosquitto、Eclipse Paho）跑我们的 broker（基于 mochi-mqtt +
eventlog/auth hooks 的 `mqttd`），验证协议行为不是"自己跟自己对"。

目录里有两类测试：

| 文件 | 内容 |
|---|---|
| `paho_test.go` | Go 自动化断言：测试进程内用 `internal/brokerapp` 起 broker，再用 Paho 客户端验证 QoS 0/1/2、QoS 降级、retain（含空 payload 清除）、`+`/`#` 通配符与 `$SYS` 规则 |
| `run.sh` | 端到端矩阵脚本：启动编译好的 `mqttd` 到随机端口，用 `mosquitto_pub/mosquitto_sub` 与我们的 `mqttc` 互相收发，跑 20 项用例 |
| `raw_probe.py` | 原始 socket 探针：发标准客户端不会发的报文（keepalive=2 后沉默、非法 PUBLISH topic、非法 SUBSCRIBE filter）验证 broker 的拒绝行为 |
| `README.md` | 本文件：矩阵结果与一次完整跑通的输出 |

`interop` 现在与根模块在同一个 `go.mod` 里（根模块允许使用 mochi-mqtt 与 paho 后，不再需要独立 `go.mod`）。

## 怎么跑

```bash
# 在仓库根目录
go test -race ./interop -v          # Paho 自动化断言
./interop/run.sh                    # mosquitto 矩阵（优先 docker eclipse-mosquitto:2，拉不到退回本机 mosquitto）
./interop/run.sh --local            # 强制用本机 mosquitto_pub/mosquitto_sub（brew install mosquitto）
KEEP_TMP=1 ./interop/run.sh         # 保留临时目录（broker 日志、各客户端输出）
```

标准客户端的选择逻辑：

1. 优先 `docker run --rm --add-host=host.docker.internal:host-gateway eclipse-mosquitto:2 mosquitto_pub/sub ...`；
   容器访问宿主机 broker 用 `host.docker.internal`，所以 broker 监听 `:随机端口`（所有网卡）。
2. 本地没有镜像会先 `docker pull eclipse-mosquitto:2`；docker 不可用或拉取失败则退回本机
   `mosquitto_pub/mosquitto_sub`（`brew install mosquitto`），地址用 `127.0.0.1`。

## 矩阵结果（docker eclipse-mosquitto:2，20/20 PASS）

| # | 用例 | 关键命令（脚本内自动执行） | 结论 |
|---|---|---|---|
| 1-3 | QoS 0/1/2：`mqttc pub → broker → mosquitto_sub` | `mqttc pub -t interop/qos/from-mqttc-$q -m ... -q $q`；`mosquitto_sub -t ... -q $q -C 1` | 收到对应 payload；`-q 1/2` 时 `mqttc` 等到确认才退出 → PASS |
| 4-6 | QoS 0/1/2：`mosquitto_pub → broker → mqttc sub` | `mosquitto_pub -t interop/qos/from-std-$q -m ... -q $q`；`mqttc sub -t ... -q $q -v` | `mqttc sub -v` 的 JSON 里 `"qos":$q` 与 payload 正确 → PASS |
| 7 | retain：mosquitto 发布保留 → 新订阅的 `mqttc` 收到 RETAIN=1 | `mosquitto_pub -r -q 1 -t interop/retain/from-std -m retained-by-mosquitto`；随后 `mqttc sub -v` | JSON 中 `"retain":true`、payload 正确 → PASS |
| 8 | retain：`mqttc pub -r` → 新订阅的 `mosquitto_sub` 收到 RETAIN=1 | `mqttc pub -q 1 -r -t interop/retain/from-ours ...`；`mosquitto_sub -F '%t\|%q\|%r\|%p' -C 1` | 输出 `interop/retain/from-ours\|1\|1\|retained-by-mqttc` → PASS |
| 9 | retain 清除：空 payload 保留发布 | `mosquitto_pub -t interop/retain/from-ours -n -q 1 -r`；新 `mqttc sub` | 清除后新订阅收不到补发 → PASS |
| 10 | 遗嘱：`kill -9` mosquitto_sub，观察者收到 will | `mosquitto_sub --will-topic interop/will/std --will-payload std-killed-by-9 --will-qos 1` 后 `docker kill -s KILL`（本机模式是 `kill -9`）；观察者 `mqttc sub -t 'interop/will/#' -v` | 观察者收到 `{"topic":"interop/will/std",...,"payload":"std-killed-by-9"}` → PASS |
| 11 | 通配符 `+` | `mosquitto_sub -t 'interop/wild/+/temp' -C 2`；`mqttc pub` 到 `room1/temp`、`room1/temp/extra`、`room2/temp` | 收到 `room1/temp`、`room2/temp`，未收到 `room1/temp/extra` → PASS |
| 12 | 通配符 `#` 与 `$` 规则 | `mosquitto_sub -t '#' -W 3`；`mqttc pub` 到 `interop/hash/a/b/c` 与 `$SYS/interop/hidden` | 收到 `interop/hash/a/b/c`，未收到 `$SYS/interop/hidden` [MQTT-4.7.2-1] → PASS |
| 13 | CleanSession=0 离线队列 | `mosquitto_sub -c -i offline-sub-$$ -q 1 -t interop/offline` 上线后 kill -9；`mqttc pub -q 1`；同 ClientId 重连 | 重连后收到 `queued-while-offline` → PASS |
| 14 | Keep Alive 1.5 倍超时 | `python3 interop/raw_probe.py keepalive 127.0.0.1 $PORT`：CONNECT(keepalive=2) 后沉默 | broker 在 **3.00s**（1.5×2）断开；broker 日志出现 `event=DISCONNECT client="probe-keepalive"` → PASS |
| 15 | 重复 ClientId 抢占 | 两个 `mosquitto_sub -i dup-client-$$`；第二个上线后 `mqttc pub` | 旧连接被踢退出（broker 日志 `error="session taken over"`），新连接收到 `after-takeover` → PASS |
| 16 | 100KB 大 payload：mosquitto → mqttc | `mosquitto_pub -q 1 -s < payload-100k.bin`（Docker 用 stdin 传入文件）；`mqttc sub` 输出 | `mqttc` 收到 102400 字节，逐字节长度一致 → PASS |
| 17 | 100KB 大 payload：mqttc → mosquitto | `mqttc pub -q 1 -m "$(cat payload-100k.bin)"`；`mosquitto_sub -C 1` | `mosquitto_sub` 收到 102400 字节 → PASS |
| 18 | 非法 PUBLISH topic 被断开 | `raw_probe.py bad-topic`：PUBLISH topic=`a/+/b` | broker 直接断开连接；日志 `protocol violation: topic contains wildcards` → PASS |
| 19 | 非法 SUBSCRIBE filter 被拒 | `raw_probe.py bad-filter`：SUBSCRIBE filter=`a/#/b` | broker 回 `90 03 00 01 80`（SUBACK 失败码 0x80）拒绝该订阅 → PASS |
| 20 | `mqttc` 本地校验 | `mqttc pub -t 'a/+/b' -m x` | 复用的 `broker/mqtt.ValidateTopicName` 直接报错退出（exit 2）→ PASS |

几点说明：

- **用例 14 为什么 keepalive 用 2**：mochi 的 keepalive 公式是 `keepalive + keepalive/2`（整数除法），
  keepalive=1 会得到 1s 而不是 1.5s；取偶数 2 才精确等于规范要求的 1.5 倍（3s）。
- **用例 19 的拒绝方式**：我们的 `broker/mqtt` 解码器对 `a/#/b` 是严格拒绝的；mochi 让报文进入业务层后
  用 SUBACK `0x80` 拒绝该订阅（[MQTT-3.9.3-2]），同样不会让非法订阅生效。`raw_probe.py` 两种结果都接受。
- **用例 16 的 Docker 细节**：`mosquitto_pub -f` 在容器里读不到宿主机文件，所以统一用 `-s` 从 stdin 喂 100KB，
  容器用 `docker run -i` 保持 stdin。
- **遗嘱用例**在 Docker 模式下是 `docker kill -s KILL <container>`（对容器主进程即 SIGKILL，等价 `kill -9`）；
  本机 mosquitto 模式下直接 `kill -9 <pid>`。

## 一次完整跑通的输出

命令：`./interop/run.sh`（docker `eclipse-mosquitto:2`）

```
==> 编译 mqttd 与 mqttc
==> 启动 broker: mqttd -addr :65060 -debug
    broker PID=81195 端口=65060 标准客户端: docker eclipse-mosquitto:2 (mosquitto 2.x)

[PASS] QoS 0: mqttc pub → broker → mosquitto_sub — topic=interop/qos/from-mqttc-0, mqttc 等到确认并退出
[PASS] QoS 1: mqttc pub → broker → mosquitto_sub — topic=interop/qos/from-mqttc-1, mqttc 等到确认并退出
[PASS] QoS 2: mqttc pub → broker → mosquitto_sub — topic=interop/qos/from-mqttc-2, mqttc 等到确认并退出
[PASS] QoS 0: mosquitto_pub → broker → mqttc sub — topic=interop/qos/from-std-0, 投递 QoS=0
[PASS] QoS 1: mosquitto_pub → broker → mqttc sub — topic=interop/qos/from-std-1, 投递 QoS=1
[PASS] QoS 2: mosquitto_pub → broker → mqttc sub — topic=interop/qos/from-std-2, 投递 QoS=2
[PASS] retain: mosquitto_pub -r → 新订阅的 mqttc 收到 RETAIN=1 补发 — topic=interop/retain/from-std
[PASS] retain: mqttc pub -r → 新订阅的 mosquitto_sub 收到 RETAIN=1 补发 — topic=interop/retain/from-ours
[PASS] retain: 空 payload 保留发布清除保留消息 — mosquitto_pub -n -r 清除后，新订阅收不到补发
    kill -9 遗嘱发布者 (will-victim-81125) …
[PASS] 遗嘱: kill -9 mosquitto_sub → 观察者收到 will — topic=interop/will/std qos=1
[PASS] 通配符: '+' 匹配恰好一层 — 收到 room1/temp 与 room2/temp，未收到 room1/temp/extra
[PASS] 通配符: '#' 匹配多层且不匹配 $ 开头主题 — 收到 interop/hash/a/b/c，未收到 $SYS/interop/hidden
[PASS] CleanSession=0 离线队列: 断线期间 QoS 1 消息重连后补发 — clientId=offline-sub-81125, 收到 queued-while-offline
[PASS] keepalive: 1.5 倍超时断开 — PASS keepalive: CONNECT(keepalive=2) 后保持沉默，broker 在 3.00s 断开连接（1.5 倍超时=3s）
[PASS] 重复 ClientId 抢占: 旧连接被踢掉，新连接正常收发 — clientId=dup-client-81125
[PASS] 100KB 大 payload: mosquitto_pub -f → mqttc sub — 收到 102400 字节
[PASS] 100KB 大 payload: mqttc pub -m → mosquitto_sub — 收到 102400 字节
[PASS] 非法 topic 被拒: PUBLISH topic='a/+/b' 被 broker 断开 — PASS bad-topic: PUBLISH topic='a/+/b' 被 broker 断开连接（0.00s）; broker 日志: protocol violation: topic contains wildcards
[PASS] 非法 topic 被拒: SUBSCRIBE filter='a/#/b' 被拒绝 — PASS bad-filter: SUBSCRIBE filter='a/#/b' 被拒绝，SUBACK 返回码 0x80 (bytes=90 03 00 01 80); broker 日志: SUBACK reason_codes=[128]
[PASS] 非法 topic 被拒: mqttc 本地校验直接拒绝 — exit=2: mqttc pub: 非法 topic: mqtt: 报文格式错误: PUBLISH topic 不能包含通配符 "a/+/b" [MQTT-3.3.2-2]

================ 互通测试矩阵结果 ================
PASS | QoS 0: mqttc pub → broker → mosquitto_sub              | topic=interop/qos/from-mqttc-0, mqttc 等到确认并退出
PASS | QoS 1: mqttc pub → broker → mosquitto_sub              | topic=interop/qos/from-mqttc-1, mqttc 等到确认并退出
PASS | QoS 2: mqttc pub → broker → mosquitto_sub              | topic=interop/qos/from-mqttc-2, mqttc 等到确认并退出
PASS | QoS 0: mosquitto_pub → broker → mqttc sub              | topic=interop/qos/from-std-0, 投递 QoS=0
PASS | QoS 1: mosquitto_pub → broker → mqttc sub              | topic=interop/qos/from-std-1, 投递 QoS=1
PASS | QoS 2: mosquitto_pub → broker → mqttc sub              | topic=interop/qos/from-std-2, 投递 QoS=2
PASS | retain: mosquitto_pub -r → 新订阅的 mqttc 收到 RETAIN=1 补发 | topic=interop/retain/from-std
PASS | retain: mqttc pub -r → 新订阅的 mosquitto_sub 收到 RETAIN=1 补发 | topic=interop/retain/from-ours
PASS | retain: 空 payload 保留发布清除保留消息         | mosquitto_pub -n -r 清除后，新订阅收不到补发
PASS | 遗嘱: kill -9 mosquitto_sub → 观察者收到 will     | topic=interop/will/std qos=1
PASS | 通配符: '+' 匹配恰好一层                          | 收到 room1/temp 与 room2/temp，未收到 room1/temp/extra
PASS | 通配符: '#' 匹配多层且不匹配 $ 开头主题     | 收到 interop/hash/a/b/c，未收到 $SYS/interop/hidden
PASS | CleanSession=0 离线队列: 断线期间 QoS 1 消息重连后补发 | clientId=offline-sub-81125, 收到 queued-while-offline
PASS | keepalive: 1.5 倍超时断开                             | PASS keepalive: CONNECT(keepalive=2) 后保持沉默，broker 在 3.00s 断开连接（1.5 倍超时=3s）
PASS | 重复 ClientId 抢占: 旧连接被踢掉，新连接正常收发 | clientId=dup-client-81125
PASS | 100KB 大 payload: mosquitto_pub -f → mqttc sub          | 收到 102400 字节
PASS | 100KB 大 payload: mqttc pub -m → mosquitto_sub          | 收到 102400 字节
PASS | 非法 topic 被拒: PUBLISH topic='a/+/b' 被 broker 断开 | PASS bad-topic: PUBLISH topic='a/+/b' 被 broker 断开连接（0.00s）; broker 日志: protocol violation: topic contains wildcards
PASS | 非法 topic 被拒: SUBSCRIBE filter='a/#/b' 被拒绝    | PASS bad-filter: SUBSCRIBE filter='a/#/b' 被拒绝，SUBACK 返回码 0x80 (bytes=90 03 00 01 80); broker 日志: SUBACK reason_codes=[128]
PASS | 非法 topic 被拒: mqttc 本地校验直接拒绝        | exit=2: mqttc pub: 非法 topic: mqtt: 报文格式错误: PUBLISH topic 不能包含通配符 "a/+/b" [MQTT-3.3.2-2]
--------------------------------------------------
通过 20 项，失败 0 项（标准客户端: docker eclipse-mosquitto:2 (mosquitto 2.x)）
```

## Paho 自动化断言输出

```
$ go test -race ./interop -v
=== RUN   TestPahoQoS0_1_2
=== RUN   TestPahoQoS0_1_2/QoS0
=== RUN   TestPahoQoS0_1_2/QoS1
=== RUN   TestPahoQoS0_1_2/QoS2
--- PASS: TestPahoQoS0_1_2 (0.62s)
    --- PASS: TestPahoQoS0_1_2/QoS0 (0.20s)
    --- PASS: TestPahoQoS0_1_2/QoS1 (0.21s)
    --- PASS: TestPahoQoS0_1_2/QoS2 (0.20s)
=== RUN   TestPahoQoSDowngrade
--- PASS: TestPahoQoSDowngrade (0.00s)
=== RUN   TestPahoRetain
--- PASS: TestPahoRetain (0.61s)
=== RUN   TestPahoWildcard
--- PASS: TestPahoWildcard (0.61s)
PASS
ok      github.com/eggacher/mqtt-lab/interop
```

（`paho_test.go` 用与 `cmd/mqttd` 相同的 `internal/brokerapp` 装配在测试进程内起 broker，
Paho 断言 QoS 0/1/2 往返、订阅 QoS 1 收到 QoS 2 发布时的降级、retain 补发/清除、`+`/`#` 与 `$SYS` 规则。）
