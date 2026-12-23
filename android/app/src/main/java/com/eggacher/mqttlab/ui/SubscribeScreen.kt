package com.eggacher.mqttlab.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.eggacher.mqttlab.ConnectionStatus
import com.eggacher.mqttlab.ConnectionUiState
import com.eggacher.mqttlab.MqttLabViewModel
import com.eggacher.mqttlab.SubscriptionEntry
import com.eggacher.mqttlab.SubscriptionStatus

@Composable
fun SubscribeScreen(
    vm: MqttLabViewModel,
    subscriptions: List<SubscriptionEntry>,
    connection: ConnectionUiState,
) {
    val connected = connection.status == ConnectionStatus.Connected

    LazyColumn(
        modifier = Modifier
            .fillMaxSize()
            .padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
        contentPadding = androidx.compose.foundation.layout.PaddingValues(vertical = 14.dp),
    ) {
        item(key = "subscribe-input") {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                SectionTitle("添加订阅")
                OutlinedTextField(
                    value = vm.subscribeFilter,
                    onValueChange = vm::updateSubscribeFilter,
                    label = { Text("Topic Filter（例如 lab/# 或 lab/+/temp）") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                QosSelector(
                    selected = vm.subscribeQos,
                    onSelected = vm::updateSubscribeQos,
                )
                Button(
                    onClick = vm::subscribe,
                    enabled = connected && vm.subscribeFilter.isNotBlank(),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text("添加订阅（发送 SUBSCRIBE）")
                }
                if (!connected) {
                    Text(
                        text = "当前未连接 broker，请先到「连接」页点 Connect。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.error,
                    )
                }
                Text(
                    text = "Topic Filter 支持通配符：+ 匹配单层（lab/+/temp），# 匹配多层（lab/#）。broker 用 SUBACK 返回授予的最大 QoS（0/1/2），0x80 表示订阅失败。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }

        item(key = "subscribe-list-title") {
            SectionTitle("订阅列表（${subscriptions.size}）")
        }

        if (subscriptions.isEmpty()) {
            item(key = "subscribe-empty") {
                Text(
                    text = "还没有订阅。添加后，匹配的入站消息会出现在「消息」页。",
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        } else {
            items(subscriptions, key = { it.filter }) { entry ->
                SubscriptionCard(
                    entry = entry,
                    onUnsubscribe = { vm.unsubscribe(entry.filter) },
                    onRemove = { vm.removeSubscription(entry.filter) },
                )
            }
        }
    }
}

@Composable
private fun SubscriptionCard(
    entry: SubscriptionEntry,
    onUnsubscribe: () -> Unit,
    onRemove: () -> Unit,
) {
    val statusColor = when (entry.status) {
        SubscriptionStatus.Pending -> Color(0xFFF9A825)
        SubscriptionStatus.Granted -> Color(0xFF2E7D32)
        SubscriptionStatus.Failed -> MaterialTheme.colorScheme.error
    }
    Card(
        modifier = Modifier.fillMaxWidth(),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.35f)),
    ) {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = entry.filter,
                    fontFamily = FontFamily.Monospace,
                    fontWeight = FontWeight.Bold,
                    style = MaterialTheme.typography.titleSmall,
                    modifier = Modifier.weight(1f),
                )
                Spacer(Modifier.width(8.dp))
                Badge(
                    text = "请求 QoS ${entry.requestedQos}",
                    background = MaterialTheme.colorScheme.secondaryContainer,
                    foreground = MaterialTheme.colorScheme.onSecondaryContainer,
                )
            }
            Surface(
                color = statusColor.copy(alpha = 0.14f),
                contentColor = statusColor,
                shape = RoundedCornerShape(6.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(
                    text = entry.detail,
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 6.dp),
                )
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
            ) {
                if (entry.status == SubscriptionStatus.Failed) {
                    OutlinedButton(onClick = onRemove) {
                        Text("移除")
                    }
                } else {
                    OutlinedButton(
                        onClick = onUnsubscribe,
                        enabled = !entry.removing,
                    ) {
                        Text(if (entry.removing) "取消中…" else "取消订阅")
                    }
                }
            }
        }
    }
}
