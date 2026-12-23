plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

android {
    namespace = "com.eggacher.mqttlab"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.eggacher.mqttlab"
        minSdk = 26
        targetSdk = 36
        versionCode = 1
        versionName = "1.0"
    }

    buildTypes {
        release {
            // HiveMQ MQTT Client 依赖 Netty，release 构建必须带上 app/proguard-rules.pro 里的 keep 规则
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro",
            )
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
    }

    packaging {
        resources {
            // Netty / RxJava 的元数据文件与 Android 打包冲突，按 HiveMQ 文档的建议排除
            excludes += setOf(
                "META-INF/INDEX.LIST",
                "META-INF/io.netty.versions.properties",
                "META-INF/AL2.0",
                "META-INF/LGPL2.1",
            )
        }
    }
}

dependencies {
    // Compose BOM：版本与 compileSdk 36 兼容（更新的 BOM 会要求 compileSdk 37）
    implementation(platform("androidx.compose:compose-bom:2025.12.01"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-graphics")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-core")
    implementation("androidx.activity:activity-compose:1.12.4")
    implementation("androidx.core:core-ktx:1.17.0")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.9.4")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.9.4")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.9.4")

    // MQTT 客户端只用 HiveMQ（纯 Java，支持 Android），协议固定 MQTT 3.1.1
    implementation("com.hivemq:hivemq-mqtt-client:1.4.2")

    // 直播页：预编译 libwebrtc（org.webrtc.* + libjingle_peerconnection_so.so），
    // 采集用包内自带的 Camera2Enumerator / CameraVideoCapturer，不引 CameraX。
    // 旧的 org.webrtc:google-webrtc 已停止维护、不可用。
    implementation("io.getstream:stream-webrtc-android:1.3.10")

    debugImplementation("androidx.compose.ui:ui-tooling")
    debugImplementation("androidx.compose.ui:ui-tooling-preview")
}
