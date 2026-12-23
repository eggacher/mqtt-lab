// Package interop 是用标准 MQTT 客户端（Eclipse Paho）对我们的 broker 做互通验证的测试。
//
// 这个模块独立于根模块：只有 interop/go.mod 里出现第三方库 paho，
// 根模块 github.com/eggacher/mqtt-lab 仍然只依赖 Go 标准库。
//
// 运行：cd interop && go test -race ./...
package interop

import (
	"fmt"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/eggacher/mqtt-lab/internal/brokerapp"
)

// startBroker 用 mqttd 同一套装配（internal/brokerapp）在测试进程内起一个 broker，
// 监听随机端口，测试结束时优雅关闭。
func startBroker(t *testing.T) string {
	t.Helper()
	app, err := brokerapp.New(brokerapp.Config{
		Addr:           "127.0.0.1:0",
		AllowAnonymous: true,
	})
	if err != nil {
		t.Fatalf("创建 broker 失败: %v", err)
	}
	if err := app.Serve(); err != nil {
		t.Fatalf("启动 broker 失败: %v", err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Errorf("关闭 broker 失败: %v", err)
		}
	})
	return app.Addr()
}

// received 是测试里收集到的 PUBLISH。
type received struct {
	topic   string
	payload []byte
	qos     byte
	retain  bool
	dup     bool
}

// connectPaho 用 Paho 连上 broker，并在测试结束时用正常 DISCONNECT 断开。
func connectPaho(t *testing.T, addr, clientID string, cleanSession bool) paho.Client {
	t.Helper()
	opts := paho.NewClientOptions().
		AddBroker("tcp://" + addr).
		SetClientID(clientID).
		SetCleanSession(cleanSession).
		SetAutoReconnect(false).
		SetConnectTimeout(3 * time.Second).
		SetWriteTimeout(3 * time.Second).
		SetKeepAlive(30 * time.Second)
	c := paho.NewClient(opts)
	tok := c.Connect()
	if !tok.WaitTimeout(3 * time.Second) {
		t.Fatalf("paho 连接 %s 超时", addr)
	}
	if err := tok.Error(); err != nil {
		t.Fatalf("paho 连接 %s 失败: %v", addr, err)
	}
	t.Cleanup(func() {
		if c.IsConnected() {
			c.Disconnect(100)
		}
	})
	return c
}

func waitToken(t *testing.T, what string, tok paho.Token) {
	t.Helper()
	if !tok.WaitTimeout(5 * time.Second) {
		t.Fatalf("%s 超时", what)
	}
	if err := tok.Error(); err != nil {
		t.Fatalf("%s 失败: %v", what, err)
	}
}

// subscribePaho 订阅一个过滤器，把收到的消息送进返回的 channel。
func subscribePaho(t *testing.T, c paho.Client, filter string, qos byte) <-chan received {
	t.Helper()
	ch := make(chan received, 16)
	handler := func(_ paho.Client, m paho.Message) {
		// paho 的 Message 在下一次回调后可能被复用，这里立刻复制 payload
		cp := append([]byte(nil), m.Payload()...)
		select {
		case ch <- received{topic: m.Topic(), payload: cp, qos: m.Qos(), retain: m.Retained(), dup: m.Duplicate()}:
		default:
		}
	}
	tok := c.Subscribe(filter, qos, handler)
	waitToken(t, "SUBSCRIBE "+filter, tok)
	// 确认 SUBACK 授予的 QoS
	subTok, ok := tok.(*paho.SubscribeToken)
	if !ok {
		t.Fatalf("Subscribe token 类型不符: %T", tok)
	}
	for topic, granted := range subTok.Result() {
		if granted == 0x80 {
			t.Fatalf("订阅 %q 被拒绝 (0x80)", topic)
		}
	}
	return ch
}

func recvMsg(t *testing.T, ch <-chan received, timeout time.Duration) received {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(timeout):
		t.Fatalf("等待消息超时（%s）", timeout)
		return received{}
	}
}

func expectNoMsg(t *testing.T, ch <-chan received, timeout time.Duration) {
	t.Helper()
	select {
	case m := <-ch:
		t.Fatalf("不应收到消息，却收到 topic=%q payload=%q", m.topic, m.payload)
	case <-time.After(timeout):
	}
}

