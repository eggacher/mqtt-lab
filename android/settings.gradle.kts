pluginManagement {
    repositories {
        // 阿里云公共镜像放在最前：Gradle 只在上游仓库返回 404 时才会尝试下一个仓库，
        // 放在 google()/mavenCentral() 之后无法兜底网络超时/被墙，因此优先走镜像。
        maven { url = uri("https://maven.aliyun.com/repository/public") }
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositories {
        // 同上：镜像优先，未命中（404）时再回落到 google()/mavenCentral()
        maven { url = uri("https://maven.aliyun.com/repository/public") }
        google()
        mavenCentral()
    }
}

rootProject.name = "MqttLab"
include(":app")
