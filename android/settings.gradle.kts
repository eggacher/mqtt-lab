pluginManagement {
    repositories {
        google()
        mavenCentral()
        // 国内网络访问 Maven Central 可能被限流，保留阿里云公共镜像作为备用源
        maven { url = uri("https://maven.aliyun.com/repository/public") }
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositories {
        google()
        mavenCentral()
        maven { url = uri("https://maven.aliyun.com/repository/public") }
    }
}

rootProject.name = "MqttLab"
include(":app")
