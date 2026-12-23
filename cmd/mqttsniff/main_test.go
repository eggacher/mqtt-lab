package main

import (
	"bytes"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	labmqtt "github.com/eggacher/mqtt-lab/broker/mqtt"
	"github.com/eggacher/mqtt-lab/internal/brokerapp"
)

// safeBuffer 是并发安全的日志缓冲：proxy 的多个 goroutine 会同时写，测试同时读。
type safeBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestSniffProxyPrintsPackets 起真实 broker + mqttsniff 代理，用 Paho 走一遍
// CONNECT → SUBSCRIBE → PUBLISH → PUBACK → DISCONNECT，
// 验证代理把两个方向的报文都完整、按序、按字段打印出来。
func TestSniffProxyPrintsPackets(t *testing.T) {
	app, err := brokerapp.New(brokerapp.Config{
		Addr:           "127.0.0.1:0",
		AllowAnonymous: true,
		EventOut:       io.Discard,
		MochiLogOut:    io.Discard,
	})
	if err != nil {
		t.Fatalf("brokerapp.New: %v", err)
	}
	if err := app.Serve(); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	var buf safeBuffer
	p := &proxy{
		upstream: app.Addr(),
		hex:      true,
		logger:   log.New(&buf, "", 0),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	go p.Serve(ln) //nolint:errcheck // listener 关闭时 Serve 返回
	t.Cleanup(func() { ln.Close() })

	opts := paho.NewClientOptions().
		AddBroker("tcp://" + ln.Addr().String()).
		SetClientID("sniff-demo").
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetKeepAlive(30 * time.Second)
	c := paho.NewClient(opts)
	if tok := c.Connect(); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatalf("paho 连接代理失败: %v", tok.Error())
	}
	msgs := make(chan string, 4)
	if tok := c.Subscribe("sniff/demo", 1, func(_ paho.Client, m paho.Message) {
		msgs <- string(m.Payload())
	}); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatalf("订阅失败: %v", tok.Error())
	}
	if tok := c.Publish("sniff/demo", 1, false, "hello-sniff"); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatalf("发布失败: %v", tok.Error())
	}
	select {
	case m := <-msgs:
		if m != "hello-sniff" {
			t.Fatalf("收到消息 = %q", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待消息超时")
	}
	c.Disconnect(100)

	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(buf.String(), "C->B DISCONNECT") {
		if time.Now().After(deadline) {
			t.Fatalf("等待代理打印 DISCONNECT 超时，当前日志:\n%s", buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	out := buf.String()

	// 每个方向、每种关键报文都要出现，并且方向标注正确
	wants := []string{
		"C->B CONNECT flags=0x0",
		`client_id="sniff-demo"`,
		"B->C CONNACK flags=0x0",
		"return_code=0x00(accepted)",
		"C->B SUBSCRIBE flags=0x2",
		"subscriptions=[sniff/demo@qos1]",
		"B->C SUBACK flags=0x0",
		"return_codes=[1]",
		`C->B PUBLISH flags=0x2`,
		`topic="sniff/demo"`,
		`dup=false qos=1 retain=false`,
		`payload=68 65 6c 6c 6f 2d 73 6e 69 66 66`,
		`B->C PUBLISH flags=0x2`,
		"C->B PUBACK flags=0x0",
		"B->C PUBACK flags=0x0",
		"C->B DISCONNECT flags=0x0",
		// -hex 模式下额外打印原始字节（CONNECT 首字节 0x10，剩余长度 0x16 左右）
		"C->B raw[",
		"B->C raw[",
	}
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("代理日志缺少 %q\n完整日志:\n%s", w, out)
		}
	}
	t.Logf("mqttsniff 抓到的报文流：\n%s", out)
}

// TestSniffProxyWithoutHex 验证不带 -hex 时不打印 raw 十六进制。
func TestSniffProxyWithoutHex(t *testing.T) {
	var buf safeBuffer
	app, err := brokerapp.New(brokerapp.Config{Addr: "127.0.0.1:0", AllowAnonymous: true, EventOut: io.Discard, MochiLogOut: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Serve(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	p := &proxy{upstream: app.Addr(), hex: false, logger: log.New(&buf, "", 0)}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go p.Serve(ln) //nolint:errcheck
	t.Cleanup(func() { ln.Close() })

	// 直接手工写一个 CONNECT 再关闭，验证代理转发与打印
	conn, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	connect := []byte{0x10, 0x0e, 0x00, 0x04, 'M', 'Q', 'T', 'T', 0x04, 0x02, 0x00, 0x0a, 0x00, 0x02, 'c', '1'}
	conn.Write(connect)
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	ack := make([]byte, 4)
	if _, err := io.ReadFull(conn, ack); err != nil {
		t.Fatalf("通过代理读取 CONNACK 失败: %v", err)
	}
	if ack[0] != 0x20 || ack[1] != 0x02 || ack[2] != 0x00 || ack[3] != 0x00 {
		t.Fatalf("CONNACK 不符: % X", ack)
	}
	conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(buf.String(), "B->C CONNACK") {
		if time.Now().After(deadline) {
			t.Fatalf("等待代理日志超时:\n%s", buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	out := buf.String()
	if !strings.Contains(out, "C->B CONNECT") || !strings.Contains(out, `client_id="c1"`) {
		t.Errorf("代理未打印 CONNECT:\n%s", out)
	}
	if strings.Contains(out, "raw[") {
		t.Errorf("未开 -hex 时不应打印原始字节:\n%s", out)
	}
}

// TestSniffProxyPassthroughOnDecodeError 验证：当 mqttsniff 自己的解码器拒绝某个报文时
// （我们的 SUBSCRIBE filter 校验比 mochi 严格，a/#/b 会被我们判为畸形），
// 代理不会断开连接，而是先原样转发已读字节，再把两个方向切换为 io.Copy 透传。
// 因此客户端仍能收到 broker 的真实响应：SUBACK 失败码 0x80（90 03 00 01 80）。
func TestSniffProxyPassthroughOnDecodeError(t *testing.T) {
	app, err := brokerapp.New(brokerapp.Config{
		Addr:           "127.0.0.1:0",
		AllowAnonymous: true,
		EventOut:       io.Discard,
		MochiLogOut:    io.Discard,
	})
	if err != nil {
		t.Fatalf("brokerapp.New: %v", err)
	}
	if err := app.Serve(); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	var buf safeBuffer
	p := &proxy{
		upstream: app.Addr(),
		hex:      true,
		logger:   log.New(&buf, "", 0),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	go p.Serve(ln) //nolint:errcheck // listener 关闭时 Serve 返回
	t.Cleanup(func() { ln.Close() })

	conn, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))

	// 1. 正常 CONNECT → 经代理收到 CONNACK
	connect := labmqtt.NewConnect("sniff-bad-filter")
	connect.KeepAlive = 30
	rawConnect, err := connect.Encode()
	if err != nil {
		t.Fatalf("Encode CONNECT: %v", err)
	}
	if _, err := conn.Write(rawConnect); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	ackPkt, _, err := labmqtt.ReadPacket(conn)
	if err != nil {
		t.Fatalf("读取 CONNACK 失败: %v", err)
	}
	ack, ok := ackPkt.(*labmqtt.Connack)
	if !ok || ack.ReturnCode != labmqtt.ConnackAccepted {
		t.Fatalf("CONNACK 不符: %v", ackPkt)
	}

	// 2. 手写一个非法 SUBSCRIBE（filter = "a/#/b"）：我们的 Encode 会拒绝，所以直接写原始字节
	//    82 0a | 00 01 | 00 05 "a/#/b" | 00
	badSubscribe := []byte{0x82, 0x0a, 0x00, 0x01, 0x00, 0x05, 'a', '/', '#', '/', 'b', 0x00}
	if _, err := conn.Write(badSubscribe); err != nil {
		t.Fatalf("write SUBSCRIBE: %v", err)
	}

	// 3. 关键断言：客户端应收到 mochi 的 SUBACK 0x80，而不是连接被 mqttsniff 断开
	got := make([]byte, 5)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("读取 SUBACK 失败（连接被断开？）: %v", err)
	}
	want := []byte{0x90, 0x03, 0x00, 0x01, 0x80}
	if !bytes.Equal(got, want) {
		t.Fatalf("SUBACK = % X，期望 % X", got, want)
	}

	// 4. 透传仍然可用：连接保持打开，PINGREQ → PINGRESP 正常
	if _, err := conn.Write([]byte{0xc0, 0x00}); err != nil {
		t.Fatalf("write PINGREQ: %v", err)
	}
	pong := make([]byte, 2)
	if _, err := io.ReadFull(conn, pong); err != nil {
		t.Fatalf("透传模式下读取 PINGRESP 失败: %v", err)
	}
	if !bytes.Equal(pong, []byte{0xd0, 0x00}) {
		t.Fatalf("PINGRESP = % X，期望 D0 00", pong)
	}

	// 正常 DISCONNECT 后关闭
	_, _ = conn.Write([]byte{0xe0, 0x00})
	conn.Close()

	// 5. 代理日志应记录"无法解析...转为透传"，并且有方向切换到了 io.Copy
	deadline := time.Now().Add(3 * time.Second)
	for {
		out := buf.String()
		if strings.Contains(out, "无法解析") && strings.Contains(out, "转为透传") &&
			strings.Contains(out, "io.Copy") && strings.Contains(out, "代理结束") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待代理透传日志超时，当前日志:\n%s", out)
		}
		time.Sleep(10 * time.Millisecond)
	}
	out := buf.String()
	if !strings.Contains(out, "C->B 无法解析:") {
		t.Errorf("日志应记录 C->B 方向解码失败，当前:\n%s", out)
	}
	// 解码失败时已读出的原始 SUBSCRIBE 字节应先被原样转发（-hex 日志里能看到 82 0a ...）
	if !strings.Contains(out, "raw[12]=82 0a 00 01 00 05 61 2f 23 2f 62 00") {
		t.Errorf("日志应显示被原样转发的 SUBSCRIBE 原始字节，当前:\n%s", out)
	}
}
