// Package brokerapp 把 mochi-mqtt 服务端、我们的学习用 hooks（eventlog / auth）
// 和 TCP listener 组装成一个可以直接运行的 broker。
//
// cmd/mqttd 与测试（interop、mqttsniff 演示）都用这里的 New 来构造 broker，
// 这样测试验证的就是真实 mqttd 的装配方式，而不是另一份"测试专用"配置。
package brokerapp

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"

	"github.com/eggacher/mqtt-lab/internal/hooks/auth"
	"github.com/eggacher/mqtt-lab/internal/hooks/eventlog"
)

// Config 是 broker 的装配参数，对应 cmd/mqttd 的命令行 flags。
type Config struct {
	// Addr 是 TCP 监听地址，默认 ":1883"。测试里传 "127.0.0.1:0" 拿随机端口。
	Addr string
	// WSAddr 是 WebSocket（MQTT over WebSocket）监听地址，例如 ":8086"。
	// 空字符串表示关闭 WebSocket listener；cmd/mqttd 的 -ws-addr 默认是 ":8086"。
	WSAddr string
	// Debug 开启 eventlog hook：每个协议事件打印一行可读日志。
	Debug bool
	// Trace 在 Debug 基础上打印 payload 十六进制、原始报文等更多细节（会同时打开 Debug）。
	Trace bool
	// AllowAnonymous 对应 -allow-anonymous，默认 true。
	AllowAnonymous bool
	// Users 是 user -> password 表；AuthFile 是 "user:pass" 文本文件路径，二者会合并。
	Users    map[string]string
	AuthFile string

	// EventOut 是 eventlog 的输出目标，默认 os.Stdout。
	EventOut io.Writer
	// MochiLogOut 是 mochi 自身 slog 日志的输出目标，默认 os.Stderr。
	MochiLogOut io.Writer
}

// App 持有组装好的 mochi Server 与 listener。
type App struct {
	Server   *mochi.Server
	Listener *listeners.TCP
	// WSListener 在 WSAddr 非空时非 nil，使用 mochi listeners.NewWebsocket。
	WSListener *listeners.Websocket
	// EventLog 在 Debug=true 时非 nil，方便测试直接检查日志 hook。
	EventLog *eventlog.Hook

	cfg Config
}

// New 创建 mochi 服务端并挂上 hooks、listener（尚未开始 accept）。
func New(cfg Config) (*App, error) {
	if cfg.Addr == "" {
		cfg.Addr = ":1883"
	}
	if cfg.Trace {
		cfg.Debug = true
	}

	// mochi 自己的 slog：默认只打 Warn 以上；-debug 到 Info，-trace 到 Debug
	mochiOut := cfg.MochiLogOut
	if mochiOut == nil {
		mochiOut = os.Stderr
	}
	level := slog.LevelWarn
	switch {
	case cfg.Trace:
		level = slog.LevelDebug
	case cfg.Debug:
		level = slog.LevelInfo
	}
	logger := slog.New(slog.NewTextHandler(mochiOut, &slog.HandlerOptions{Level: level}))

	// 协议按 MQTT 3.1.1 使用：MinimumProtocolVersion=4 会拒绝 3.1（level 3）的客户端，
	// 并回 CONNACK 0x01 [MQTT-3.1.2-2]。（mochi 同时实现了 v5，本项目不使用也不验证 v5。）
	caps := mochi.NewDefaultServerCapabilities()
	caps.MinimumProtocolVersion = 4

	srv := mochi.New(&mochi.Options{
		Logger: logger,
		// mochi 内置每 10 秒刷新一次 $SYS/broker/* 统计（默认 1 秒，太吵）
		SysTopicResendInterval: 10,
		Capabilities:           caps,
	})

	app := &App{Server: srv, cfg: cfg}

	// 注意注册顺序：eventlog 在前、auth 在后。
	// mochi 的 OnConnectAuthenticate / OnACLCheck 会按注册顺序遍历 hook，遇到第一个
	// 返回 true 的就放行；eventlog 固定返回 false（只打日志），把放行决定权留给 auth。
	if cfg.Debug {
		ev := eventlog.New(eventlog.Options{Trace: cfg.Trace, Out: cfg.EventOut})
		if err := srv.AddHook(ev, nil); err != nil {
			return nil, fmt.Errorf("挂载 eventlog hook 失败: %w", err)
		}
		app.EventLog = ev
	}

	authHook := &auth.Hook{}
	if err := srv.AddHook(authHook, &auth.Options{
		AllowAnonymous: cfg.AllowAnonymous,
		Users:          cfg.Users,
		FilePath:       cfg.AuthFile,
	}); err != nil {
		return nil, fmt.Errorf("挂载 auth hook 失败: %w", err)
	}

	tcp := listeners.NewTCP(listeners.Config{ID: "tcp", Address: cfg.Addr})
	if err := srv.AddListener(tcp); err != nil {
		return nil, fmt.Errorf("注册 listener 失败（地址 %s；实际绑定发生在 Serve）: %w", cfg.Addr, err)
	}
	app.Listener = tcp

	// WebSocket listener：让浏览器里的 mqtt.js 能通过 ws:// 连上同一个 broker。
	// mochi 的 listeners/websocket.go 用 http.ServeMux 把 "/" 注册给升级处理器，
	// 所以任意路径（"/"、"/mqtt" 等）都能升级为 WebSocket；MQTT 报文走二进制帧。
	// hooks（eventlog / auth）注册在 Server 上，对 TCP 与 WS 客户端同样生效。
	if cfg.WSAddr != "" {
		// 预检端口能否绑定：mochi 的 Websocket listener 在 Serve 里异步 ListenAndServe，
		// 端口被占用时只会打一行 slog Error，命令行用户很难看懂。这里先试绑一次（:0 跳过），
		// 失败就返回明确的中文错误。
		if _, port, err := net.SplitHostPort(cfg.WSAddr); err != nil || port != "0" {
			ln, err := net.Listen("tcp", cfg.WSAddr)
			if err != nil {
				return nil, fmt.Errorf("WebSocket 端口 %s 无法绑定（可能被占用）：%w；请用 -ws-addr 换端口，或 -ws-addr \"\" 关闭 WebSocket", cfg.WSAddr, err)
			}
			_ = ln.Close()
		}
		ws := listeners.NewWebsocket(listeners.Config{ID: "ws", Address: cfg.WSAddr})
		if err := srv.AddListener(ws); err != nil {
			return nil, fmt.Errorf("注册 WebSocket listener 失败（地址 %s；实际绑定发生在 Serve）: %w", cfg.WSAddr, err)
		}
		app.WSListener = ws
	}
	return app, nil
}

// Addr 返回实际监听地址（"127.0.0.1:0" 时能看到系统分配的端口）。
func (a *App) Addr() string { return a.Listener.Address() }

// WSAddr 返回 WebSocket listener 的地址；未启用时返回空字符串。
// 注意 mochi 的 Websocket listener 只记录配置地址（不支持 ":0" 反查实际端口）。
func (a *App) WSAddr() string {
	if a.WSListener == nil {
		return ""
	}
	return a.WSListener.Address()
}

// Serve 启动 mochi 的 listener 与事件循环（非阻塞，启动完成后返回）。
func (a *App) Serve() error { return a.Server.Serve() }

// Close 优雅关闭 broker：断开所有客户端、停止 listener 与后台事件循环。
func (a *App) Close() error { return a.Server.Close() }
