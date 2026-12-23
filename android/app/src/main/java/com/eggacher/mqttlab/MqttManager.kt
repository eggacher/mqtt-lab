package com.eggacher.mqttlab

import android.util.Log
import com.hivemq.client.mqtt.MqttClient
import com.hivemq.client.mqtt.MqttClientState
import com.hivemq.client.mqtt.MqttGlobalPublishFilter
import com.hivemq.client.mqtt.MqttVersion
import com.hivemq.client.mqtt.datatypes.MqttQos
import com.hivemq.client.mqtt.exceptions.MqttClientStateException
import com.hivemq.client.mqtt.lifecycle.MqttClientDisconnectedContext
import com.hivemq.client.mqtt.lifecycle.MqttDisconnectSource
import com.hivemq.client.mqtt.mqtt3.Mqtt3AsyncClient
import com.hivemq.client.mqtt.mqtt3.exceptions.Mqtt3ConnAckException
import com.hivemq.client.mqtt.mqtt3.exceptions.Mqtt3SubAckException
import com.hivemq.client.mqtt.mqtt3.message.connect.connack.Mqtt3ConnAckReturnCode
import com.hivemq.client.mqtt.mqtt3.message.publish.Mqtt3Publish
import com.hivemq.client.mqtt.mqtt3.message.subscribe.suback.Mqtt3SubAckReturnCode
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.nio.charset.StandardCharsets
import java.util.concurrent.CompletionException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.ExecutionException
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong

/**
 * MQTT 3.1.1 连接与收发管理。
 *
 * 只使用 HiveMQ MQTT Client（com.hivemq:hivemq-mqtt-client），
 * 通过 MqttClient.builder().useMqttVersion3() 构建 Mqtt3Client：
 * HiveMQ 的 Mqtt3Client 固定使用协议版本 MQTT_3_1_1（MqttVersion.MQTT_3_1_1）。
 *
 * 所有方法都可以从主线程调用；HiveMQ 的回调运行在 Netty 线程上，
 * 因此共享状态（StateFlow）的更新都加锁，保证线程安全。
 */
class MqttManager {

    private val _connection = MutableStateFlow(ConnectionUiState())
    val connection: StateFlow<ConnectionUiState> = _connection.asStateFlow()

    private val _subscriptions = MutableStateFlow<List<SubscriptionEntry>>(emptyList())
    val subscriptions: StateFlow<List<SubscriptionEntry>> = _subscriptions.asStateFlow()

    private val _messages = MutableStateFlow<List<TimelineMessage>>(emptyList())
    val messages: StateFlow<List<TimelineMessage>> = _messages.asStateFlow()

    private val _publishResult = MutableStateFlow<PublishUiResult?>(null)
    val publishResult: StateFlow<PublishUiResult?> = _publishResult.asStateFlow()

    /**
     * 按主题前缀分发的入站消息处理器（直播信令用）。
     *
     * 命中前缀的入站消息只交给处理器、**不进**消息时间线（避免 SDP/candidate 刷屏）；
     * 没命中任何处理器的消息仍然跟以前一样进时间线。
     */
    private val topicHandlers = CopyOnWriteArrayList<TopicHandler>()

    private val stateLock = Any()
    private val messageId = AtomicLong(0)

    @Volatile
    private var client: Mqtt3AsyncClient? = null

    /** 用户主动点了 Disconnect：此时忽略旧连接回调，并取消自动重连。 */
    @Volatile
    private var manualDisconnect = false

    /** 演示模式：连接成功后自动订阅一次。 */
    @Volatile
    private var pendingAutoSubscribe: Pair<String, Int>? = null

    // ------------------------------------------------------------------
    // 连接 / 断开
    // ------------------------------------------------------------------

