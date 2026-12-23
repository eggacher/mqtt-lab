package com.eggacher.mqttlab

import android.app.Application
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import com.eggacher.mqttlab.webrtc.IceConfig
import com.eggacher.mqttlab.webrtc.IceServers
import com.eggacher.mqttlab.webrtc.WebrtcController
import com.eggacher.mqttlab.webrtc.WebrtcSignaling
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

    // ------------------------------------------------------------------
    // 直播页（WebRTC 摄像头端）
    // ------------------------------------------------------------------

    /** 直播页的 camId（默认 phone），会记住上次输入。 */
    var liveCamId by mutableStateOf(
        prefs.loadLiveCamId(WebrtcSignaling.DEFAULT_CAM_ID)
            .takeIf { WebrtcSignaling.isValidCamId(it) } ?: WebrtcSignaling.DEFAULT_CAM_ID
    )
        private set

    private val webrtcLazy = lazy {
        // 只在直播页首次使用时创建；PeerConnectionFactory 在真正开播时才初始化
        WebrtcController(getApplication<Application>().applicationContext, manager)
    }

    val webrtc: WebrtcController by webrtcLazy

    fun updateLiveCamId(value: String) {
        liveCamId = value
        prefs.saveLiveCamId(value)
    }

    /**
     * 打开旧「直播」Tab 的开播开关：先关掉另一个 Tab（同一时间只允许一个 Tab 在播），
     * 旧 Tab 保持原行为（不用 STUN/TURN，只用 host candidate）。
     */
    fun startLive(camId: String): Boolean {
        if (p2pStreaming()) webrtcP2p.stop()
        return webrtc.start(camId, IceConfig())
    }

    private fun p2pStreaming(): Boolean =
        webrtcP2pLazy.isInitialized() && webrtcP2p.state.value.streaming

    private fun liveStreaming(): Boolean =
        webrtcLazy.isInitialized() && webrtc.state.value.streaming

    // ------------------------------------------------------------------
    // 「P2P 直播」Tab（远程打洞：STUN/TURN 配置 + 候选对诊断）
    // ------------------------------------------------------------------

    var p2pCamId by mutableStateOf(
        prefs.loadP2pCamId(P2P_DEFAULT_CAM_ID)
            .takeIf { WebrtcSignaling.isValidCamId(it) } ?: P2P_DEFAULT_CAM_ID
    )
        private set

    var p2pStunText by mutableStateOf(prefs.loadP2pStunUrls(DEFAULT_P2P_STUN_TEXT))
        private set

    var p2pTurnUrlsText by mutableStateOf(prefs.loadP2pTurnUrls(""))
        private set

    var p2pTurnUsername by mutableStateOf(prefs.loadP2pTurnUsername(""))
        private set

    var p2pTurnCredential by mutableStateOf(prefs.loadP2pTurnCredential(""))
        private set

    var p2pUseViewerIce by mutableStateOf(prefs.loadP2pUseViewerIce(true))
        private set

    private val webrtcP2pLazy = lazy {
        WebrtcController(getApplication<Application>().applicationContext, manager)
    }

    val webrtcP2p: WebrtcController by webrtcP2pLazy

    fun updateP2pCamId(value: String) {
        p2pCamId = value
        prefs.saveP2pCamId(value)
    }

    fun updateP2pStunText(value: String) {
        p2pStunText = value
        prefs.saveP2pStunUrls(value)
    }

    fun updateP2pTurnUrlsText(value: String) {
        p2pTurnUrlsText = value
        prefs.saveP2pTurnUrls(value)
    }

    fun updateP2pTurnUsername(value: String) {
        p2pTurnUsername = value
        prefs.saveP2pTurnUsername(value)
    }

    fun updateP2pTurnCredential(value: String) {
        p2pTurnCredential = value
        prefs.saveP2pTurnCredential(value)
    }

    fun updateP2pUseViewerIce(value: Boolean) {
        p2pUseViewerIce = value
        prefs.saveP2pUseViewerIce(value)
    }

    /** 把界面上的多行 STUN / TURN 配置拼成 [IceConfig]（只保留 stun:/stuns: 与 turn:/turns: URL）。 */
    fun buildP2pIceConfig(): IceConfig = IceConfig(
        stunUrls = IceServers.parseUrlLines(p2pStunText, allowTurn = false),
        turnUrls = IceServers.parseUrlLines(p2pTurnUrlsText, allowTurn = true),
        turnUsername = p2pTurnUsername.trim(),
        turnCredential = p2pTurnCredential.trim(),
        useViewerProvided = p2pUseViewerIce,
    )

    /** 打开「P2P 直播」Tab 的开播开关：先关掉旧「直播」Tab，再用当前 STUN/TURN 配置建 PC。 */
    fun startP2P(): Boolean {
        if (liveStreaming()) webrtc.stop()
        return webrtcP2p.start(p2pCamId, buildP2pIceConfig())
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
        // App 退出：先释放直播页的 WebRTC（PeerConnectionFactory + 共享 EglBase），再断开 MQTT
        if (webrtcLazy.isInitialized()) {
            webrtc.release()
        }
        if (webrtcP2pLazy.isInitialized()) {
            webrtcP2p.release()
        }
        manager.shutdown()
        super.onCleared()
    }

    companion object {
        const val DEMO_SUB_FILTER = "lab/#"
        const val DEMO_PUB_TOPIC = "lab/from-phone"
        const val DEMO_PUB_PAYLOAD = "hello from MqttLab"

        /** 新 Tab 的默认 camId：与旧「直播」Tab（phone）错开，两个订阅不会抢。 */
        const val P2P_DEFAULT_CAM_ID = "phone-p2p"

        /** 默认公共 STUN（国内可达；`stun:stun.l.google.com:19302` 作备选）。 */
        val DEFAULT_P2P_STUN_TEXT: String = IceServers.DEFAULT_STUN_URLS.joinToString("\n")
    }
}
