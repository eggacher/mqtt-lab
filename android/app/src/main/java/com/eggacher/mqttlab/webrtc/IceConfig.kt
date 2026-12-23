package com.eggacher.mqttlab.webrtc

import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import org.webrtc.PeerConnection

/**
 * 一条 ICE 服务器配置，形状与 WebRTC `RTCIceServer` 一致：
 * `{"urls": "stun:host:3478"}` 或 `{"urls": ["turn:...:3478?transport=udp", ...], "username": "u", "credential": "p"}`。
 *
 * 约定：`credential`（JSON）对应 libwebrtc 的 `password`。
 */
data class IceServerEntry(
    val urls: List<String>,
    val username: String? = null,
    val credential: String? = null,
) {
    fun describe(): String = buildString {
        append(urls.joinToString(" | "))
        if (!username.isNullOrEmpty()) append("（user=$username）")
    }
}

/**
 * App「P2P 直播」Tab 的 ICE 配置：STUN 列表 + TURN（多 URL + 凭据）+ 是否使用观看端下发的 ICE 服务器。
 *
 * 默认 `IceConfig()` 是「不用 STUN/TURN，只用 host candidate」，也就是旧「直播」Tab 的行为。
 */
data class IceConfig(
    val stunUrls: List<String> = emptyList(),
    val turnUrls: List<String> = emptyList(),
    val turnUsername: String = "",
    val turnCredential: String = "",
    /** 协议补充：offer 带 `iceServers` 且此开关为开 → 本次会话的 PC 用观看端下发的配置。 */
    val useViewerProvided: Boolean = false,
) {
    val isEmpty: Boolean get() = stunUrls.isEmpty() && turnUrls.isEmpty()

    /** 把 App 里配的 STUN/TURN 转成与 offer.iceServers 相同形状的列表。 */
    fun toEntries(): List<IceServerEntry> {
        val list = mutableListOf<IceServerEntry>()
        for (url in stunUrls) list.add(IceServerEntry(urls = listOf(url)))
        if (turnUrls.isNotEmpty()) {
            list.add(
                IceServerEntry(
                    urls = turnUrls,
                    username = turnUsername.ifEmpty { null },
                    credential = turnCredential.ifEmpty { null },
                )
            )
        }
        return list
    }

    fun toWebrtcIceServers(): List<PeerConnection.IceServer> = IceServers.toWebrtcIceServers(toEntries())
}

object IceServers {

    const val TAG = "IceServers"

    /** 默认的公共 STUN（国内可达；`stun:stun.l.google.com:19302` 作备选，国内可能不通）。 */
    val DEFAULT_STUN_URLS = listOf(
        "stun:stun.miwifi.com:3478",
        "stun:stun.chat.bilibili.com:3478",
    )

    val FALLBACK_STUN_URL = "stun:stun.l.google.com:19302"

    /** 校验并规范化一条 ICE 服务器 URL；不属于 stun/stuns/turn/turns 时返回 null。 */
    fun normalizeUrl(raw: String): String? {
        val url = raw.trim()
        if (url.isEmpty()) return null
        val lower = url.lowercase()
        return when {
            lower.startsWith("stun:") || lower.startsWith("stuns:") -> url
            lower.startsWith("turn:") || lower.startsWith("turns:") -> url
            else -> {
                Log.w(TAG, "忽略不支持的 ICE 服务器 URL：$url")
                null
            }
        }
    }

    /** 把多行文本切成去重后的 URL 列表，只保留 [stun]/[turn] 允许的协议前缀。 */
    fun parseUrlLines(text: String, allowTurn: Boolean): List<String> {
        val out = LinkedHashSet<String>()
        for (line in text.split('\n', '\r', ',', ';')) {
            val url = normalizeUrl(line) ?: continue
            val lower = url.lowercase()
            if (allowTurn) {
                if (lower.startsWith("turn:") || lower.startsWith("turns:")) out.add(url)
            } else {
                if (lower.startsWith("stun:") || lower.startsWith("stuns:")) out.add(url)
            }
        }
        return out.toList()
    }

    /** 解析 JSON 数组 `iceServers`（offer 的可选字段）；字段缺失/非法时返回 null。 */
    fun parseFromJson(array: JSONArray?): List<IceServerEntry>? {
        if (array == null) return null
        val out = mutableListOf<IceServerEntry>()
        for (i in 0 until array.length()) {
            val obj = array.optJSONObject(i) ?: continue
            val urls = mutableListOf<String>()
            val rawUrls = obj.opt("urls")
            if (rawUrls is JSONArray) {
                for (j in 0 until rawUrls.length()) {
                    normalizeUrl(rawUrls.optString(j))?.let { urls.add(it) }
                }
            } else if (rawUrls is String) {
                normalizeUrl(rawUrls)?.let { urls.add(it) }
            }
            if (urls.isEmpty()) continue
            val username = obj.optString("username", "").ifEmpty { null }
            val credential = obj.optString("credential", "").ifEmpty { null }
            out.add(IceServerEntry(urls = urls, username = username, credential = credential))
        }
        return if (array.length() == 0 || out.isNotEmpty()) out else null
    }

    fun toWebrtcIceServers(entries: List<IceServerEntry>): List<PeerConnection.IceServer> {
        val out = mutableListOf<PeerConnection.IceServer>()
        for (entry in entries) {
            val urls = entry.urls.filter { normalizeUrl(it) != null }
            if (urls.isEmpty()) continue
            try {
                val builder = PeerConnection.IceServer.builder(urls)
                if (!entry.username.isNullOrEmpty()) builder.setUsername(entry.username)
                if (!entry.credential.isNullOrEmpty()) builder.setPassword(entry.credential)
                out.add(builder.createIceServer())
            } catch (t: Throwable) {
                Log.w(TAG, "创建 IceServer 失败（${entry.urls}）：${t.message}")
            }
        }
        return out
    }

    /** 面板里显示的一句话摘要，例如 `2 个 STUN + 1 个 TURN`。 */
    fun summarize(entries: List<IceServerEntry>): String {
        var stun = 0
        var turn = 0
        for (e in entries) {
            for (u in e.urls) {
                val lower = u.lowercase()
                if (lower.startsWith("turn:") || lower.startsWith("turns:")) turn++ else stun++
            }
        }
        return buildString {
            if (stun > 0) append("$stun 个 STUN")
            if (turn > 0) {
                if (isNotEmpty()) append(" + ")
                append("$turn 个 TURN")
            }
            if (isEmpty()) append("无 STUN/TURN")
        }
    }
}