    fun connect(form: ConnectionForm, autoSubscribe: Pair<String, Int>? = null) {
        val host = form.host.trim()
        val port = form.port.trim().toIntOrNull()
        val keepAlive = form.keepAlive.trim().toIntOrNull()
        val clientId = form.clientId.trim()

        if (host.isEmpty()) {
            reportLocalError("Host 不能为空")
            return
        }
        if (port == null || port !in 1..65535) {
            reportLocalError("Port 无效：请输入 1-65535 的数字")
            return
        }
        if (keepAlive == null || keepAlive !in 0..65535) {
            reportLocalError("Keep Alive 无效：请输入 0-65535 的整数（0 表示关闭心跳）")
            return
        }
        if (clientId.isEmpty()) {
            reportLocalError("ClientId 不能为空（MQTT 3.1.1 的 Clean Session=false 必须带 ClientId）")
            return
        }
        val willTopic = form.willTopic.trim()
        if (form.willEnabled && willTopic.isEmpty()) {
            reportLocalError("已启用遗嘱，但 Will Topic 为空")
            return
        }

        // 丢弃旧 client；置 manualDisconnect 期间旧监听器不会改写 UI 状态
        manualDisconnect = true
        pendingAutoSubscribe = null
        val oldClient = synchronized(stateLock) {
            val old = client
            client = null
            old
        }
        if (oldClient != null) {
            try {
                oldClient.disconnect()
            } catch (_: Throwable) {
                // 旧连接可能已经断开，忽略
            }
        }
        manualDisconnect = false

        val endpoint = "tcp://$host:$port"
        _connection.value = ConnectionUiState(
            status = ConnectionStatus.Connecting,
            detail = "正在连接 $endpoint …",
            server = endpoint,
        )

        // 这里先留一个可空变量，监听器在 buildAsync() 之后就会拿到真正的 client 实例
        var built: Mqtt3AsyncClient? = null

        val builder = MqttClient.builder()
            // MQTT 3.1.1：useMqttVersion3() 返回 Mqtt3ClientBuilder，协议版本固定为 MQTT_3_1_1
            .useMqttVersion3()
            .identifier(clientId)
            .serverHost(host)
            .serverPort(port)
            .transportConfig()
                .socketConnectTimeout(5, TimeUnit.SECONDS)
                .mqttConnectTimeout(10, TimeUnit.SECONDS)
                .applyTransportConfig()

        if (form.username.isNotBlank()) {
            builder.simpleAuth()
                .username(form.username)
                .password(form.password.toByteArray(StandardCharsets.UTF_8))
                .applySimpleAuth()
        }

        if (form.willEnabled) {
            try {
                builder.willPublish()
                    .topic(willTopic)
                    .payload(form.willPayload.toByteArray(StandardCharsets.UTF_8))
                    .qos(qosOf(form.willQos))
                    .retain(form.willRetain)
                    .applyWillPublish()
            } catch (t: Throwable) {
                reportLocalError("遗嘱 Topic 无效：${t.message ?: t.javaClass.simpleName}")
                return
            }
        }

        if (form.autoReconnect) {
            // 自动重连：首次等待 1 秒，之后指数退避，最长 10 秒
            builder.automaticReconnect()
                .initialDelay(1, TimeUnit.SECONDS)
                .maxDelay(10, TimeUnit.SECONDS)
                .applyAutomaticReconnect()
        }

        builder.addConnectedListener {
            val c = built ?: return@addConnectedListener
            if (client !== c) return@addConnectedListener
            // 兜底校验：确保实际协商的协议版本是 MQTT 3.1.1
            if (c.config.mqttVersion != MqttVersion.MQTT_3_1_1) {
                Log.w(TAG, "协议版本不是 MQTT_3_1_1: ${c.config.mqttVersion}")
            }
            _connection.value = ConnectionUiState(
                status = ConnectionStatus.Connected,
                // 首次连接随后会被 connect() Future 的 CONNACK 详情覆盖；自动重连成功时保留这条
                detail = "已连接 $endpoint（MQTT 3.1.1）",
                server = endpoint,
            )
        }

        builder.addDisconnectedListener { ctx ->
            val c = built
            if (c != null) handleDisconnected(c, ctx)
        }

        val newClient = try {
            builder.buildAsync()
        } catch (t: Throwable) {
            reportLocalError("创建 MQTT 客户端失败：${describeThrowable(t)}")
            return
        }
        built = newClient
        pendingAutoSubscribe = autoSubscribe
        synchronized(stateLock) { client = newClient }

        // 全局收包回调：所有已订阅 topic 的入站 PUBLISH 都会到这里；
        // QoS 1/2 由 HiveMQ 在回调返回后自动回 PUBACK / PUBREC+PUBCOMP。
        newClient.publishes(MqttGlobalPublishFilter.ALL) { publish ->
            handleIncoming(newClient, publish)
        }

        // CONNECT 报文：Clean Session、Keep Alive、遗嘱、用户名密码都在连接时带给 broker
        newClient.connectWith()
            .cleanSession(form.cleanSession)
            .keepAlive(keepAlive)
            .send()
            .whenComplete { ack, error ->
                if (client !== newClient) return@whenComplete
                if (error != null) {
                    val state = newClient.state
                    if (state == MqttClientState.DISCONNECTED_RECONNECT ||
                        state == MqttClientState.CONNECTING_RECONNECT
                    ) {
                        // 自动重连接管了后续连接，状态栏保持 Reconnecting
                        return@whenComplete
                    }
                    _connection.value = ConnectionUiState(
                        status = ConnectionStatus.Disconnected,
                        detail = "连接失败：${describeError(error)}",
                        server = endpoint,
                    )
                    return@whenComplete
                }
                if (ack != null) {
                    val sessionText =
                        if (ack.isSessionPresent) "true（broker 恢复了持久会话）" else "false（新会话）"
                    _connection.value = ConnectionUiState(
                        status = ConnectionStatus.Connected,
                        detail = "CONNACK: ${ack.returnCode.name}（0x%02X）· Session Present=$sessionText"
                            .format(ack.returnCode.code),
                        server = endpoint,
                        sessionPresent = ack.isSessionPresent,
                    )
                    val auto = pendingAutoSubscribe
                    pendingAutoSubscribe = null
                    // 每次 CONNECT 成功都重新发一遍本地订阅列表里的订阅：
                    // 手动断开再连接会创建新的 HiveMQ client，而 Clean Session=true 时 broker 已经丢掉了旧订阅，
                    // 但 App 的订阅列表还保留着上次的记录（界面显示已订阅，实际 broker 端已经没有订阅）。
                    // 重新 SUBSCRIBE 在持久会话（Clean Session=false / sessionPresent=true）下也是幂等且合法的。
                    val toRestore = _subscriptions.value
                        .filter { it.status == SubscriptionStatus.Granted }
                        .map { it.filter to it.requestedQos }
                        .toMutableList()
                    if (auto != null && toRestore.none { it.first == auto.first }) {
                        toRestore.add(auto)
                    }
                    for ((filter, qos) in toRestore) {
                        // 走公开的 subscribe()，这样订阅列表里也会刷新等待 SUBACK 的记录
                        subscribe(filter, qos)
                    }
                }
            }
    }