// TestPahoQoS0_1_2 验证 Paho 客户端经过我们的 broker 完成 QoS 0/1/2 往返。
func TestPahoQoS0_1_2(t *testing.T) {
	addr := startBroker(t)

	for _, qos := range []byte{0, 1, 2} {
		t.Run(fmt.Sprintf("QoS%d", qos), func(t *testing.T) {
			topic := fmt.Sprintf("interop/qos/%d", qos)
			payload := fmt.Sprintf("hello qos %d", qos)

			sub := connectPaho(t, addr, fmt.Sprintf("paho-sub-q%d", qos), true)
			pub := connectPaho(t, addr, fmt.Sprintf("paho-pub-q%d", qos), true)

			ch := subscribePaho(t, sub, topic, qos)
			waitToken(t, "PUBLISH qos", pub.Publish(topic, qos, false, payload))

			got := recvMsg(t, ch, 5*time.Second)
			if got.topic != topic {
				t.Errorf("topic = %q, want %q", got.topic, topic)
			}
			if string(got.payload) != payload {
				t.Errorf("payload = %q, want %q", got.payload, payload)
			}
			if got.qos != qos {
				t.Errorf("投递 QoS = %d, want %d", got.qos, qos)
			}
			if got.retain {
				t.Errorf("普通投递 RETAIN 应为 false")
			}
			expectNoMsg(t, ch, 200*time.Millisecond)
		})
	}
}

// TestPahoQoSDowngrade 验证订阅 QoS 1、发布 QoS 2 时投递降级为 QoS 1。
func TestPahoQoSDowngrade(t *testing.T) {
	addr := startBroker(t)
	topic := "interop/downgrade"

	sub := connectPaho(t, addr, "paho-sub-downgrade", true)
	pub := connectPaho(t, addr, "paho-pub-downgrade", true)

	ch := subscribePaho(t, sub, topic, 1)
	waitToken(t, "PUBLISH qos2", pub.Publish(topic, 2, false, "downgraded"))

	got := recvMsg(t, ch, 5*time.Second)
	if got.qos != 1 {
		t.Errorf("订阅 QoS 1 收到 QoS 2 发布，投递 QoS 应为 1，得到 %d", got.qos)
	}
	if string(got.payload) != "downgraded" {
		t.Errorf("payload = %q", got.payload)
	}
}

// TestPahoRetain 验证保留消息：新订阅补发 RETAIN=1；空 payload 清除保留。
func TestPahoRetain(t *testing.T) {
	addr := startBroker(t)
	topic := "interop/retain"

	pub := connectPaho(t, addr, "paho-retain-pub", true)
	waitToken(t, "PUBLISH retained", pub.Publish(topic, 1, true, "retained-value"))

	// 新订阅者立即收到保留消息，RETAIN=1
	sub1 := connectPaho(t, addr, "paho-retain-sub1", true)
	ch1 := subscribePaho(t, sub1, topic, 1)
	got := recvMsg(t, ch1, 5*time.Second)
	if !got.retain {
		t.Errorf("新订阅收到的保留消息 RETAIN 应为 true")
	}
	if string(got.payload) != "retained-value" {
		t.Errorf("保留消息 payload = %q, want retained-value", got.payload)
	}
	if got.qos != 1 {
		t.Errorf("保留消息 QoS = %d, want 1", got.qos)
	}
	expectNoMsg(t, ch1, 200*time.Millisecond)

	// 空 payload 的保留发布清除该 topic 的保留消息 [MQTT-3.3.1-10]
	waitToken(t, "PUBLISH clear retained", pub.Publish(topic, 1, true, []byte{}))

	// 清除后新订阅者不应再收到保留消息
	sub2 := connectPaho(t, addr, "paho-retain-sub2", true)
	ch2 := subscribePaho(t, sub2, topic, 1)
	expectNoMsg(t, ch2, 400*time.Millisecond)
}

// TestPahoWildcard 验证 Paho 订阅通配符，以及 $ 开头主题的匹配规则。
func TestPahoWildcard(t *testing.T) {
	addr := startBroker(t)
	pub := connectPaho(t, addr, "paho-wild-pub", true)
	sub := connectPaho(t, addr, "paho-wild-sub", true)

	ch := subscribePaho(t, sub, "interop/wild/+/temp", 0)
	waitToken(t, "PUBLISH match", pub.Publish("interop/wild/room1/temp", 0, false, "21"))
	waitToken(t, "PUBLISH no-match", pub.Publish("interop/wild/room1/temp/extra", 0, false, "should-not-arrive"))
	waitToken(t, "PUBLISH $SYS", pub.Publish("$SYS/interop", 0, false, "hidden"))

	got := recvMsg(t, ch, 5*time.Second)
	if got.topic != "interop/wild/room1/temp" || string(got.payload) != "21" {
		t.Fatalf("通配符匹配到的消息不符: %+v", got)
	}
	expectNoMsg(t, ch, 300*time.Millisecond)

	// '#' 也不匹配 $ 开头的主题 [MQTT-4.7.2-1]
	hash := subscribePaho(t, sub, "#", 0)
	waitToken(t, "PUBLISH normal", pub.Publish("interop/hash/topic", 0, false, "ok"))
	hgot := recvMsg(t, hash, 5*time.Second)
	if hgot.topic != "interop/hash/topic" {
		t.Fatalf("'#' 匹配到的消息不符: %+v", hgot)
	}
	expectNoMsg(t, hash, 300*time.Millisecond)
}
