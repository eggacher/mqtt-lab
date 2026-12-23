package com.eggacher.mqttlab.ui

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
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
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.eggacher.mqttlab.ConnectionStatus
import com.eggacher.mqttlab.ConnectionUiState
import com.eggacher.mqttlab.LivePhase
import com.eggacher.mqttlab.LiveUiState
import com.eggacher.mqttlab.MqttLabViewModel
import com.eggacher.mqttlab.webrtc.WebrtcEgl
import com.eggacher.mqttlab.webrtc.WebrtcSignaling
import kotlinx.coroutines.delay
import org.webrtc.RendererCommon
import org.webrtc.SurfaceViewRenderer

/**
 * 第 5 个 Tab：「直播」——WebRTC 摄像头端。
 *
 * 开关打开 → 开始采集（默认后置 1280×720@30fps）+ 本地预览 + 订阅 `webrtc/{camId}/cmd`（QoS 1）；
 * 观看端（网页 / cmd/webrtcprobe）发 offer 后本页完成 answer / trickle candidate 并显示「观看中」。
 */
@Composable
fun LiveScreen(
    vm: MqttLabViewModel,
    connection: ConnectionUiState,
) {
    val context = LocalContext.current
    val state by vm.webrtc.state.collectAsStateWithLifecycle()
    val connected = connection.status == ConnectionStatus.Connected

    // 权限请求结果回来后要执行的动作："start" = 开播，"mic" = 开麦克风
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
                    vm.webrtc.reportError("未授予相机权限（CAMERA），无法开始直播")
                } else {
                    if (state.micEnabled && !micOk) {
                        vm.webrtc.setMicEnabled(false)
                        hint = "未授予麦克风权限（RECORD_AUDIO），本次直播不带声音"
                    } else if (!state.micEnabled) {
                        hint = null
                    }
                    vm.webrtc.start(vm.liveCamId)
                }
            }

            "mic" -> {
                if (micOk) {
                    hint = null
                    vm.webrtc.setMicEnabled(true)
                } else {
                    hint = "未授予麦克风权限（RECORD_AUDIO），麦克风保持关闭"
                }
            }
        }
    }

    val camIdValid = WebrtcSignaling.isValidCamId(vm.liveCamId.trim())

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 16.dp, vertical = 14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        SectionTitle("直播（WebRTC 摄像头端）")

        LiveStatusCard(state = state, hint = hint)

        PreviewView(vm = vm, state = state)

        // ------------------------------------------------------------
        // 控件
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
                    value = vm.liveCamId,
                    onValueChange = { vm.updateLiveCamId(it) },
                    label = { Text("camId（[a-z0-9-]{1,32}，默认 phone）") },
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
                        "打开后开始采集 + 本地预览 + 订阅 webrtc/{camId}/cmd（QoS 1）"
                    },
                    checked = state.streaming,
                    onCheckedChange = { checked ->
                        if (checked) {
                            if (!connected) {
                                hint = "未连接 broker，无法开始直播（请先到「连接」页连接）"
                                vm.webrtc.reportError("未连接 broker，无法开始直播（请先到「连接」页连接）")
                            } else if (!camIdValid) {
                                hint = "camId 无效：需匹配 [a-z0-9-]{1,32}"
                                vm.webrtc.reportError("camId 无效：需匹配 [a-z0-9-]{1,32}")
                            } else if (!granted(Manifest.permission.CAMERA)) {
                                hint = "正在申请相机权限…"
                                pendingAction = "start"
                                val perms = mutableListOf(Manifest.permission.CAMERA)
                                if (state.micEnabled) perms.add(Manifest.permission.RECORD_AUDIO)
                                permissionLauncher.launch(perms.toTypedArray())
                            } else {
                                hint = null
                                vm.webrtc.start(vm.liveCamId)
                            }
                        } else {
                            hint = null
                            vm.webrtc.stop()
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
                            vm.webrtc.setMicEnabled(false)
                        } else if (granted(Manifest.permission.RECORD_AUDIO)) {
                            hint = null
                            vm.webrtc.setMicEnabled(true)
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
                    onClick = { vm.webrtc.switchCamera() },
                    enabled = state.streaming,
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(if (state.frontCamera) "切换到后置摄像头" else "切换到前置摄像头")
                }
            }
        }

        // ------------------------------------------------------------
        // 协议 & 网络说明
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
                    text = "信令走现有 HiveMQ 连接（同一 Wi-Fi，不用 STUN/TURN）",
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = FontWeight.Bold,
                )
                Text(
                    text = "订阅 webrtc/{camId}/cmd · 发布 webrtc/{camId}/event · QoS 1 · retain=false。" +
                        "信令消息不进「消息」时间线，订阅页可以看到这条订阅。同一时刻只支持一个观看端：" +
                        "新的 offer 到达时会先给旧观看端发 bye(reason=replaced)。",
                    style = MaterialTheme.typography.bodySmall,
                )
                Text(
                    text = "媒体流走 Wi-Fi：手机与电脑必须在同一网段，路由器不能开「AP 隔离」；" +
                        "adb reverse 只对连 broker 有用，对媒体流无效。",
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        }
    }
}

