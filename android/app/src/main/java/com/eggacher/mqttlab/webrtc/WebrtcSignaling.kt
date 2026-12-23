package com.eggacher.mqttlab.webrtc

import android.util.Log
import org.json.JSONObject
import java.util.UUID

/**
 * WebRTC 信令协议（与网页观看端 / cmd/webrtcprobe 共用的合同，字段名逐字一致）。
 *
 * 主题：
 * - `webrtc/{camId}/cmd`   观看端 → 摄像头端（摄像头端订阅，QoS 1）
 * - `webrtc/{camId}/event` 摄像头端 → 观看端（观看端订阅，QoS 1）
 * 全部 retain=false，payload 是 UTF-8 JSON，每条都带 `v`、`type`、`from`。
 *
 * 消息：
 * ```
 * {"v":1,"type":"offer","from":"<viewerId>","sdp":"<SDP 原文>","iceServers":[...]}
 * {"v":1,"type":"answer","from":"<camId>","to":"<viewerId>","sdp":"<SDP 原文>"}
 * {"v":1,"type":"candidate","from":"<viewerId|camId>","to":"<camId|viewerId>","candidate":"<cand>","sdpMid":"<mid|null>","sdpMLineIndex":0}
 * {"v":1,"type":"bye","from":"<谁发的>","to":"<谁收的>","reason":"<可选>"}
 * {"v":1,"type":"state","from":"<camId>","to":"<viewerId>","value":"connecting|connected|closed|error","detail":"<可选>"}
 * ```
 */
object WebrtcSignaling {

    const val TAG = "WebrtcSignaling"
    const val VERSION = 1
    const val DEFAULT_CAM_ID = "phone"

    private val CAM_ID_REGEX = Regex("[a-z0-9-]{1,32}")

    fun isValidCamId(camId: String): Boolean = CAM_ID_REGEX.matches(camId)

    fun cmdTopic(camId: String): String = "webrtc/$camId/cmd"

    fun eventTopic(camId: String): String = "webrtc/$camId/event"

    /** 观看端 viewerId：8 位随机十六进制（摄像头端只透传，不生成）。 */
    fun randomViewerId(): String =
        UUID.randomUUID().toString().replace("-", "").take(8)

    // ------------------------------------------------------------------
    // 数据结构
    // ------------------------------------------------------------------

    sealed interface Message {
        val from: String
    }

    data class Offer(
        override val from: String,
        val sdp: String,
        /** 可选字段：观看端/业务服务器下发的 ICE 服务器（形状同 RTCConfiguration.iceServers）。 */
        val iceServers: List<IceServerEntry>? = null,
    ) : Message

    data class Answer(override val from: String, val to: String?, val sdp: String) : Message

    data class Candidate(
        override val from: String,
        val to: String?,
        val candidate: String,
        val sdpMid: String?,
        val sdpMLineIndex: Int,
    ) : Message

    data class Bye(override val from: String, val to: String?, val reason: String?) : Message

    data class State(
        override val from: String,
        val to: String?,
        val value: String,
        val detail: String?,
    ) : Message

    // ------------------------------------------------------------------
    // 解码（摄像头端只消费观看端发来的 offer / candidate / bye）
    // ------------------------------------------------------------------

    /** 解析入站信令；JSON 非法、字段缺失或 `v` 不是 1 时返回 null。 */
    fun parse(payload: String): Message? {
        val obj = try {
            JSONObject(payload)
        } catch (t: Throwable) {
            Log.w(TAG, "信令不是合法 JSON：${t.message}")
            return null
        }
        val v = obj.optInt("v", -1)
        if (v != VERSION) {
            Log.w(TAG, "信令版本不支持：v=$v")
            return null
        }
        val type = obj.optString("type", "")
        val from = obj.optString("from", "")
        if (from.isEmpty()) {
            Log.w(TAG, "信令缺少 from：type=$type")
            return null
        }
        val to = optNullableString(obj, "to")
        return when (type) {
            "offer" -> {
                val sdp = obj.optString("sdp", "")
                if (sdp.isEmpty()) {
                    Log.w(TAG, "offer 缺少 sdp")
                    null
                } else {
                    // 可选的 iceServers（协议补充，向后兼容：老观看端不发就不带）
                    val iceServers = IceServers.parseFromJson(obj.optJSONArray("iceServers"))
                    if (iceServers != null) {
                        Log.i(TAG, "offer 带观看端下发的 iceServers：${IceServers.summarize(iceServers)}")
                    }
                    Offer(from = from, sdp = sdp, iceServers = iceServers)
                }
            }
            "answer" -> Answer(from = from, to = to, sdp = obj.optString("sdp", ""))
            "candidate" -> Candidate(
                from = from,
                to = to,
                candidate = obj.optString("candidate", ""),
                // 协议允许 sdpMid 为 null
                sdpMid = optNullableString(obj, "sdpMid"),
                sdpMLineIndex = obj.optInt("sdpMLineIndex", 0),
            )
            "bye" -> Bye(from = from, to = to, reason = optNullableString(obj, "reason"))
            "state" -> State(
                from = from,
                to = to,
                value = obj.optString("value", ""),
                detail = optNullableString(obj, "detail"),
            )
            else -> {
                Log.w(TAG, "未知信令类型：$type")
                null
            }
        }
    }

    // ------------------------------------------------------------------
    // 编码（摄像头端发往 webrtc/{camId}/event）
    // ------------------------------------------------------------------

    fun encodeAnswer(camId: String, viewerId: String, sdp: String): String =
        JSONObject()
            .put("v", VERSION)
            .put("type", "answer")
            .put("from", camId)
            .put("to", viewerId)
            .put("sdp", sdp)
            .toString()

    fun encodeCandidate(
        camId: String,
        viewerId: String,
        candidate: String,
        sdpMid: String?,
        sdpMLineIndex: Int,
    ): String {
        val obj = JSONObject()
            .put("v", VERSION)
            .put("type", "candidate")
            .put("from", camId)
            .put("to", viewerId)
            .put("candidate", candidate)
            .put("sdpMLineIndex", sdpMLineIndex)
        // sdpMid 允许为 null，明确写成 JSON null 而不是空字符串
        obj.put("sdpMid", sdpMid ?: JSONObject.NULL)
        return obj.toString()
    }

    fun encodeBye(from: String, to: String, reason: String?): String {
        val obj = JSONObject()
            .put("v", VERSION)
            .put("type", "bye")
            .put("from", from)
            .put("to", to)
        if (!reason.isNullOrEmpty()) obj.put("reason", reason)
        return obj.toString()
    }

    fun encodeState(camId: String, viewerId: String, value: String, detail: String?): String {
        val obj = JSONObject()
            .put("v", VERSION)
            .put("type", "state")
            .put("from", camId)
            .put("to", viewerId)
            .put("value", value)
        if (!detail.isNullOrEmpty()) obj.put("detail", detail)
        return obj.toString()
    }

    private fun optNullableString(obj: JSONObject, key: String): String? {
        if (!obj.has(key) || obj.isNull(key)) return null
        return obj.optString(key, "")
    }
}
