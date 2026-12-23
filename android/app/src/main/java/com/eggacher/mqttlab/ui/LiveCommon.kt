package com.eggacher.mqttlab.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import com.eggacher.mqttlab.LivePhase
import com.eggacher.mqttlab.LiveUiState
import com.eggacher.mqttlab.webrtc.WebrtcController
import com.eggacher.mqttlab.webrtc.WebrtcEgl
import kotlinx.coroutines.delay
import org.webrtc.RendererCommon
import org.webrtc.SurfaceViewRenderer

/**
 * 「直播」与「P2P 直播」两个 Tab 共用的组件：
 * 状态卡 / 本地预览（SurfaceViewRenderer）/ 开关行 / 时长格式化。
 */

/** 顶部状态：空闲 / 等待观看端 / 连接中 / 观看中（viewerId + 时长）/ 错误。 */
@Composable
internal fun LiveStatusCard(state: LiveUiState, hint: String?, camIdHint: String? = null) {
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
            verticalArrangement = androidx.compose.foundation.layout.Arrangement.spacedBy(2.dp),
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
            // 还没开播时 state.camId 还是默认值，空闲状态下用输入框里的 camId（camIdHint）
            val shownCamId = if (state.streaming || camIdHint.isNullOrEmpty()) state.camId else camIdHint
            Text(
                text = if (state.phase == LivePhase.Connected && viewer != null) {
                    "viewerId=$viewer · camId=$shownCamId · ${if (state.micEnabled) "含麦克风" else "仅视频"}"
                } else {
                    "camId=$shownCamId · ${if (state.micEnabled) "麦克风开" else "麦克风关"}"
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
internal fun LivePreview(controller: WebrtcController, state: LiveUiState) {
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
                controller.attachPreview(renderer)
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
                controller.detachPreview(renderer)
                runCatching { renderer.release() }
            }
            rendererRef.value = null
        }
    }
}

@Composable
internal fun SwitchRow(
    title: String,
    subtitle: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
    enabled: Boolean = true,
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
        Switch(checked = checked, onCheckedChange = onCheckedChange, enabled = enabled)
    }
}

internal fun formatDuration(totalSeconds: Long): String {
    val minutes = totalSeconds / 60
    val seconds = totalSeconds % 60
    return "%02d:%02d".format(minutes, seconds)
}
