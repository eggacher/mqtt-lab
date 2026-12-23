package main

import (
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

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
