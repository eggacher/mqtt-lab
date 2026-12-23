// Command mqttd 是基于 mochi-mqtt 的 MQTT 3.1.1 broker 入口。
//
// 我们的 broker = mochi-mqtt 框架（协议核心） + 学习用 hooks（eventlog/auth）。
// 常用示例：
//
//	mqttd -addr :1883 -debug
//	mqttd -addr :1883 -ws-addr :8086 -debug
//	mqttd -addr :1883 -allow-anonymous=false -auth-file users.txt
//	mqttd -addr :1883 -debug -trace
//	mqttd -addr :1883 -ws-addr "" -debug   # 关闭 WebSocket 监听
//
// 关于 mochi-mqtt：MIT License，Copyright (c) 2023 Mochi-MQTT Organisation /
// 2019, 2022, 2023 Jonathan Blake (mochi-co)，详见 README.md 的许可证说明。
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/eggacher/mqtt-lab/internal/brokerapp"
)

func main() {
	addr := flag.String("addr", ":1883", "TCP 监听地址")
	wsAddr := flag.String("ws-addr", ":8086", "WebSocket 监听地址（MQTT over WebSocket，供浏览器 mqtt.js 连接；空字符串表示关闭）")
	debug := flag.Bool("debug", false, "开启学习用事件日志（每个协议事件一行，由 internal/hooks/eventlog 输出）")
	trace := flag.Bool("trace", false, "在 -debug 基础上打印更长的 payload 十六进制、原始报文等细节")
	allowAnonymous := flag.Bool("allow-anonymous", true, "是否允许不带用户名的连接")
	authFile := flag.String("auth-file", "", "用户文件路径，每行 user:pass（# 开头为注释）")

	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "mqttd 不接受位置参数: %v\n", flag.Args())
		flag.Usage()
		os.Exit(2)
	}

	app, err := brokerapp.New(brokerapp.Config{
		Addr:           *addr,
		WSAddr:         *wsAddr,
		Debug:          *debug,
		Trace:          *trace,
		AllowAnonymous: *allowAnonymous,
		AuthFile:       *authFile,
		EventOut:       os.Stdout,
		MochiLogOut:    os.Stderr,
	})
	if err != nil {
		log.Fatalf("mqttd 启动失败: %v", err)
	}

	if err := app.Serve(); err != nil {
		log.Fatalf("mqttd 启动失败: %v", err)
	}
	log.Printf("mqttd 正在监听 %s（协议 MQTT 3.1.1 / mochi-mqtt %s）", app.Addr(), mochiVersion())
	if app.WSListener != nil {
		wsHint := *wsAddr
		if strings.HasPrefix(wsHint, ":") {
			wsHint = "<主机>" + wsHint
		}
		log.Printf("WebSocket 监听 %s（ws://%s/，路径任意，网页端默认用 ws://<主机>:8086）", app.WSAddr(), wsHint)
	} else {
		log.Printf("WebSocket 监听已关闭（-ws-addr 为空）")
	}
	log.Printf("配置: allow-anonymous=%t auth-file=%q debug=%t trace=%t", *allowAnonymous, *authFile, *debug, *trace)
	log.Printf("提示: 手机 App 把 broker 地址填成 127.0.0.1:1883 前，先执行 adb reverse tcp:1883 tcp:1883")

	// SIGTERM / SIGINT：优雅关闭（断开所有连接；mochi 关闭时不会发遗嘱）
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, os.Interrupt)
	<-sigCh
	log.Printf("收到退出信号，开始优雅关闭……")

	done := make(chan struct{})
	go func() {
		if err := app.Close(); err != nil {
			log.Printf("关闭时出现错误: %v", err)
		}
		close(done)
	}()
	select {
	case <-done:
		log.Printf("mqttd 已停止")
	case <-time.After(5 * time.Second):
		log.Printf("优雅关闭超过 5 秒，强制退出")
	}
}

// mochiVersion 从 Go 构建信息里读取 mochi-mqtt 的实际依赖版本，避免在日志里硬编码版本号。
// 读不到时返回 "unknown"（例如使用 -buildmode 剥离了模块信息）。
func mochiVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, dep := range info.Deps {
		if dep.Path != "github.com/mochi-mqtt/server/v2" {
			continue
		}
		if dep.Replace != nil {
			if dep.Replace.Version != "" {
				return dep.Replace.Version
			}
			return dep.Replace.Path
		}
		if dep.Version != "" {
			return dep.Version
		}
	}
	return "unknown"
}
