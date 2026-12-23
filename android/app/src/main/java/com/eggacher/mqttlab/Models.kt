package com.eggacher.mqttlab

import java.util.UUID

/** 连接状态栏使用的四种状态，对应 HiveMQ 客户端状态与自动重连过程。 */
enum class ConnectionStatus {
    Disconnected,
    Connecting,
    Connected,
    Reconnecting,
}

/** 顶部连接状态条的 UI 状态：status 决定颜色，detail 展示 CONNACK 结果或断开原因。 */
data class ConnectionUiState(
    val status: ConnectionStatus = ConnectionStatus.Disconnected,
    val detail: String = "尚未连接",
    val server: String = "",
    val sessionPresent: Boolean? = null,
)

/** 连接页表单。会整体保存到 SharedPreferences，下次打开 App 自动回填。 */
data class ConnectionForm(
    val host: String = "127.0.0.1",
    val port: String = "1883",
    val clientId: String = randomClientId(),
    val username: String = "",
    val password: String = "",
    // Clean Session：true = 新会话（断开即丢弃订阅与离线消息）；false = 持久会话
    val cleanSession: Boolean = true,
    val keepAlive: String = "60",
    val autoReconnect: Boolean = true,
    val willEnabled: Boolean = false,
    val willTopic: String = "lab/will",
    val willPayload: String = "android-client-offline",
    val willQos: Int = 1,
    val willRetain: Boolean = false,
    val demoMode: Boolean = false,
)

/**
 * MQTT 3.1.1 规定 ClientId 最长 23 字节（broker 可以放宽，但换个短一点的更稳妥）。
 * 这里默认生成 android-<8 位随机十六进制>，方便在 broker 日志里认出是手机客户端。
 */
fun randomClientId(): String {
    return "android-" + UUID.randomUUID().toString().replace("-", "").take(8)
}

enum class SubscriptionStatus {
    Pending,
    Granted,
    Failed,
}

/** 一条订阅记录：请求的 QoS 与 SUBACK 返回结果。 */
data class SubscriptionEntry(
    val filter: String,
    val requestedQos: Int,
    val status: SubscriptionStatus = SubscriptionStatus.Pending,
    val grantedQos: Int? = null,
    val detail: String = "等待 SUBACK…",
    val removing: Boolean = false,
)

enum class MessageDirection {
    Incoming,
    Outgoing,
}

/** 消息时间线中的一条记录（收或发）。 */
data class TimelineMessage(
    val id: Long,
    val direction: MessageDirection,
    val topic: String,
    val payload: String,
    val qos: Int,
    val retain: Boolean,
    val timestamp: Long,
    val note: String? = null,
)

/** 发布页展示的最后一次发布结果。 */
data class PublishUiResult(
    val success: Boolean,
    val text: String,
)
