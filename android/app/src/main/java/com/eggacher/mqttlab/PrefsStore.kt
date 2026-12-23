package com.eggacher.mqttlab

import android.content.Context

/**
 * 用 SharedPreferences 记住上次输入：
 * - 连接参数（Host/Port/ClientId/账号/Clean Session/Keep Alive/自动重连/遗嘱）
 * - 订阅页与发布页的草稿（Topic、Payload、QoS、Retain）
 */
class PrefsStore(context: Context) {

    private val prefs = context.getSharedPreferences("mqtt_lab_prefs", Context.MODE_PRIVATE)

    fun loadConnectionForm(): ConnectionForm {
        val defaults = ConnectionForm()
        return ConnectionForm(
            host = prefs.getString(KEY_HOST, defaults.host) ?: defaults.host,
            port = prefs.getString(KEY_PORT, defaults.port) ?: defaults.port,
            clientId = prefs.getString(KEY_CLIENT_ID, null)?.takeIf { it.isNotBlank() }
                ?: defaults.clientId,
            username = prefs.getString(KEY_USERNAME, defaults.username) ?: defaults.username,
            password = prefs.getString(KEY_PASSWORD, defaults.password) ?: defaults.password,
            cleanSession = prefs.getBoolean(KEY_CLEAN_SESSION, defaults.cleanSession),
            keepAlive = prefs.getString(KEY_KEEP_ALIVE, defaults.keepAlive) ?: defaults.keepAlive,
            autoReconnect = prefs.getBoolean(KEY_AUTO_RECONNECT, defaults.autoReconnect),
            willEnabled = prefs.getBoolean(KEY_WILL_ENABLED, defaults.willEnabled),
            willTopic = prefs.getString(KEY_WILL_TOPIC, defaults.willTopic) ?: defaults.willTopic,
            willPayload = prefs.getString(KEY_WILL_PAYLOAD, defaults.willPayload) ?: defaults.willPayload,
            willQos = prefs.getInt(KEY_WILL_QOS, defaults.willQos),
            willRetain = prefs.getBoolean(KEY_WILL_RETAIN, defaults.willRetain),
            demoMode = prefs.getBoolean(KEY_DEMO_MODE, defaults.demoMode),
        )
    }

    fun saveConnectionForm(form: ConnectionForm) {
        prefs.edit()
            .putString(KEY_HOST, form.host)
            .putString(KEY_PORT, form.port)
            .putString(KEY_CLIENT_ID, form.clientId)
            .putString(KEY_USERNAME, form.username)
            .putString(KEY_PASSWORD, form.password)
            .putBoolean(KEY_CLEAN_SESSION, form.cleanSession)
            .putString(KEY_KEEP_ALIVE, form.keepAlive)
            .putBoolean(KEY_AUTO_RECONNECT, form.autoReconnect)
            .putBoolean(KEY_WILL_ENABLED, form.willEnabled)
            .putString(KEY_WILL_TOPIC, form.willTopic)
            .putString(KEY_WILL_PAYLOAD, form.willPayload)
            .putInt(KEY_WILL_QOS, form.willQos)
            .putBoolean(KEY_WILL_RETAIN, form.willRetain)
            .putBoolean(KEY_DEMO_MODE, form.demoMode)
            .apply()
    }

    fun loadSubscribeFilter(default: String): String =
        prefs.getString(KEY_SUB_FILTER, default) ?: default

    fun saveSubscribeFilter(value: String) = prefs.edit().putString(KEY_SUB_FILTER, value).apply()

    fun loadSubscribeQos(default: Int): Int = prefs.getInt(KEY_SUB_QOS, default)

    fun saveSubscribeQos(value: Int) = prefs.edit().putInt(KEY_SUB_QOS, value).apply()

    fun loadPublishTopic(default: String): String =
        prefs.getString(KEY_PUB_TOPIC, default) ?: default

    fun savePublishTopic(value: String) = prefs.edit().putString(KEY_PUB_TOPIC, value).apply()

    fun loadPublishPayload(default: String): String =
        prefs.getString(KEY_PUB_PAYLOAD, default) ?: default

    fun savePublishPayload(value: String) = prefs.edit().putString(KEY_PUB_PAYLOAD, value).apply()

