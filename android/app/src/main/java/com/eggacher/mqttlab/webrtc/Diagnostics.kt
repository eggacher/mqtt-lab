package com.eggacher.mqttlab.webrtc

import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * 候选 / 候选对诊断模型（P2P 直播 Tab 的诊断面板用）。
 *
 * 本地候选来自 `PeerConnection.Observer.onIceCandidate`（解析 `IceCandidate.sdp`），
 * 远端候选来自信令 `candidate` 消息；选中候选对 / RTT / 字节数来自 `pc.getStats()`。
 */
data class CandidateInfo(
    /** host / srflx / prflx / relay */
    val type: String,
    val address: String,
    val port: Int,
    /** udp / tcp */
    val protocol: String,
    val foundation: String = "",
    val priority: Long = 0,
    /** srflx / relay 的对端（raddr / rport） */
    val raddr: String? = null,
    val rport: Int? = null,
    val mid: String? = null,
    val direction: String = "local",
    val raw: String = "",
) {
    /** 面板里的一行：`host 192.168.2.15:48529 udp`（srflx/relay 再带上 raddr:rport） */
    val label: String
        get() = buildString {
            append(type)
            append(' ')
            append(address)
            append(':')
            append(port)
            append(' ')
            append(protocol)
            if (!raddr.isNullOrEmpty()) {
                append(" ← raddr ")
                append(raddr)
                if (rport != null) {
                    append(':')
                    append(rport)
                }
            }
        }
}

/** ICE 状态变化时间线的一条记录（带毫秒时间戳）。 */
data class IceTimelineEntry(
    val atMs: Long,
    val clock: String,
    val event: String,
    val detail: String = "",
) {
    val line: String
        get() = if (detail.isEmpty()) "$clock  $event" else "$clock  $event（$detail）"
}

/** getStats 里选中的候选对（nominated / selected 为真）。 */
data class CandidatePairInfo(
    val localType: String,
    val remoteType: String,
    val localText: String,
    val remoteText: String,
    val rttMs: Double?,
    val bytesSent: Long,
    val bytesReceived: Long,
    val state: String,
    val nominated: Boolean,
    val selected: Boolean,
) {
    /** 结论：两边都是 host → 局域网直连；含 srflx/prflx 且无 relay → 打洞直连；任一方 relay → TURN 中继 */
    val conclusion: String
        get() {
            val lt = localType.lowercase(Locale.US)
            val rt = remoteType.lowercase(Locale.US)
            if (lt.isEmpty() || rt.isEmpty()) return "尚未连接"
            return when {
                lt == "relay" || rt == "relay" -> "TURN 中继"
                lt == "host" && rt == "host" -> "局域网直连"
                lt in setOf("srflx", "prflx") || rt in setOf("srflx", "prflx") -> "打洞直连"
                else -> "尚未连接"
            }
        }
}

/** 「P2P 直播」Tab 的诊断面板状态。 */
data class P2pDiagnostics(
    /** 本次会话用的 ICE 服务器来源（App 配置 / 观看端下发 / 未使用）。 */
    val iceSource: String = "—",
    val localCandidates: List<CandidateInfo> = emptyList(),
    val remoteCandidates: List<CandidateInfo> = emptyList(),
    val selectedPair: CandidatePairInfo? = null,
    val timeline: List<IceTimelineEntry> = emptyList(),
    /** 最近一次 getStats 刷新时间（毫秒）。 */
    val statsAtMs: Long? = null,
) {
    val conclusion: String get() = selectedPair?.conclusion ?: "尚未连接"
}

/** 候选项字符串（`candidate:...`，即 `IceCandidate.sdp` / 信令里的 `candidate`）解析。 */
object IceCandidateParser {

    private val CLOCK_FORMAT = SimpleDateFormat("HH:mm:ss.SSS", Locale.US)

    fun clock(atMs: Long): String = CLOCK_FORMAT.format(Date(atMs))

    /**
     * 解析 ICE 候选属性串：
     * `candidate:<foundation> <component> <protocol> <priority> <address> <port> typ <type> [raddr <a> rport <p>] ...`
     */
    fun parse(sdp: String?, mid: String? = null, direction: String = "local"): CandidateInfo? {
        val text = sdp?.trim().orEmpty()
        if (text.isEmpty()) return null
        val body = if (text.startsWith("candidate:")) text.removePrefix("candidate:") else text
        val tokens = body.split(' ').filter { it.isNotEmpty() }
        if (tokens.size < 7) return null
        val foundation = tokens[0]
        // tokens[1] = component id
        val protocol = tokens[2].lowercase(Locale.US)
        val priority = tokens[3].toLongOrNull() ?: 0L
        val address = tokens[4]
        val port = tokens[5].toIntOrNull() ?: return null
        var type = ""
        var raddr: String? = null
        var rport: Int? = null
        var i = 6
        while (i < tokens.size - 1) {
            when (tokens[i]) {
                "typ" -> {
                    type = tokens[i + 1].lowercase(Locale.US)
                    i += 2
                    continue
                }
                "raddr" -> {
                    raddr = tokens[i + 1]
                    i += 2
                    continue
                }
                "rport" -> {
                    rport = tokens[i + 1].toIntOrNull()
                    i += 2
                    continue
                }
            }
            i++
        }
        if (type.isEmpty()) return null
        return CandidateInfo(
            type = type,
            address = address,
            port = port,
            protocol = protocol,
            foundation = foundation,
            priority = priority,
            raddr = raddr,
            rport = rport,
            mid = mid,
            direction = direction,
            raw = text,
        )
    }
}
