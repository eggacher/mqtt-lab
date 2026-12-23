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