    fun disconnect() {
        manualDisconnect = true
        pendingAutoSubscribe = null
        val oldClient = synchronized(stateLock) {
            val old = client
            client = null
            old
        }
        _connection.value = ConnectionUiState(
            status = ConnectionStatus.Disconnected,
            detail = "已手动断开（发送 DISCONNECT 正常断开，不会触发遗嘱）",
            server = _connection.value.server,
        )
        if (oldClient != null) {
            try {
                oldClient.disconnect()
            } catch (t: Throwable) {
                // 处于 RECONNECT 状态时 disconnect() 可能抛状态异常；
                // disconnected 回调里也会调用 reconnector.reconnect(false) 取消重连
                Log.w(TAG, "disconnect() 抛出：${t.message}")
            }
        }
    }

    /** ViewModel 销毁（退出页面）时调用，发送 DISCONNECT 并释放连接。 */
    fun shutdown() {
        disconnect()
    }

    private fun handleDisconnected(c: Mqtt3AsyncClient, ctx: MqttClientDisconnectedContext) {
        val cause = unwrap(ctx.cause)
        if (manualDisconnect) {
            ctx.reconnector.reconnect(false)
            if (client === c) {
                _connection.value = ConnectionUiState(
                    status = ConnectionStatus.Disconnected,
                    detail = "已手动断开（发送 DISCONNECT 正常断开，不会触发遗嘱）",
                    server = _connection.value.server,
                )
            }
            return
        }
        if (client !== c) return

        val source = ctx.source
        if (ctx.reconnector.isReconnect) {
            val attempt = ctx.reconnector.attempts + 1
            val delaySeconds = ctx.reconnector.getDelay(TimeUnit.SECONDS)
            _connection.value = ConnectionUiState(
                status = ConnectionStatus.Reconnecting,
                detail = "连接中断，自动重连中（第 $attempt 次，等待 ${delaySeconds}s）：${describeError(cause)}",
                server = _connection.value.server,
            )
        } else {
            val reason = when (source) {
                MqttDisconnectSource.USER -> "已手动断开（正常 DISCONNECT，不会触发遗嘱）"
                MqttDisconnectSource.SERVER -> "broker 主动断开连接：${describeError(cause)}"
                MqttDisconnectSource.CLIENT -> describeError(cause)
            }
            _connection.value = ConnectionUiState(
                status = ConnectionStatus.Disconnected,
                detail = reason ?: "连接已断开",
                server = _connection.value.server,
            )
        }
    }

