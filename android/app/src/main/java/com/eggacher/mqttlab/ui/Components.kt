package com.eggacher.mqttlab.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.eggacher.mqttlab.ConnectionStatus
import com.eggacher.mqttlab.ConnectionUiState
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

private val TIME_FORMATTER: DateTimeFormatter =
    DateTimeFormatter.ofPattern("HH:mm:ss.SSS", Locale.getDefault()).withZone(ZoneId.systemDefault())

fun formatTime(timestamp: Long): String =
    TIME_FORMATTER.format(Instant.ofEpochMilli(timestamp))

fun qosHint(qos: Int): String = when (qos) {
    0 -> "QoS 0 最多一次（AT MOST ONCE）：发出去就不管，网络丢包可能丢消息"
    1 -> "QoS 1 至少一次（AT LEAST ONCE）：PUBLISH → PUBACK，可能收到重复消息"
    else -> "QoS 2 恰好一次（EXACTLY ONCE）：PUBLISH → PUBREC → PUBREL → PUBCOMP，不丢不重"
}

/** 顶部连接状态条：四种状态用不同底色，断开时在第二行显示 CONNACK 返回码或异常原因。 */
@Composable
fun ConnectionStatusBar(state: ConnectionUiState) {
    val (background, foreground, label) = when (state.status) {
        ConnectionStatus.Disconnected -> Triple(Color(0xFF5F6368), Color.White, "Disconnected")
        ConnectionStatus.Connecting -> Triple(Color(0xFFF9A825), Color(0xFF2B2000), "Connecting")
        ConnectionStatus.Connected -> Triple(Color(0xFF2E7D32), Color.White, "Connected")
        ConnectionStatus.Reconnecting -> Triple(Color(0xFFE65100), Color.White, "Reconnecting")
    }
    Surface(
        color = background,
        contentColor = foreground,
        modifier = Modifier
            .fillMaxWidth()
            .statusBarsPadding(),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 10.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box(
                    modifier = Modifier
                        .size(10.dp)
                        .background(foreground, CircleShape),
                )
                Spacer(Modifier.width(8.dp))
                Text(
                    text = label,
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.Bold,
                )
                if (state.server.isNotEmpty()) {
                    Spacer(Modifier.width(10.dp))
                    Text(
                        text = state.server,
                        style = MaterialTheme.typography.bodySmall,
                        color = foreground.copy(alpha = 0.9f),
                    )
                }
            }
            if (state.detail.isNotEmpty()) {
                Text(
                    text = state.detail,
                    style = MaterialTheme.typography.bodySmall,
                    color = foreground.copy(alpha = 0.95f),
                    modifier = Modifier.padding(top = 2.dp),
                )
            }
        }
    }
}

@Composable
fun SectionTitle(text: String, modifier: Modifier = Modifier) {
    Text(
        text = text,
        style = MaterialTheme.typography.titleSmall,
        fontWeight = FontWeight.Bold,
        color = MaterialTheme.colorScheme.primary,
        modifier = modifier,
    )
}

@Composable
fun QosSelector(
    selected: Int,
    onSelected: (Int) -> Unit,
    modifier: Modifier = Modifier,
) {
    Column(modifier = modifier) {
        Text(
            text = "QoS",
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.SemiBold,
        )
        Row(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            for (q in 0..2) {
                FilterChip(
                    selected = selected == q,
                    onClick = { onSelected(q) },
                    label = { Text("QoS $q") },
                )
            }
        }
        Text(
            text = qosHint(selected),
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(top = 2.dp),
        )
    }
}

@Composable
fun Badge(
    text: String,
    background: Color,
    foreground: Color,
    modifier: Modifier = Modifier,
) {
    Surface(
        color = background,
        contentColor = foreground,
        shape = RoundedCornerShape(4.dp),
        modifier = modifier,
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.SemiBold,
            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
        )
    }
}
