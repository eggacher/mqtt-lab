package com.eggacher.mqttlab.ui

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.eggacher.mqttlab.ConnectionStatus
import com.eggacher.mqttlab.ConnectionUiState
import com.eggacher.mqttlab.LiveUiState
import com.eggacher.mqttlab.MqttLabViewModel
import com.eggacher.mqttlab.webrtc.IceCandidateParser
import com.eggacher.mqttlab.webrtc.IceServers
import com.eggacher.mqttlab.webrtc.WebrtcSignaling

/**
 * 第 6 个 Tab：「P2P 直播」——带 STUN/TURN 配置与候选对诊断的 WebRTC 摄像头端。
 *
 * 复用旧「直播」Tab 的 [com.eggacher.mqttlab.webrtc.WebrtcController]（采集/协商/信令全部共用），
 * 区别只在：1) 建 PC 时可以带 App 配置的 STUN/TURN，或使用 offer 里观看端下发的 `iceServers`；
 * 2) 多了 ICE 配置区与诊断面板（本地/远端候选、选中候选对、RTT、结论、ICE 时间线）；
 * 3) 默认 camId 是 `phone-p2p`，避免与旧 Tab（phone）抢订阅；同一时间只允许一个 Tab 在播。
 */
@Composable
fun P2PLiveScreen(
    vm: MqttLabViewModel,
    connection: ConnectionUiState,
) {
    val context = LocalContext.current
    val state by vm.webrtcP2p.state.collectAsStateWithLifecycle()
    val connected = connection.status == ConnectionStatus.Connected

    var pendingAction by remember { mutableStateOf("") }
    var hint by remember { mutableStateOf<String?>(null) }

    fun granted(permission: String): Boolean =
        ContextCompat.checkSelfPermission(context, permission) == PackageManager.PERMISSION_GRANTED

    val permissionLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions()
    ) {
        val action = pendingAction
        pendingAction = ""
        val cameraOk = granted(Manifest.permission.CAMERA)
        val micOk = granted(Manifest.permission.RECORD_AUDIO)
        when (action) {
            "start" -> {
                if (!cameraOk) {
                    hint = "未授予相机权限（CAMERA），无法开始直播"
                    vm.webrtcP2p.reportError("未授予相机权限（CAMERA），无法开始直播")
                } else {
                    if (state.micEnabled && !micOk) {
                        vm.webrtcP2p.setMicEnabled(false)
                        hint = "未授予麦克风权限（RECORD_AUDIO），本次直播不带声音"
                    } else if (!state.micEnabled) {
                        hint = null
                    }
                    vm.startP2P()
                }
            }

            "mic" -> {
                if (micOk) {
                    hint = null
                    vm.webrtcP2p.setMicEnabled(true)
                } else {
                    hint = "未授予麦克风权限（RECORD_AUDIO），麦克风保持关闭"
                }
            }
        }
    }

    val camIdValid = WebrtcSignaling.isValidCamId(vm.p2pCamId.trim())
    val stunCount = IceServers.parseUrlLines(vm.p2pStunText, allowTurn = false).size
    val turnCount = IceServers.parseUrlLines(vm.p2pTurnUrlsText, allowTurn = true).size

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 16.dp, vertical = 14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        SectionTitle("P2P 直播（STUN/TURN 打洞 + 候选对诊断）")

        LiveStatusCard(state = state, hint = hint, camIdHint = vm.p2pCamId)

        LivePreview(controller = vm.webrtcP2p, state = state)

        // ------------------------------------------------------------
        // 直播控件
        // ------------------------------------------------------------
        Card(
            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                OutlinedTextField(
                    value = vm.p2pCamId,
                    onValueChange = { vm.updateP2pCamId(it) },
                    label = { Text("camId（默认 phone-p2p，与旧「直播」Tab 错开）") },
                    singleLine = true,
                    enabled = !state.streaming,
                    isError = !camIdValid,
                    supportingText = if (!camIdValid) {
                        { Text("camId 只能用小写字母、数字和 -，长度 1–32") }
                    } else {
                        null
                    },
                    modifier = Modifier.fillMaxWidth(),
                )

                SwitchRow(
                    title = "开始直播",
                    subtitle = if (state.streaming) {
                        "采集中 · 已订阅 ${WebrtcSignaling.cmdTopic(state.camId)}"
                    } else {
                        "打开后开始采集 + 本地预览 + 订阅 webrtc/{camId}/cmd（QoS 1）；" +
                            "若旧「直播」Tab 正在播会先被关掉"
                    },
                    checked = state.streaming,
                    onCheckedChange = { checked ->
                        if (checked) {
                            if (!connected) {
                                hint = "未连接 broker，无法开始直播（请先到「连接」页连接）"
                                vm.webrtcP2p.reportError("未连接 broker，无法开始直播（请先到「连接」页连接）")
                            } else if (!camIdValid) {
                                hint = "camId 无效：需匹配 [a-z0-9-]{1,32}"
                                vm.webrtcP2p.reportError("camId 无效：需匹配 [a-z0-9-]{1,32}")
                            } else if (!granted(Manifest.permission.CAMERA)) {
                                hint = "正在申请相机权限…"
                                pendingAction = "start"
                                val perms = mutableListOf(Manifest.permission.CAMERA)
                                if (state.micEnabled) perms.add(Manifest.permission.RECORD_AUDIO)
                                permissionLauncher.launch(perms.toTypedArray())
                            } else {
                                hint = null
                                vm.startP2P()
                            }
                        } else {
                            hint = null
                            vm.webrtcP2p.stop()
                        }
                    },
                )

                SwitchRow(
                    title = "麦克风",
                    subtitle = if (state.micEnabled) {
                        "开：下一位观看端会收到音频轨道（需 RECORD_AUDIO 权限）"
                    } else {
                        "关（默认）：只推视频"
                    },
                    checked = state.micEnabled,
                    onCheckedChange = { checked ->
                        if (!checked) {
                            vm.webrtcP2p.setMicEnabled(false)
                        } else if (granted(Manifest.permission.RECORD_AUDIO)) {
                            hint = null
                            vm.webrtcP2p.setMicEnabled(true)
                        } else {
                            hint = "正在申请麦克风权限…"
                            pendingAction = "mic"
                            permissionLauncher.launch(
                                arrayOf(
                                    Manifest.permission.RECORD_AUDIO,
                                    Manifest.permission.MODIFY_AUDIO_SETTINGS,
                                )
                            )
                        }
                    },
                )

                Button(
                    onClick = { vm.webrtcP2p.switchCamera() },
                    enabled = state.streaming,
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(if (state.frontCamera) "切换到后置摄像头" else "切换到前置摄像头")
                }
            }
        }

        // ------------------------------------------------------------
        // ICE 服务器配置（STUN / TURN + 是否使用观看端下发）
        // ------------------------------------------------------------
        Card(
            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    text = "ICE 服务器（STUN / TURN）",
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.Bold,
                )
                OutlinedTextField(
                    value = vm.p2pStunText,
                    onValueChange = { vm.updateP2pStunText(it) },
                    label = { Text("STUN 列表（多行，每行一个，当前 $stunCount 个）") },
                    enabled = !state.streaming,
                    minLines = 2,
                    maxLines = 4,
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = vm.p2pTurnUrlsText,
                    onValueChange = { vm.updateP2pTurnUrlsText(it) },
                    label = { Text("TURN URL（turn:/turns: 多行，可空，当前 $turnCount 条）") },
                    enabled = !state.streaming,
                    minLines = 1,
                    maxLines = 3,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = vm.p2pTurnUsername,
                        onValueChange = { vm.updateP2pTurnUsername(it) },
                        label = { Text("TURN username") },
                        singleLine = true,
                        enabled = !state.streaming,
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = vm.p2pTurnCredential,
                        onValueChange = { vm.updateP2pTurnCredential(it) },
                        label = { Text("TURN credential") },
                        singleLine = true,
                        enabled = !state.streaming,
                        modifier = Modifier.weight(1f),
                    )
                }
                SwitchRow(
                    title = "使用观看端下发的 ICE 服务器",
                    subtitle = if (vm.p2pUseViewerIce) {
                        "开：offer 带 iceServers 时本次会话用观看端下发的（含短期 TURN 凭据）；没带就用上面的 App 配置"
                    } else {
                        "关：始终用上面的 App 配置（忽略 offer 里的 iceServers）"
                    },
                    checked = vm.p2pUseViewerIce,
                    onCheckedChange = { vm.updateP2pUseViewerIce(it) },
                    enabled = !state.streaming,
                )
                Text(
                    text = if (state.streaming) {
                        "开播中：ICE 配置不可改（关掉开关后修改，下次开播生效）"
                    } else {
                        "默认公共 STUN：${IceServers.DEFAULT_STUN_URLS.joinToString("、")}；" +
                            "备选 ${IceServers.FALLBACK_STUN_URL}（国内可能不通）。" +
                            "TURN 留空时不会中继，跨网打洞失败会连不上。"
                    },
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        }

        // ------------------------------------------------------------
        // 诊断面板
        // ------------------------------------------------------------
        DiagnosticsCard(state)

        // ------------------------------------------------------------
        // 协议 & 说明
        // ------------------------------------------------------------
        Surface(
            color = MaterialTheme.colorScheme.surfaceVariant,
            shape = RoundedCornerShape(10.dp),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Text(
                    text = "诊断读法",
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = FontWeight.Bold,
                )
                Text(
                    text = "本地候选来自 onIceCandidate（解析 typ= / raddr / rport），远端候选来自信令 candidate；" +
                        "选中候选对取 getStats 里 nominated/selected 为真的 candidate-pair，" +
                        "再查 local-candidate / remote-candidate 得到类型与地址。",
                    style = MaterialTheme.typography.bodySmall,
                )
                Text(
                    text = "结论：两边都是 host → 局域网直连；含 srflx/prflx 且无 relay → 打洞直连；任一方 relay → TURN 中继。",
                    style = MaterialTheme.typography.bodySmall,
                )
                Text(
                    text = "信令仍走现有 MQTT 连接（webrtc/{camId}/cmd ↔ webrtc/{camId}/event，QoS 1、retain=false），不进消息时间线。" +
                        "公共 broker（如 broker.emqx.io）上的信令是公开的，只做实验用。",
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        }
    }
}