    /** 当前是否已连上 broker（CONNECTED）。直播页用来判断能不能开播。 */
    val isConnected: Boolean
        get() = client?.state?.isConnected == true

    fun reportLocalError(message: String) {
        _connection.value = ConnectionUiState(
            status = ConnectionStatus.Disconnected,
            detail = message,
            server = _connection.value.server,
        )
    }

    // ------------------------------------------------------------------
    // 订阅 / 取消订阅
    // ------------------------------------------------------------------

    fun subscribe(filter: String, qos: Int) {
        val f = filter.trim()
        if (f.isEmpty()) return
        val c = client
        if (c == null || !c.state.isConnected) {
            putSubscription(
                SubscriptionEntry(
                    filter = f,
                    requestedQos = qos,
                    status = SubscriptionStatus.Failed,
                    detail = "订阅失败：当前未连接 broker",
                )
            )
            return
        }
        putSubscription(
            SubscriptionEntry(
                filter = f,
                requestedQos = qos,
                status = SubscriptionStatus.Pending,
                detail = "等待 SUBACK…",
            )
        )
        subscribeInternal(c, f, qos)
    }

    private fun subscribeInternal(c: Mqtt3AsyncClient, filter: String, qos: Int) {
        try {
            // SUBSCRIBE 报文；broker 回 SUBACK，里面每个 topic filter 对应一个返回码
            val future = c.subscribeWith()
                .addSubscription()
                .topicFilter(filter)
                .qos(qosOf(qos))
                .applySubscription()
                .send()

            future.whenComplete { ack, error ->
                if (error != null) {
                    val e = unwrap(error)
                    val subAck = (e as? Mqtt3SubAckException)?.mqttMessage
                    val rc = subAck?.returnCodes?.firstOrNull()
                    if (rc != null) {
                        applySubAck(filter, qos, rc)
                    } else {
                        updateSubscription(filter) {
                            it.copy(
                                status = SubscriptionStatus.Failed,
                                detail = "订阅失败：${describeError(e)}",
                            )
                        }
                    }
                    return@whenComplete
                }
                val rc = ack?.returnCodes?.firstOrNull()
                if (rc != null) {
                    applySubAck(filter, qos, rc)
                } else {
                    updateSubscription(filter) {
                        it.copy(
                            status = SubscriptionStatus.Failed,
                            detail = "SUBACK 中没有返回码",
                        )
                    }
                }
            }
        } catch (t: Throwable) {
            updateSubscription(filter) {
                it.copy(
                    status = SubscriptionStatus.Failed,
                    detail = "订阅失败：${describeThrowable(t)}",
                )
            }
        }
    }

