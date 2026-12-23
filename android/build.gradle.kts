// 顶层构建脚本：只声明插件版本，具体配置在 app/build.gradle.kts。
// AGP 9 自带 Kotlin 支持（built-in Kotlin），因此这里不再单独应用 org.jetbrains.kotlin.android。
plugins {
    id("com.android.application") version "9.0.1" apply false
    id("org.jetbrains.kotlin.plugin.compose") version "2.2.10" apply false
}
