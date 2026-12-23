package com.eggacher.mqttlab.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

private val LightColors = lightColorScheme(
    primary = Color(0xFF0B5E8A),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFCDE9F7),
    onPrimaryContainer = Color(0xFF00344F),
    secondary = Color(0xFF2E7D6B),
    onSecondary = Color.White,
    tertiary = Color(0xFF9A6B00),
    tertiaryContainer = Color(0xFFFFE8B8),
    onTertiaryContainer = Color(0xFF3A2800),
    background = Color(0xFFF7F9FB),
    surface = Color(0xFFF7F9FB),
)

private val DarkColors = darkColorScheme(
    primary = Color(0xFF7FC9EE),
    onPrimary = Color(0xFF00344F),
    primaryContainer = Color(0xFF0B4A6B),
    onPrimaryContainer = Color(0xFFCDE9F7),
    secondary = Color(0xFF8ED4C1),
    onSecondary = Color(0xFF00382D),
    tertiary = Color(0xFFFFC94D),
    tertiaryContainer = Color(0xFF5B4000),
    onTertiaryContainer = Color(0xFFFFE8B8),
)

@Composable
fun MqttLabTheme(content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = if (isSystemInDarkTheme()) DarkColors else LightColors,
        content = content,
    )
}