    private fun applySubAck(filter: String, requestedQos: Int, rc: Mqtt3SubAckReturnCode) {
        if (rc.isError) {
            updateSubscription(filter) {
                it.copy(
                    status = SubscriptionStatus.Failed,
                    grantedQos = null,
                    detail = "SUBACK: 0x%02X 失败（broker 拒绝订阅）".format(rc.code),
                )
            }
        } else {
            updateSubscription(filter) {
                it.copy(
                    status = SubscriptionStatus.Granted,
                    grantedQos = rc.code,
                    detail = "SUBACK: 授予 QoS ${rc.code}（请求 QoS $requestedQos）",
                )
            }
        }
    }

    /**
     * 按主题前缀注册入站消息处理器（直播信令使用前缀 `webrtc/`）。
     *
     * 同一个前缀重复注册会替换旧处理器；处理器在 HiveMQ 的 Netty 线程上被调用，
     * 抛出的异常会被捕获并记日志，不会断开连接。
     */
    fun addTopicHandler(prefix: String, handler: (topic: String, payload: ByteArray) -> Unit) {
        if (prefix.isEmpty()) return
        topicHandlers.removeAll { it.prefix == prefix }
        topicHandlers.add(TopicHandler(prefix, handler))
    }

    fun removeTopicHandler(prefix: String) {
        topicHandlers.removeAll { it.prefix == prefix }
    }

    fun unsubscribe(filter: String) {
        val c = client
        if (c == null || !c.state.isConnected) {
            removeSubscription(filter)
            return
        }
        updateSubscription(filter) { it.copy(removing = true) }
        try {
            c.unsubscribeWith()
                .addTopicFilter(filter)
                .send()
                .whenComplete { _, error ->
                    if (error != null) {
                        updateSubscription(filter) {
                            it.copy(
                                removing = false,
                                detail = it.detail + " · 取消订阅失败：${describeError(error)}",
                            )
                        }
                    } else {
                        removeSubscription(filter)
                    }
                }
        } catch (t: Throwable) {
            updateSubscription(filter) {
                it.copy(
                    removing = false,
                    detail = it.detail + " · 取消订阅失败：${describeThrowable(t)}",
                )
            }
        }
    }

    fun removeSubscription(filter: String) {
        synchronized(stateLock) {
            _subscriptions.value = _subscriptions.value.filterNot { it.filter == filter }
        }
    }

    private fun putSubscription(entry: SubscriptionEntry) {
        synchronized(stateLock) {
            val list = _subscriptions.value
            _subscriptions.value = if (list.any { it.filter == entry.filter }) {
                list.map { if (it.filter == entry.filter) entry else it }
            } else {
                list + entry
            }
        }
    }

    private fun updateSubscription(filter: String, transform: (SubscriptionEntry) -> SubscriptionEntry) {
        synchronized(stateLock) {
            _subscriptions.value = _subscriptions.value.map {
                if (it.filter == filter) transform(it) else it
            }
        }
    }

    // ------------------------------------------------------------------
    // 发布
    // ------------------------------------------------------------------

