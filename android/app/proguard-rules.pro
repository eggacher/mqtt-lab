# HiveMQ MQTT Client 官方文档建议的 Android keep 规则：
# 客户端内部大量使用反射/泛型构建器（Netty、RxJava、Dagger 运行时），release 混淆时必须保留。
-keepclassmembernames class io.netty.** {
    *;
}
-keepclassmembernames class com.hivemq.** {
    *;
}
-keep class com.hivemq.client.** { *; }
-keep class io.netty.** { *; }
-keep class io.reactivex.** { *; }
-keep class org.reactivestreams.** { *; }

# WebRTC（io.getstream:stream-webrtc-android）：org.webrtc.* 通过 JNI 反射调用，
# 方法名/字段名不能混淆（AAR 自带同样的 consumer 规则，这里显式写一份保证可见）。
-keep class org.webrtc.** { *; }
-dontwarn org.webrtc.**

-dontwarn io.netty.**
-dontwarn com.hivemq.**
-dontwarn org.slf4j.**
-dontwarn org.jctools.**
-dontwarn dagger.**
-dontwarn javax.annotation.**
-dontwarn java.lang.management.**
-dontwarn sun.misc.**

# 保留泛型签名与注解，HiveMQ 的 Fluent Builder 依赖它做类型推断
-keepattributes Signature,*Annotation*,InnerClasses,EnclosingMethod
