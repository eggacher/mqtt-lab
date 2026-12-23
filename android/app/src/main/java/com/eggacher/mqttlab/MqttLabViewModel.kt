package com.eggacher.mqttlab

import android.app.Application
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import kotlinx.coroutines.flow.StateFlow

/**
 * 单 Activity 的 ViewModel：
 * - 持有 MqttManager（配置变化 / 旋转屏幕时连接不会断）
 * - 持有连接页表单与订阅/发布草稿，并同步到 SharedPreferences
 */
class MqttLabViewModel(app: Application) : AndroidViewModel(app) {

    private val prefs = PrefsStore(app)
    val manager = MqttManager()

    val connection: StateFlow<ConnectionUiState> = manager.connection
    val subscriptions: StateFlow<List<SubscriptionEntry>> = manager.subscriptions
    val messages: StateFlow<List<TimelineMessage>> = manager.messages
    val publishResult: StateFlow<PublishUiResult?> = manager.publishResult

    var form by mutableStateOf(prefs.loadConnectionForm())
        private set

    var subscribeFilter by mutableStateOf(
        prefs.loadSubscribeFilter(if (form.demoMode) DEMO_SUB_FILTER else "")
    )
        private set

    var subscribeQos by mutableIntStateOf(prefs.loadSubscribeQos(1))
        private set

    var publishTopic by mutableStateOf(
        prefs.loadPublishTopic(if (form.demoMode) DEMO_PUB_TOPIC else "")
    )
        private set

    var publishPayload by mutableStateOf(
        prefs.loadPublishPayload(if (form.demoMode) DEMO_PUB_PAYLOAD else "")
    )
        private set

    var publishQos by mutableIntStateOf(prefs.loadPublishQos(1))
        private set

    var publishRetain by mutableStateOf(prefs.loadPublishRetain(false))
        private set

    fun updateForm(transform: (ConnectionForm) -> ConnectionForm) {
        val old = form
        val updated = transform(old)
        form = updated
        prefs.saveConnectionForm(updated)
        if (updated.demoMode && !old.demoMode) {
            // 演示模式：一键填好订阅 lab/# 与发布 lab/from-phone，减少真机自动化时的手工输入
            updateSubscribeFilter(DEMO_SUB_FILTER)
            updateSubscribeQos(1)
            updatePublishTopic(DEMO_PUB_TOPIC)
            updatePublishPayload(DEMO_PUB_PAYLOAD)
            updatePublishQos(1)
        }
    }

    fun updateSubscribeFilter(value: String) {
        subscribeFilter = value
        prefs.saveSubscribeFilter(value)
    }

    fun updateSubscribeQos(value: Int) {
        subscribeQos = value
        prefs.saveSubscribeQos(value)
    }

    fun updatePublishTopic(value: String) {
        publishTopic = value
        prefs.savePublishTopic(value)
    }

    fun updatePublishPayload(value: String) {
        publishPayload = value
        prefs.savePublishPayload(value)
    }

    fun updatePublishQos(value: Int) {
        publishQos = value
        prefs.savePublishQos(value)
    }

    fun updatePublishRetain(value: Boolean) {
        publishRetain = value
        prefs.savePublishRetain(value)
    }

    fun connect() {
        val f = form
        prefs.saveConnectionForm(f)
        val autoSubscribe = if (f.demoMode) {
            subscribeFilter.trim().ifEmpty { DEMO_SUB_FILTER } to subscribeQos
        } else {
            null
        }
        manager.connect(f, autoSubscribe)
    }

    fun disconnect() = manager.disconnect()

    fun subscribe() = manager.subscribe(subscribeFilter, subscribeQos)

    fun unsubscribe(filter: String) = manager.unsubscribe(filter)

    fun removeSubscription(filter: String) = manager.removeSubscription(filter)

    fun publish() = manager.publish(publishTopic, publishPayload, publishQos, publishRetain)

    fun clearMessages() = manager.clearMessages()

    override fun onCleared() {
        manager.shutdown()
        super.onCleared()
    }

    companion object {
        const val DEMO_SUB_FILTER = "lab/#"
        const val DEMO_PUB_TOPIC = "lab/from-phone"
        const val DEMO_PUB_PAYLOAD = "hello from MqttLab"
    }
}