    fun loadPublishQos(default: Int): Int = prefs.getInt(KEY_PUB_QOS, default)

    fun savePublishQos(value: Int) = prefs.edit().putInt(KEY_PUB_QOS, value).apply()

    fun loadPublishRetain(default: Boolean): Boolean =
        prefs.getBoolean(KEY_PUB_RETAIN, default)

    fun savePublishRetain(value: Boolean) = prefs.edit().putBoolean(KEY_PUB_RETAIN, value).apply()

    fun loadLiveCamId(default: String): String =
        prefs.getString(KEY_LIVE_CAM_ID, default) ?: default

    fun saveLiveCamId(value: String) = prefs.edit().putString(KEY_LIVE_CAM_ID, value).apply()

    // ---- 「P2P 直播」Tab：camId + ICE 服务器配置 ----

    fun loadP2pCamId(default: String): String =
        prefs.getString(KEY_P2P_CAM_ID, default) ?: default

    fun saveP2pCamId(value: String) = prefs.edit().putString(KEY_P2P_CAM_ID, value).apply()

    fun loadP2pStunUrls(default: String): String =
        prefs.getString(KEY_P2P_STUN_URLS, default) ?: default

    fun saveP2pStunUrls(value: String) = prefs.edit().putString(KEY_P2P_STUN_URLS, value).apply()

    fun loadP2pTurnUrls(default: String): String =
        prefs.getString(KEY_P2P_TURN_URLS, default) ?: default

    fun saveP2pTurnUrls(value: String) = prefs.edit().putString(KEY_P2P_TURN_URLS, value).apply()

    fun loadP2pTurnUsername(default: String): String =
        prefs.getString(KEY_P2P_TURN_USERNAME, default) ?: default

    fun saveP2pTurnUsername(value: String) = prefs.edit().putString(KEY_P2P_TURN_USERNAME, value).apply()

    fun loadP2pTurnCredential(default: String): String =
        prefs.getString(KEY_P2P_TURN_CREDENTIAL, default) ?: default

    fun saveP2pTurnCredential(value: String) =
        prefs.edit().putString(KEY_P2P_TURN_CREDENTIAL, value).apply()

    fun loadP2pUseViewerIce(default: Boolean): Boolean =
        prefs.getBoolean(KEY_P2P_USE_VIEWER_ICE, default)

    fun saveP2pUseViewerIce(value: Boolean) =
        prefs.edit().putBoolean(KEY_P2P_USE_VIEWER_ICE, value).apply()

    private companion object {
        const val KEY_HOST = "host"
        const val KEY_PORT = "port"
        const val KEY_CLIENT_ID = "client_id"
        const val KEY_USERNAME = "username"
        const val KEY_PASSWORD = "password"
        const val KEY_CLEAN_SESSION = "clean_session"
        const val KEY_KEEP_ALIVE = "keep_alive"
        const val KEY_AUTO_RECONNECT = "auto_reconnect"
        const val KEY_WILL_ENABLED = "will_enabled"
        const val KEY_WILL_TOPIC = "will_topic"
        const val KEY_WILL_PAYLOAD = "will_payload"
        const val KEY_WILL_QOS = "will_qos"
        const val KEY_WILL_RETAIN = "will_retain"
        const val KEY_DEMO_MODE = "demo_mode"
        const val KEY_SUB_FILTER = "subscribe_filter"
        const val KEY_SUB_QOS = "subscribe_qos"
        const val KEY_PUB_TOPIC = "publish_topic"
        const val KEY_PUB_PAYLOAD = "publish_payload"
        const val KEY_PUB_QOS = "publish_qos"
        const val KEY_PUB_RETAIN = "publish_retain"
        const val KEY_LIVE_CAM_ID = "live_cam_id"
        const val KEY_P2P_CAM_ID = "p2p_cam_id"
        const val KEY_P2P_STUN_URLS = "p2p_stun_urls"
        const val KEY_P2P_TURN_URLS = "p2p_turn_urls"
        const val KEY_P2P_TURN_USERNAME = "p2p_turn_username"
        const val KEY_P2P_TURN_CREDENTIAL = "p2p_turn_credential"
        const val KEY_P2P_USE_VIEWER_ICE = "p2p_use_viewer_ice"
    }
}
