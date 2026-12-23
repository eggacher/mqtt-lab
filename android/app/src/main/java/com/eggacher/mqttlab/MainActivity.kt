package com.eggacher.mqttlab

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.ui.Modifier
import androidx.lifecycle.viewmodel.compose.viewModel
import com.eggacher.mqttlab.ui.MqttLabApp
import com.eggacher.mqttlab.ui.theme.MqttLabTheme

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            MqttLabTheme {
                val vm: MqttLabViewModel = viewModel()
                Surface(modifier = Modifier.fillMaxSize()) {
                    MqttLabApp(vm)
                }
            }
        }
    }
}