/** 顶部状态：空闲 / 等待观看端 / 连接中 / 观看中（viewerId + 时长）/ 错误。 */
@Composable
private fun LiveStatusCard(state: LiveUiState, hint: String?) {
    val (background, foreground, label) = when {
        state.phase == LivePhase.Error -> Triple(Color(0xFFC62828), Color.White, "错误")
        state.phase == LivePhase.Connected -> Triple(Color(0xFF2E7D32), Color.White, "Connected")
        state.phase == LivePhase.Connecting -> Triple(Color(0xFFF9A825), Color(0xFF2B2000), "Connecting")
        state.phase == LivePhase.Waiting -> Triple(Color(0xFFF9A825), Color(0xFF2B2000), "Waiting")
        else -> Triple(Color(0xFF5F6368), Color.White, "Disconnected")
    }
    val headline = when {
        state.phase == LivePhase.Error -> "直播错误"
        state.phase == LivePhase.Connected -> "观看中"
        state.phase == LivePhase.Connecting -> "连接中…"
        state.phase == LivePhase.Waiting -> "直播中 · 等待观看端"
        else -> "空闲"
    }

    val elapsedSeconds by produceState(
        initialValue = 0L,
        key1 = state.connectedAtMs,
        key2 = state.phase,
    ) {
        val startAt = state.connectedAtMs
        if (state.phase == LivePhase.Connected && startAt != null) {
            while (true) {
                value = ((System.currentTimeMillis() - startAt) / 1000).coerceAtLeast(0)
                delay(500)
            }
        } else {
            value = 0
        }
    }

    Surface(
        color = background,
        contentColor = foreground,
        shape = RoundedCornerShape(12.dp),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box(
                    modifier = Modifier
                        .size(10.dp)
                        .background(foreground, RoundedCornerShape(50)),
                )
                Spacer(Modifier.width(8.dp))
                Text(
                    text = "$label · $headline",
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.Bold,
                )
                if (state.phase == LivePhase.Connected) {
                    Spacer(Modifier.width(8.dp))
                    Text(
                        text = "时长 ${formatDuration(elapsedSeconds)}",
                        style = MaterialTheme.typography.bodyMedium,
                    )
                }
            }
            val viewer = state.viewerId
            Text(
                text = if (state.phase == LivePhase.Connected && viewer != null) {
                    "viewerId=$viewer · camId=${state.camId} · ${if (state.micEnabled) "含麦克风" else "仅视频"}"
                } else {
                    "camId=${state.camId} · ${if (state.micEnabled) "麦克风开" else "麦克风关"}"
                },
                style = MaterialTheme.typography.bodySmall,
            )
            if (state.detail.isNotEmpty()) {
                Text(
                    text = state.detail,
                    style = MaterialTheme.typography.bodySmall,
                )
            }
            if (!hint.isNullOrEmpty()) {
                Text(
                    text = hint,
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = FontWeight.Bold,
                )
            }
        }
    }
}

/** 本地预览：全局共享一个 EglBase，SurfaceViewRenderer 随页面销毁/旋转重建。 */
@Composable
private fun PreviewView(vm: MqttLabViewModel, state: LiveUiState) {
    val rendererRef = remember { mutableStateOf<SurfaceViewRenderer?>(null) }
    // 注意：SurfaceViewRenderer 是 SurfaceView，外层不要加 clip / graphicsLayer（
    // 否则 SurfaceView 会被父层离屏合成，画面一片黑）。背景色也不加在容器上。
    Box(
        modifier = Modifier
            .fillMaxWidth()
            .aspectRatio(16f / 9f),
        contentAlignment = Alignment.Center,
    ) {
        AndroidView(
            modifier = Modifier.fillMaxSize(),
            factory = { ctx ->
                val renderer = SurfaceViewRenderer(ctx).apply {
                    init(WebrtcEgl.get().eglBaseContext, null)
                    setScalingType(RendererCommon.ScalingType.SCALE_ASPECT_FILL)
                    setEnableHardwareScaler(true)
                    setMirror(false)
                }
                rendererRef.value = renderer
                // 预览 sink 直接挂到当前视频轨道上（还没开播时 videoTrack 为空，开播时会再挂一次）
                vm.webrtc.attachPreview(renderer)
                renderer
            },
            update = { renderer ->
                renderer.setMirror(state.frontCamera && state.streaming)
                // 关掉直播后清掉最后一帧，避免预览区留着冻结的旧画面
                if (!state.streaming) renderer.clearImage()
            },
        )
        if (!state.streaming) {
            Text(
                text = "预览未开启（打开「开始直播」后显示本地画面）",
                style = MaterialTheme.typography.bodySmall,
                color = Color.White.copy(alpha = 0.75f),
            )
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            rendererRef.value?.let { renderer ->
                vm.webrtc.detachPreview(renderer)
                runCatching { renderer.release() }
            }
            rendererRef.value = null
        }
    }
}

@Composable
private fun SwitchRow(
    title: String,
    subtitle: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = title,
                style = MaterialTheme.typography.titleSmall,
                fontWeight = FontWeight.Bold,
            )
            Text(text = subtitle, style = MaterialTheme.typography.bodySmall)
        }
        Spacer(Modifier.width(8.dp))
        Switch(checked = checked, onCheckedChange = onCheckedChange)
    }
}

private fun formatDuration(totalSeconds: Long): String {
    val minutes = totalSeconds / 60
    val seconds = totalSeconds % 60
    return "%02d:%02d".format(minutes, seconds)
}
