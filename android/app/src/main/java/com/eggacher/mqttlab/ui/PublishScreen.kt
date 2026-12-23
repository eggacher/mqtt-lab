package com.eggacher.mqttlab.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.eggacher.mqttlab.ConnectionStatus
import com.eggacher.mqttlab.ConnectionUiState
import com.eggacher.mqttlab.MqttLabViewModel
import com.eggacher.mqttlab.PublishUiResult

@Composable
fun PublishScreen(
    vm: MqttLabViewModel,
    publishResult: PublishUiResult?,
    connection: ConnectionUiState,
) {
    val connected = connection.status == ConnectionStatus.Connected

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        SectionTitle("发布消息（PUBLISH）")
        OutlinedTextField(
            value = vm.publishTopic,
            onValueChange = vm::updatePublishTopic,
            label = { Text("Topic（例如 lab/from-phone）") },
            singleLine = true,
            modifier = Modifier.fillMaxWidth(),
        )
        OutlinedTextField(
            value = vm.publishPayload,
            onValueChange = vm::updatePublishPayload,
            label = { Text("Payload（支持多行 UTF-8 文本）") },
            minLines = 4,
            maxLines = 10,
            modifier = Modifier.fillMaxWidth(),
        )
        Text(
            text = "Payload 长度：${vm.publishPayload.toByteArray(Charsets.UTF_8).size} 字节",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        QosSelector(
            selected = vm.publishQos,
            onSelected = vm::updatePublishQos,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text("Retain", fontWeight = FontWeight.SemiBold)
                Text(
                    text = "Retain=true：broker 把这条消息存为该 topic 的保留消息；之后每个新订阅者一订阅就会立刻收到它（MQTT 3.1.1 §3.3.1.3）。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Spacer(Modifier.width(8.dp))
            Switch(
                checked = vm.publishRetain,
                onCheckedChange = vm::updatePublishRetain,
            )
        }
        Button(
            onClick = vm::publish,
            enabled = connected && vm.publishTopic.isNotBlank(),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Text("Publish")
        }
        if (!connected) {
            Text(
                text = "当前未连接 broker，请先到「连接」页点 Connect。",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.error,
            )
        }

        publishResult?.let { result ->
            val successColor = Color(0xFF2E7D32)
            Surface(
                color = if (result.success) {
                    successColor.copy(alpha = 0.14f)
                } else {
                    MaterialTheme.colorScheme.errorContainer
                },
                contentColor = if (result.success) {
                    successColor
                } else {
                    MaterialTheme.colorScheme.onErrorContainer
                },
                shape = RoundedCornerShape(8.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(modifier = Modifier.padding(12.dp)) {
                    Text(
                        text = if (result.success) "发布确认" else "发布错误",
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.Bold,
                    )
                    Text(
                        text = result.text,
                        style = MaterialTheme.typography.bodyMedium,
                        modifier = Modifier.padding(top = 2.dp),
                    )
                }
            }
        }

        Text(
            text = "提示：HiveMQ 的 MQTT 3.1.1 公共 API 不暴露 PUBLISH 报文的 packet identifier，因此这里显示 QoS 1 的 PUBACK / QoS 2 的 PUBCOMP 确认结果或错误信息。",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.height(8.dp))
    }
}
