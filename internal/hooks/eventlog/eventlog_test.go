package eventlog_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
	"github.com/mochi-mqtt/server/v2/system"

	"github.com/eggacher/mqtt-lab/internal/brokerapp"
	"github.com/eggacher/mqtt-lab/internal/hooks/eventlog"
)

// TestAllCallbacksEmitEvents 逐个直接调用 hook 的全部回调，确保每个回调都会输出一行日志。
// 这样接口新增回调或某个方法写错时，测试能立刻发现。
func TestAllCallbacksEmitEvents(t *testing.T) {
	var buf bytes.Buffer
	h := eventlog.New(eventlog.Options{Trace: true, Out: &buf})
	if err := h.Init(nil); err != nil {
		t.Fatalf("Init: %v", err)
	}
	cl := &mqtt.Client{ID: "cl-1"}
	cl.Net.Remote = "127.0.0.1:50000"
	cl.State.Keepalive = 30
	cl.Properties.Clean = true

	pk := packets.Packet{
		FixedHeader: packets.FixedHeader{Type: packets.Publish, Qos: 2, Retain: true, Dup: true, Remaining: 10},
		PacketID:    7,
		TopicName:   "demo/t",
		Payload:     []byte("hello"),
	}
	connPkt := packets.Packet{
		FixedHeader:     packets.FixedHeader{Type: packets.Connect},
		ProtocolVersion: 4,
		Connect: packets.ConnectParams{
			Clean:            true,
			Keepalive:        30,
			ClientIdentifier: "cl-1",
			Username:         []byte("alice"),
			UsernameFlag:     true,
			WillFlag:         true,
			WillTopic:        "will/t",
			WillPayload:      []byte("bye"),
			WillQos:          1,
			WillRetain:       true,
		},
	}
	subPkt := packets.Packet{
		FixedHeader: packets.FixedHeader{Type: packets.Subscribe, Qos: 1},
		PacketID:    3,
		Filters:     packets.Subscriptions{{Filter: "demo/+", Qos: 1}},
	}
	unsubPkt := packets.Packet{
		FixedHeader: packets.FixedHeader{Type: packets.Unsubscribe, Qos: 1},
		PacketID:    4,
		Filters:     packets.Subscriptions{{Filter: "demo/+"}},
	}

	h.OnStarted()
	h.OnSysInfoTick(&system.Info{ClientsConnected: 1, MessagesReceived: 2, Subscriptions: 3, Retained: 4})
	h.OnConnectAuthenticate(cl, connPkt)
	h.OnACLCheck(cl, "demo/t", true)
	_ = h.OnConnect(cl, connPkt)
	h.OnSessionEstablish(cl, connPkt)
	h.OnSessionEstablished(cl, connPkt)
	_, _ = h.OnAuthPacket(cl, pk)
	_, _ = h.OnPacketRead(cl, pk)
	_ = h.OnPacketEncode(cl, pk)
	h.OnPacketSent(cl, pk, []byte{0x32, 0x0b, 0x00, 0x06, 'd', 'e', 'm', 'o', '/', 't', 0x00, 0x07, 'h', 'i'})
	h.OnPacketProcessed(cl, pk, nil)
	_ = h.OnSubscribe(cl, subPkt)
	h.OnSubscribed(cl, subPkt, []byte{1})
	h.OnSelectSubscribers(&mqtt.Subscribers{Subscriptions: map[string]packets.Subscription{"c": {Filter: "demo/+", Qos: 1}}}, pk)
	_ = h.OnUnsubscribe(cl, unsubPkt)
	h.OnUnsubscribed(cl, unsubPkt)
	_, _ = h.OnPublish(cl, pk)
	h.OnPublished(cl, pk)
	h.OnPublishDropped(cl, pk)
	h.OnRetainMessage(cl, pk, 1)
	h.OnRetainPublished(cl, pk)
	h.OnQosPublish(cl, pk, time.Now().Unix(), 0)
	h.OnQosComplete(cl, pk)
	h.OnQosDropped(cl, pk)
	h.OnPacketIDExhausted(cl, pk)
	_, _ = h.OnWill(cl, mqtt.Will{TopicName: "will/t", Payload: []byte("bye"), Qos: 1, Retain: true})
	h.OnWillSent(cl, pk)
	h.OnClientExpired(cl)
	h.OnRetainedExpired("demo/old")
	h.OnDisconnect(cl, nil, true)
	h.OnStopped()

	out := buf.String()
	events := []string{
		"event=STARTED",
		"event=SYSINFO",
		"event=AUTH",
		"event=ACL",
		"event=CONNECT",
		"event=SESSION_ESTABLISH ",
		"event=SESSION_ESTABLISHED",
		"event=AUTH_PACKET",
		"event=PACKET_READ",
		"event=PACKET_ENCODE",
		"event=PACKET_SENT",
		"event=PACKET_PROCESSED",
		"event=SUBSCRIBE",
		"event=SUBSCRIBED",
		"event=SELECT_SUBSCRIBERS",
		"event=UNSUBSCRIBE",
		"event=UNSUBSCRIBED",
		"event=PUBLISH_RECV",
		"event=PUBLISHED",
		"event=PUBLISH_DROPPED",
		"event=RETAIN_SET",
		"event=RETAIN_SENT",
		"event=QOS_PUBLISH",
		"event=QOS_COMPLETE",
		"event=QOS_DROPPED",
		"event=PACKET_ID_EXHAUSTED",
		"event=WILL ",
		"event=WILL_SENT",
		"event=CLIENT_EXPIRED",
		"event=RETAIN_EXPIRED",
		"event=DISCONNECT",
		"event=STOPPED",
	}
	for _, ev := range events {
		if !strings.Contains(out, ev) {
			t.Errorf("日志缺少 %q", ev)
		}
	}
	// trace 模式下应包含十六进制原始报文与 packet 字段
	for _, want := range []string{"raw=32 0b", "payload=68 65 6c 6c 6f", "retain=true", "dup=true", "topic=\"demo/t\""} {
		if !strings.Contains(out, want) {
			t.Errorf("trace 日志缺少 %q", want)
		}
	}
}