@Composable
private fun DiagnosticsCard(state: LiveUiState) {
    val d = state.diagnostics
    val pair = d.selectedPair
    val conclusion = d.conclusion
    val conclusionColor = when (conclusion) {
        "局域网直连" -> Color(0xFF2E7D32)
        "打洞直连" -> Color(0xFF1565C0)
        "TURN 中继" -> Color(0xFFE65100)
        else -> Color(0xFF5F6368)
    }

    Card(
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    text = "诊断面板",
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.Bold,
                )
                Spacer(Modifier.weight(1f))
                Text(
                    text = "getStats 每 2 秒刷新" + (d.statsAtMs?.let { " · ${IceCandidateParser.clock(it).take(8)}" } ?: ""),
                    style = MaterialTheme.typography.bodySmall,
                )
            }

            Surface(color = conclusionColor, contentColor = Color.White, shape = RoundedCornerShape(8.dp)) {
                Column(modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp)) {
                    Text(
                        text = "结论：$conclusion",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.Bold,
                    )
                    Text(
                        text = "ICE 服务器：${d.iceSource}",
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
            }

            Text(
                text = "选中候选对（getStats candidate-pair）",
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Bold,
            )
            if (pair == null) {
                Text(
                    text = "  尚未选出（nominated/selected 的 candidate-pair 还没出现）",
                    style = MaterialTheme.typography.bodySmall,
                )
            } else {
                MonoLine("  本地：${pair.localText}")
                MonoLine("  远端：${pair.remoteText}")
                MonoLine(
                    "  RTT：${pair.rttMs?.let { "%.1f ms".format(it) } ?: "—"}" +
                        " · 发送 ${pair.bytesSent} B · 接收 ${pair.bytesReceived} B"
                )
                MonoLine(
                    "  state=${pair.state} nominated=${pair.nominated} selected=${pair.selected}"
                )
            }

            Text(
                text = "本地候选（onIceCandidate，${d.localCandidates.size} 条）",
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Bold,
            )
            if (d.localCandidates.isEmpty()) {
                MonoLine("  （暂无）")
            } else {
                d.localCandidates.forEach { MonoLine("  · ${it.label}") }
            }

            Text(
                text = "远端候选（信令 candidate，${d.remoteCandidates.size} 条）",
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Bold,
            )
            if (d.remoteCandidates.isEmpty()) {
                MonoLine("  （暂无）")
            } else {
                d.remoteCandidates.forEach { MonoLine("  · ${it.label}") }
            }

            Text(
                text = "ICE 状态时间线",
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Bold,
            )
            if (d.timeline.isEmpty()) {
                MonoLine("  （暂无）")
            } else {
                d.timeline.forEach { MonoLine("  ${it.line}") }
            }
        }
    }
}

@Composable
private fun MonoLine(text: String) {
    Text(
        text = text,
        style = MaterialTheme.typography.bodySmall,
        fontFamily = FontFamily.Monospace,
    )
}