    fun publish(topic: String, payload: String, qos: Int, retain: Boolean) {
        val t = topic.trim()
        if (t.isEmpty()) {
            _publishResult.value = PublishUiResult(false, "发布失败：Topic 不能为空")
            return
        }
        val c = client
        if (c == null || !c.state.isConnected) {
            _publishResult.value = PublishUiResult(false, "发布失败：当前未连接 broker")
            return
        }
        _publishResult.value = null
        try {
            c.publishWith()
                .topic(t)
                .payload(payload.toByteArray(StandardCharsets.UTF_8))
                .qos(qosOf(qos))
                .retain(retain)
                .send()
                .whenComplete { _, error ->
                    if (error != null) {
                        _publishResult.value = PublishUiResult(
                            false,
                            "QoS $qos 发布失败：${describeError(error)}",
                        )
                        return@whenComplete
                    }
                    // 注意：HiveMQ 的 MQTT 3.1.1 公共 API 没有暴露 PUBLISH 的 packet identifier；
                    // QoS 1 的 Future 完成 = 已收到 PUBACK，QoS 2 完成 = 已完成 PUBREC/PUBREL/PUBCOMP 握手。
                    val ackText = when (qos) {
                        0 -> "QoS 0 已发送（不需要确认报文）"
                        1 -> "QoS 1 发布成功：收到 PUBACK 确认"
                        else -> "QoS 2 发布成功：完成 PUBREC → PUBREL → PUBCOMP 握手"
                    }
                    _publishResult.value = PublishUiResult(true, ackText)
                    addMessage(
                        TimelineMessage(
                            id = messageId.incrementAndGet(),
                            direction = MessageDirection.Outgoing,
                            topic = t,
                            payload = payload,
                            qos = qos,
                            retain = retain,
                            timestamp = System.currentTimeMillis(),
                            note = ackText,
                        )
                    )
                }
        } catch (t: Throwable) {
            _publishResult.value = PublishUiResult(false, "发布失败：${describeThrowable(t)}")
        }
    }

    /**
     * 发布原始字节（不走发布页的 PublishUiResult，也不写消息时间线）。
     *
     * 直播信令专用：payload 是 UTF-8 JSON 字节，QoS 1、retain=false。
     * 结果通过 [onResult] 回调：error 为 null 表示已收到 PUBACK。
     */
    fun publishRaw(
        topic: String,
        payload: ByteArray,
        qos: Int,
        retain: Boolean,
        onResult: (Throwable?) -> Unit = {},
    ) {
        val t = topic.trim()
        if (t.isEmpty()) {
            onResult(IllegalArgumentException("Topic 不能为空"))
            return
        }
        val c = client
        if (c == null || !c.state.isConnected) {
            onResult(IllegalStateException("未连接 broker"))
            return
        }
        try {
            c.publishWith()
                .topic(t)
                .payload(payload)
                .qos(qosOf(qos))
                .retain(retain)
                .send()
                .whenComplete { _, error -> onResult(if (error == null) null else unwrap(error) ?: error) }
        } catch (t: Throwable) {
            onResult(unwrap(t) ?: t)
        }
    }

    // ------------------------------------------------------------------
    // 收包与时间线
    // ------------------------------------------------------------------

    private fun handleIncoming(c: Mqtt3AsyncClient, publish: Mqtt3Publish) {
        if (client !== c) return
        val topic = try {
            publish.topic.toString()
        } catch (_: Throwable) {
            "(未知 topic)"
        }
        val rawPayload = try {
            publish.payloadAsBytes
        } catch (_: Throwable) {
            ByteArray(0)
        }
        // 先看有没有注册的前缀处理器（直播信令）：命中就不进时间线
        if (dispatchToTopicHandlers(topic, rawPayload)) return
        val payload = try {
            String(rawPayload, StandardCharsets.UTF_8)
        } catch (_: Throwable) {
            ""
        }
        val retain = try {
            publish.isRetain
        } catch (_: Throwable) {
            false
        }
        val qos = try {
            publish.qos.code
        } catch (_: Throwable) {
            0
        }
        addMessage(
            TimelineMessage(
                id = messageId.incrementAndGet(),
                direction = MessageDirection.Incoming,
                topic = topic,
                payload = payload,
                qos = qos,
                retain = retain,
                timestamp = System.currentTimeMillis(),
                // retain=true 的入站消息是 broker 因为订阅而投递的保留消息（MQTT 3.1.1 §3.3.1.3）
                note = if (retain) "broker 投递的保留消息（RETAIN=1）" else null,
            )
        )
    }