// TestEventlogIntegrationWithBroker 启动真实 broker（mqttd 同一套装配）并开 -debug，
// 用 Paho 客户端走一遍 CONNECT → SUBSCRIBE → PUBLISH → DISCONNECT，检查事件日志。
func TestEventlogIntegrationWithBroker(t *testing.T) {
	var buf safeBuffer
	app, err := brokerapp.New(brokerapp.Config{
		Addr:           "127.0.0.1:0",
		Debug:          true,
		AllowAnonymous: true,
		EventOut:       &buf,
		MochiLogOut:    &buf,
	})
	if err != nil {
		t.Fatalf("brokerapp.New: %v", err)
	}
	if err := app.Serve(); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if app.EventLog == nil {
		t.Fatal("Debug=true 时 EventLog 不应为 nil")
	}

	addr := app.Addr()
	opts := paho.NewClientOptions().
		AddBroker("tcp://"+addr).
		SetClientID("eventlog-demo").
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetKeepAlive(30*time.Second).
		SetWill("will/eventlog", "bye", 1, true)
	c := paho.NewClient(opts)
	if tok := c.Connect(); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatalf("paho 连接失败: %v", tok.Error())
	}
	if tok := c.Subscribe("eventlog/t", 1, func(_ paho.Client, _ paho.Message) {}); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatalf("订阅失败: %v", tok.Error())
	}
	if tok := c.Publish("eventlog/t", 1, true, "hello-eventlog"); !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatalf("发布失败: %v", tok.Error())
	}
	// 等回调把日志写出来
	waitContains(t, &buf, `event=PUBLISHED`, 2*time.Second)
	c.Disconnect(100)
	waitContains(t, &buf, `event=DISCONNECT client="eventlog-demo"`, 2*time.Second)

	out := buf.String()
	wants := []string{
		"event=STARTED",
		`event=AUTH client="eventlog-demo"`,
		`event=CONNECT client="eventlog-demo"`,
		"clean_session=true",
		"keepalive=30",
		`will=true`,
		`will_topic="will/eventlog"`,
		"will_qos=1",
		"will_retain=true",
		`event=SUBSCRIBE client="eventlog-demo"`,
		`subscriptions=[eventlog/t@qos1]`,
		`event=SUBSCRIBED client="eventlog-demo"`,
		`event=PUBLISH_RECV client="eventlog-demo"`,
		`topic="eventlog/t"`,
		`qos=1`,
		`retain=true`,
		`payload_len=14`,
		`payload=68 65 6c 6c 6f 2d 65 76 65 6e 74 6c 6f 67`,
		`event=PUBLISHED client="eventlog-demo"`,
		`event=RETAIN_SET client="eventlog-demo"`,
		`event=QOS_PUBLISH`,
		`event=QOS_COMPLETE`,
		`event=PACKET_READ`,
		`event=PACKET_SENT`,
		`event=DISCONNECT client="eventlog-demo"`,
	}
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("broker 事件日志缺少 %q\n完整日志:\n%s", w, out)
		}
	}
	if strings.Contains(out, "raw=") {
		t.Error("未开 trace 时不应打印 raw 十六进制")
	}
}

