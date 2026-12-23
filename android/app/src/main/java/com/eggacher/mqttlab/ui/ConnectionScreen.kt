package com.eggacher.mqttlab.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.eggacher.mqttlab.ConnectionStatus
import com.eggacher.mqttlab.ConnectionUiState
import com.eggacher.mqttlab.MqttLabViewModel
import com.eggacher.mqttlab.randomClientId

@Composable
fun ConnectionScreen(
    vm: MqttLabViewModel,
    connection: ConnectionUiState,
) {
    val form = vm.form

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        // ------------------------------------------------------------
        // 演示模式
        // ------------------------------------------------------------
        Surface(
            color = MaterialTheme.colorScheme.primaryContainer,
            contentColor = MaterialTheme.colorScheme.onPrimaryContainer,
            shape = RoundedCornerShape(12.dp),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Row(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = "演示模式",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.Bold,
                    )
                    Text(
                        text = "一键填好订阅 ${MqttLabViewModel.DEMO_SUB_FILTER} 与发布 ${MqttLabViewModel.DEMO_PUB_TOPIC}；连接成功后自动订阅一次。",
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
                Spacer(Modifier.width(8.dp))
                Switch(
                    checked = form.demoMode,
                    onCheckedChange = { checked ->
                        vm.updateForm { it.copy(demoMode = checked) }
                    },
                )
            }
        }

        // ------------------------------------------------------------
        // 服务器地址
        // ------------------------------------------------------------
        SectionTitle("Broker 地址")
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = "协议",
                style = MaterialTheme.typography.labelLarge,
                fontWeight = FontWeight.SemiBold,
            )
            Badge(
                text = "tcp://",
                background = MaterialTheme.colorScheme.primaryContainer,
                foreground = MaterialTheme.colorScheme.onPrimaryContainer,
            )
            Text(
                text = "MQTT 3.1.1 · 明文 TCP",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            OutlinedTextField(
                value = form.host,
                onValueChange = { value -> vm.updateForm { it.copy(host = value) } },
                label = { Text("Host") },
                singleLine = true,
                modifier = Modifier.weight(1f),
            )
            OutlinedTextField(
                value = form.port,
                onValueChange = { value -> vm.updateForm { it.copy(port = value) } },
                label = { Text("Port") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                modifier = Modifier.width(104.dp),
            )
        }
        Text(
            text = "两种连法：① USB 数据线 —— 电脑执行 adb reverse tcp:1883 tcp:1884 后，手机填默认的 127.0.0.1:1883；② 同一 Wi-Fi —— 手机填 Mac 的局域网 IP（当前 192.168.2.16:1883，以实际为准）。",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            OutlinedButton(
                onClick = { vm.updateForm { it.copy(host = "127.0.0.1", port = "1883") } },
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp),
                modifier = Modifier.weight(1f),
            ) {
                Text(
                    text = "127.0.0.1:1883 USB",
                    fontSize = 12.sp,
                    maxLines = 1,
                )
            }
            OutlinedButton(
                onClick = { vm.updateForm { it.copy(host = "192.168.2.16", port = "1883") } },
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp),
                modifier = Modifier.weight(1f),
            ) {
                Text(
                    text = "192.168.2.16:1883 Wi-Fi",
                    fontSize = 12.sp,
                    maxLines = 1,
                )
            }
        }

        // ------------------------------------------------------------
        // ClientId / 认证
        // ------------------------------------------------------------
        SectionTitle("客户端身份")
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            OutlinedTextField(
                value = form.clientId,
                onValueChange = { value -> vm.updateForm { it.copy(clientId = value) } },
                label = { Text("ClientId") },
                singleLine = true,
                modifier = Modifier.weight(1f),
            )
            OutlinedButton(onClick = { vm.updateForm { it.copy(clientId = randomClientId()) } }) {
                Text("随机")
            }
        }
        Text(
            text = "ClientId 是 broker 识别客户端的唯一标识；Clean Session=false 时，broker 靠相同的 ClientId 找回上次的会话。",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        OutlinedTextField(
            value = form.username,
            onValueChange = { value -> vm.updateForm { it.copy(username = value) } },
            label = { Text("Username（可选）") },
            singleLine = true,
            modifier = Modifier.fillMaxWidth(),
        )
        OutlinedTextField(
            value = form.password,
            onValueChange = { value -> vm.updateForm { it.copy(password = value) } },
            label = { Text("Password（可选）") },
            singleLine = true,
            visualTransformation = PasswordVisualTransformation(),
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
            modifier = Modifier.fillMaxWidth(),
        )

        // ------------------------------------------------------------
        // 会话参数
        // ------------------------------------------------------------
        SectionTitle("会话参数")
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text("Clean Session", fontWeight = FontWeight.SemiBold)
                Text(
                    text = "true：每次都是全新会话，断开后订阅和离线消息都丢弃；false：broker 以 ClientId 保存会话（订阅、QoS 1/2 未完成消息）。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Spacer(Modifier.width(8.dp))
            Switch(
                checked = form.cleanSession,
                onCheckedChange = { value -> vm.updateForm { it.copy(cleanSession = value) } },
            )
        }
        OutlinedTextField(
            value = form.keepAlive,
            onValueChange = { value -> vm.updateForm { it.copy(keepAlive = value) } },
            label = { Text("Keep Alive（秒）") },
            singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
            modifier = Modifier.fillMaxWidth(),
        )
        Text(
            text = "Keep Alive：空闲时客户端每隔这么久发一个 PINGREQ 心跳；broker 在 1.5 倍时间内收不到任何报文，就判定客户端掉线并触发遗嘱。",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text("自动重连", fontWeight = FontWeight.SemiBold)
                Text(
                    text = "连接意外断开后自动重试（首次等 1 秒，退避最长 10 秒）；手动点 Disconnect 不会重连。",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Spacer(Modifier.width(8.dp))
            Switch(
                checked = form.autoReconnect,
                onCheckedChange = { value -> vm.updateForm { it.copy(autoReconnect = value) } },
            )
        }

        // ------------------------------------------------------------
        // 遗嘱（Will）
        // ------------------------------------------------------------
        SectionTitle("遗嘱（Will）")
        Text(
            text = "客户端异常断开（断网、Keep Alive 超时、被 broker 踢下线）时，broker 会替它把遗嘱消息发布到 Will Topic；正常点 Disconnect 发送 DISCONNECT 报文不会触发遗嘱。",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text("启用遗嘱", fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
            Switch(
                checked = form.willEnabled,
                onCheckedChange = { value -> vm.updateForm { it.copy(willEnabled = value) } },
            )
        }
        if (form.willEnabled) {
            OutlinedTextField(
                value = form.willTopic,
                onValueChange = { value -> vm.updateForm { it.copy(willTopic = value) } },
                label = { Text("Will Topic") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedTextField(
                value = form.willPayload,
                onValueChange = { value -> vm.updateForm { it.copy(willPayload = value) } },
                label = { Text("Will Payload") },
                modifier = Modifier.fillMaxWidth(),
            )
            QosSelector(
                selected = form.willQos,
                onSelected = { value -> vm.updateForm { it.copy(willQos = value) } },
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text("Will Retain", fontWeight = FontWeight.SemiBold)
                    Text(
                        text = "遗嘱消息也作为保留消息保存在 broker，新订阅者一订阅就会收到。",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Spacer(Modifier.width(8.dp))
                Switch(
                    checked = form.willRetain,
                    onCheckedChange = { value -> vm.updateForm { it.copy(willRetain = value) } },
                )
            }
        }

        // ------------------------------------------------------------
        // 连接按钮
        // ------------------------------------------------------------
        Spacer(Modifier.height(4.dp))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Button(
                onClick = vm::connect,
                enabled = connection.status == ConnectionStatus.Disconnected,
                modifier = Modifier.weight(1f),
            ) {
                Text("Connect")
            }
            OutlinedButton(
                onClick = vm::disconnect,
                enabled = connection.status != ConnectionStatus.Disconnected,
                modifier = Modifier.weight(1f),
            ) {
                Text("Disconnect")
            }
        }
        Text(
            text = "当前协议固定为 MQTT 3.1.1（HiveMQ Mqtt3Client）；本 App 没有前台服务，保持在前台即可维持连接。",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.height(8.dp))
    }
}
