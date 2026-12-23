package com.eggacher.mqttlab.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Email
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.eggacher.mqttlab.MqttLabViewModel

private data class TabItem(
    val label: String,
    val icon: ImageVector,
)

private val TABS = listOf(
    TabItem("连接", Icons.Filled.Settings),
    TabItem("订阅", Icons.AutoMirrored.Filled.List),
    TabItem("发布", Icons.AutoMirrored.Filled.Send),
    TabItem("消息", Icons.Filled.Email),
)

@Composable
fun MqttLabApp(vm: MqttLabViewModel) {
    var selectedTab by rememberSaveable { mutableIntStateOf(0) }

    val connection by vm.connection.collectAsStateWithLifecycle()
    val subscriptions by vm.subscriptions.collectAsStateWithLifecycle()
    val messages by vm.messages.collectAsStateWithLifecycle()
    val publishResult by vm.publishResult.collectAsStateWithLifecycle()

    Scaffold(
        topBar = { ConnectionStatusBar(connection) },
        bottomBar = {
            NavigationBar {
                TABS.forEachIndexed { index, tab ->
                    NavigationBarItem(
                        selected = selectedTab == index,
                        onClick = { selectedTab = index },
                        icon = { Icon(tab.icon, contentDescription = tab.label) },
                        label = { Text(tab.label) },
                        alwaysShowLabel = true,
                    )
                }
            }
        },
    ) { innerPadding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding),
        ) {
            when (selectedTab) {
                0 -> ConnectionScreen(vm = vm, connection = connection)
                1 -> SubscribeScreen(vm = vm, subscriptions = subscriptions, connection = connection)
                2 -> PublishScreen(vm = vm, publishResult = publishResult, connection = connection)
                else -> MessagesScreen(messages = messages, onClear = vm::clearMessages)
            }
        }
    }
}
