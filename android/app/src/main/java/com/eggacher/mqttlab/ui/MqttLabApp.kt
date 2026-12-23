package com.eggacher.mqttlab.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Email
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Share
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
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
    TabItem("直播", Icons.Filled.PlayArrow),
    TabItem("P2P 直播", Icons.Filled.Share),
)

@Composable
fun MqttLabApp(vm: MqttLabViewModel) {
    var selectedTab by rememberSaveable { mutableIntStateOf(0) }

    val connection by vm.connection.collectAsStateWithLifecycle()
    val subscriptions by vm.subscriptions.collectAsStateWithLifecycle()
    val messages by vm.messages.collectAsStateWithLifecycle()
    val publishResult by vm.publishResult.collectAsStateWithLifecycle()

    // 直播页的旋转/后台处理：切后台（ON_STOP）停相机采集但保持 PeerConnection，
    // 回前台（ON_START）恢复采集与预览。放在这里而不是 LiveScreen 里，
    // 这样即使用户切到别的 Tab 时 App 被切到后台，也能正确暂停采集。
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_STOP -> {
                    vm.webrtc.onHostStop()
                    vm.webrtcP2p.onHostStop()
                }
                Lifecycle.Event.ON_START -> {
                    vm.webrtc.onHostStart()
                    vm.webrtcP2p.onHostStart()
                }
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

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
                3 -> MessagesScreen(messages = messages, onClear = vm::clearMessages)
                4 -> LiveScreen(vm = vm, connection = connection)
                else -> P2PLiveScreen(vm = vm, connection = connection)
            }
        }
    }
}
