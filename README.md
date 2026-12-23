# mqtt-lab

用 Go 从零实现一个 MQTT 3.1.1 broker，配一个 Android 客户端 App，亲手把 MQTT 协议跑通。

## 目录（规划）

| 目录 | 内容 |
|---|---|
| `broker/` | Go 标准库实现的 MQTT 3.1.1 broker（报文编解码、会话、QoS、保留消息、遗嘱、keepalive） |
| `cmd/mqttd/` | broker 入口 |
| `cmd/mqttc/` | 复用同一套编解码的命令行客户端（pub / sub） |
| `interop/` | 与标准客户端（mosquitto、paho）的互通测试 |
| `android/` | Kotlin + Jetpack Compose + HiveMQ MQTT Client 的实验 App |
| `docs/` | 协议笔记：报文格式、QoS 时序、会话/保留/遗嘱语义、运行手册 |

详细说明见各目录 README 与 `docs/`。