    /** 返回 true 表示至少有一个处理器消费了这条消息（不进消息时间线）。 */
    private fun dispatchToTopicHandlers(topic: String, payload: ByteArray): Boolean {
        var consumed = false
        for (handler in topicHandlers) {
            if (topic == handler.prefix || topic.startsWith(handler.prefix)) {
                consumed = true
                try {
                    handler.onMessage(topic, payload)
                } catch (t: Throwable) {
                    Log.w(TAG, "主题处理器异常（$topic）: ${t.javaClass.simpleName}: ${t.message}")
                }
            }
        }
        return consumed
    }

    private fun addMessage(message: TimelineMessage) {
        synchronized(stateLock) {
            _messages.value = (listOf(message) + _messages.value).take(MAX_MESSAGES)
        }
    }

    fun clearMessages() {
        synchronized(stateLock) { _messages.value = emptyList() }
    }

    // ------------------------------------------------------------------
    // 错误描述
    // ------------------------------------------------------------------

    private fun describeError(error: Throwable?): String {
        val e = unwrap(error) ?: return "未知错误"
        return when (e) {
            is Mqtt3ConnAckException -> {
                val code = e.mqttMessage.returnCode
                "CONNACK 返回码 ${code.name}（0x%02X，%s）".format(code.code, connAckHint(code))
            }
            is Mqtt3SubAckException -> {
                val rc = e.mqttMessage.returnCodes.firstOrNull()
                if (rc != null) {
                    "SUBACK 返回码 0x%02X（%s）".format(
                        rc.code,
                        if (rc.isError) "订阅被拒绝" else "授予 QoS ${rc.code}",
                    )
                } else {
                    "SUBACK 异常：${e.message ?: "无详细信息"}"
                }
            }
            is MqttClientStateException -> "客户端状态错误：${e.message ?: "无详细信息"}"
            else -> "${e.javaClass.simpleName}: ${e.message ?: "无详细信息"}"
        }
    }

    private fun describeThrowable(t: Throwable): String {
        val e = unwrap(t) ?: t
        return "${e.javaClass.simpleName}: ${e.message ?: "无详细信息"}"
    }

    private fun unwrap(error: Throwable?): Throwable? {
        var current = error
        while ((current is CompletionException || current is ExecutionException) && current.cause != null) {
            current = current.cause
        }
        return current
    }

    private fun connAckHint(code: Mqtt3ConnAckReturnCode): String = when (code) {
        Mqtt3ConnAckReturnCode.SUCCESS -> "连接成功"
        Mqtt3ConnAckReturnCode.UNSUPPORTED_PROTOCOL_VERSION -> "broker 不支持该 MQTT 协议版本"
        Mqtt3ConnAckReturnCode.IDENTIFIER_REJECTED -> "ClientId 被 broker 拒绝"
        Mqtt3ConnAckReturnCode.SERVER_UNAVAILABLE -> "服务不可用（检查 Host/Port 与网络）"
        Mqtt3ConnAckReturnCode.BAD_USER_NAME_OR_PASSWORD -> "用户名或密码错误"
        Mqtt3ConnAckReturnCode.NOT_AUTHORIZED -> "未授权"
    }

    private fun qosOf(qos: Int): MqttQos =
        MqttQos.fromCode(qos.coerceIn(0, 2)) ?: MqttQos.AT_MOST_ONCE

    private class TopicHandler(
        val prefix: String,
        val onMessage: (topic: String, payload: ByteArray) -> Unit,
    )

    private companion object {
        const val TAG = "MqttManager"
        const val MAX_MESSAGES = 500
    }
}