// TestDisconnectReportsPublishedWill 验证 mochi 的 sendLWT 把 Will.Flag 清 0 后，
// DISCONNECT 事件仍然能正确报告 will=true（由 OnWill 打标记、OnDisconnect 消费）。
func TestDisconnectReportsPublishedWill(t *testing.T) {
	var buf bytes.Buffer
	h := eventlog.New(eventlog.Options{Out: &buf})
	if err := h.Init(nil); err != nil {
		t.Fatalf("Init: %v", err)
	}
	cl := &mqtt.Client{ID: "will-client"}
	will := mqtt.Will{TopicName: "lab/will", Payload: []byte("bye"), Qos: 1}
	if _, err := h.OnWill(cl, will); err != nil {
		t.Fatalf("OnWill: %v", err)
	}
	h.OnWillSent(cl, packets.Packet{
		FixedHeader: packets.FixedHeader{Type: packets.Publish, Qos: 1},
		TopicName:   "lab/will",
		Payload:     []byte("bye"),
	})
	// 模拟 mochi sendLWT 已把 Will.Flag 清 0 之后再触发 OnDisconnect。
	cl.Properties.Will.Flag = 0
	h.OnDisconnect(cl, errors.New("EOF"), true)
	if !strings.Contains(buf.String(), `event=DISCONNECT client="will-client" error="EOF" expire=true clean_session=false will=true`) {
		t.Fatalf("已发布遗嘱的 DISCONNECT 应报告 will=true，实际日志:\n%s", buf.String())
	}

	// 没有新的 OnWill 时，下一次 DISCONNECT 应回到 will=false。
	h.OnDisconnect(cl, nil, true)
	if !strings.Contains(buf.String(), `event=DISCONNECT client="will-client" error="" expire=true clean_session=false will=false`) {
		t.Fatalf("未发布遗嘱的 DISCONNECT 应报告 will=false，实际日志:\n%s", buf.String())
	}
}

// safeBuffer 是并发安全的 bytes.Buffer（eventlog 在 broker goroutine 里写，测试里读）。
type safeBuffer struct {
	mu  chan struct{} // 用容量 1 的 channel 当互斥锁，零值不可用，需要构造
	buf bytes.Buffer
}

func (b *safeBuffer) lock() {
	if b.mu == nil {
		b.mu = make(chan struct{}, 1)
	}
	b.mu <- struct{}{}
}
func (b *safeBuffer) unlock() { <-b.mu }

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.lock()
	defer b.unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.lock()
	defer b.unlock()
	return b.buf.String()
}

func waitContains(t *testing.T, buf *safeBuffer, sub string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), sub) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待日志出现 %q 超时\n当前日志:\n%s", sub, buf.String())
}
