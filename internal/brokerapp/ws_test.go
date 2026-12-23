package brokerapp

import (
	"bytes"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

// freeTCPAddr 先让系统挑一个空闲端口再释放，给 mochi 的 Websocket listener 用。
// listeners.Websocket 的 Address() 只返回配置地址，不支持 ":0" 反查实际端口。
func freeTCPAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("选择空闲端口: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("关闭临时 listener: %v", err)
	}
	return addr
}

// waitPort 等 listener 真正开始 accept（mochi 的 Serve 在 goroutine 里异步启动）。
func waitPort(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 %s 开始监听超时: %v", addr, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestWebsocketPahoPubSub 验证 mochi listeners.NewWebsocket 装配出的 WS listener 可用：
// Paho 通过 ws:// 连接、订阅、发布，另一条 WS 连接收到消息；同时确认 hooks（eventlog）
// 对 WebSocket 客户端同样生效（能看到 CONNECT / SUBSCRIBE / PUBLISH 事件）。
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestWebsocketPahoPubSub(t *testing.T) {
	wsAddr := freeTCPAddr(t)
	var events syncBuffer
	app := startApp(t, Config{
		Addr:           "127.0.0.1:0",
		WSAddr:         wsAddr,
		AllowAnonymous: true,
		Debug:          true,
		EventOut:       &events,
	})
	if app.WSAddr() != wsAddr {
		t.Fatalf("WSAddr() = %q，期望 %q", app.WSAddr(), wsAddr)
	}
	waitPort(t, wsAddr)

	// mochi 的 ws listener 把 "/" 注册到 http.ServeMux，任意路径都可升级；
	// 网页端默认不带路径，这里用 /mqtt 验证带路径也能连。
	url := "ws://" + wsAddr + "/mqtt"
	opts := paho.NewClientOptions().
		AddBroker(url).
		SetClientID("ws-sub-test").
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectTimeout(3 * time.Second).
		SetWriteTimeout(3 * time.Second).
		SetKeepAlive(30 * time.Second)
	sub := paho.NewClient(opts)
	tok := sub.Connect()
	if !tok.WaitTimeout(3 * time.Second) {
		t.Fatalf("paho 以 %s 连接超时", url)
	}
	if err := tok.Error(); err != nil {
		t.Fatalf("paho 以 %s 连接失败: %v\neventlog:\n%s", url, err, events.String())
	}
	t.Cleanup(func() {
		if sub.IsConnected() {
			sub.Disconnect(100)
		}
	})

	received := make(chan paho.Message, 1)
	subTok := sub.Subscribe("webrtc/phone/event", 1, func(_ paho.Client, m paho.Message) {
		select {
		case received <- m:
		default:
		}
	})
	if !subTok.WaitTimeout(3 * time.Second) {
		t.Fatal("SUBSCRIBE 超时")
	}
	if err := subTok.Error(); err != nil {
		t.Fatalf("SUBSCRIBE 失败: %v", err)
	}

	pubOpts := paho.NewClientOptions().
		AddBroker(url).
		SetClientID("ws-pub-test").
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectTimeout(3 * time.Second).
		SetWriteTimeout(3 * time.Second).
		SetKeepAlive(30 * time.Second)
	pub := paho.NewClient(pubOpts)
	tok = pub.Connect()
	if !tok.WaitTimeout(3 * time.Second) {
		t.Fatal("发布者连接超时")
	}
	if err := tok.Error(); err != nil {
		t.Fatalf("发布者连接失败: %v", err)
	}
	t.Cleanup(func() {
		if pub.IsConnected() {
			pub.Disconnect(100)
		}
	})

	payload := `{"v":1,"type":"bye","from":"viewer-1","to":"phone","reason":"test"}`
	pubTok := pub.Publish("webrtc/phone/event", 1, false, payload)
	if !pubTok.WaitTimeout(3 * time.Second) {
		t.Fatal("PUBLISH 超时")
	}
	if err := pubTok.Error(); err != nil {
		t.Fatalf("PUBLISH 失败: %v", err)
	}

	select {
	case m := <-received:
		if m.Topic() != "webrtc/phone/event" {
			t.Fatalf("收到 topic = %q，期望 webrtc/phone/event", m.Topic())
		}
		if string(m.Payload()) != payload {
			t.Fatalf("收到 payload = %q，期望 %q", m.Payload(), payload)
		}
		if m.Qos() != 1 {
			t.Fatalf("收到 qos = %d，期望 1", m.Qos())
		}
		if m.Retained() {
			t.Fatal("信令消息应为 retain=false")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 WebSocket 客户端之间的消息超时")
	}

	// eventlog 对 WS 客户端同样生效：至少能看到 CONNECT / SUBSCRIBE / PUBLISH 事件，
	// 且 client_id 是浏览器/WS 客户端那条连接。
	deadline := time.Now().Add(2 * time.Second)
	for {
		logs := events.String()
		if strings.Contains(logs, `event=CONNECT client="ws-sub-test"`) &&
			strings.Contains(logs, `event=SUBSCRIBE client="ws-sub-test"`) &&
			strings.Contains(logs, `event=PUBLISH_RECV client="ws-pub-test"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("eventlog 未记录 WS 客户端事件，当前日志:\n%s", logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestWebsocketAddrInUseReturnsClearError 验证 WS 端口被占用时 New 返回清楚的中文错误，
// 而不是等到 Serve 后只在 mochi 的 slog 里打一行 Error。
func TestWebsocketAddrInUseReturnsClearError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占位 listener: %v", err)
	}
	defer ln.Close()
	wsAddr := ln.Addr().String()

	app, err := New(Config{
		Addr:           "127.0.0.1:0",
		WSAddr:         wsAddr,
		AllowAnonymous: true,
	})
	if err == nil {
		if app != nil && app.WSListener != nil {
			t.Fatal("WS 端口被占用时 New 不应成功")
		}
		t.Fatal("WS 端口被占用时 New 应返回错误，实际为 nil")
	}
	if app != nil {
		t.Fatalf("New 失败时 app 应为 nil，实际为 %+v", app)
	}
	msg := err.Error()
	if !strings.Contains(msg, "WebSocket 端口 "+wsAddr+" 无法绑定（可能被占用）") {
		t.Fatalf("错误信息未包含中文绑定失败说明: %q", msg)
	}
	if !strings.Contains(msg, `请用 -ws-addr 换端口，或 -ws-addr "" 关闭 WebSocket`) {
		t.Fatalf("错误信息未包含处理建议: %q", msg)
	}
}
