// Command mqttc 是基于 Eclipse Paho 的 MQTT 3.1.1 命令行客户端。
//
// 为什么客户端用 paho：broker 已经交给 mochi-mqtt 框架，客户端也没必要重复造轮子；
// 但 topic/filter 的本地校验仍然复用我们自己的 broker/mqtt 包，和 broker 侧保持同一套规则。
//
// 用法:
//
//	mqttc sub -h HOST:PORT -t FILTER -q 0|1|2 [-v] [-i CLIENTID]
//	mqttc pub -h HOST:PORT -t TOPIC -m PAYLOAD -q 0|1|2 [-r] [-i CLIENTID]
//	          [-will-topic T -will-payload P [-will-qos Q] [-will-retain]]
//
// 两个子命令都支持 -u/-P 用户名密码、-debug 打印 paho 内部日志。
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	labmqtt "github.com/eggacher/mqtt-lab/broker/mqtt"
)

const (
	connectTimeout = 10 * time.Second
	actionTimeout  = 10 * time.Second
)

func usage() {
	fmt.Fprintf(os.Stderr, `mqttc - MQTT 3.1.1 命令行客户端（基于 Eclipse Paho）

用法:
  mqttc pub -h HOST:PORT -t TOPIC -m PAYLOAD -q 0|1|2 [-r] [-i CLIENTID]
            [-will-topic T -will-payload P [-will-qos 0|1|2] [-will-retain]]
            [-u USERNAME -P PASSWORD] [-debug]
  mqttc sub -h HOST:PORT -t FILTER -q 0|1|2 [-v] [-i CLIENTID]
            [-u USERNAME -P PASSWORD] [-debug]

示例:
  mqttc sub -h 127.0.0.1:1883 -t 'demo/#' -q 1 -v
  mqttc pub -h 127.0.0.1:1883 -t demo/hello -m 'hello mqtt' -q 1
`)
}

func main() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "pub":
		os.Exit(runPub(os.Args[2:]))
	case "sub":
		os.Exit(runSub(os.Args[2:]))
	case "-h", "--help", "help":
		usage()
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func randomClientID(prefix string) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return prefix + "-fallback"
	}
	return prefix + "-" + hex.EncodeToString(b[:])
}

// commonFlags 是两个子命令共用的连接参数。
type commonFlags struct {
	host     *string
	clientID *string
	username *string
	password *string
	debug    *bool
}

func addCommonFlags(fs *flag.FlagSet) *commonFlags {
	return &commonFlags{
		host:     fs.String("h", "127.0.0.1:1883", "broker 地址 HOST:PORT"),
		clientID: fs.String("i", "", "ClientId（默认随机生成）"),
		username: fs.String("u", "", "用户名（可选）"),
		password: fs.String("P", "", "密码（可选）"),
		debug:    fs.Bool("debug", false, "打印 paho 客户端内部调试日志"),
	}
}

// newPahoClient 构造并连接一个 paho 客户端；返回已连接的 client。
func newPahoClient(cf *commonFlags, willTopic, willPayload string, willQoS byte, willRetain bool, prefix string) (paho.Client, error) {
	clientID := *cf.clientID
	if clientID == "" {
		clientID = randomClientID(prefix)
	}
	if *cf.debug {
		// paho 的调试日志是包级变量，打开后能看到报文收发细节
		paho.DEBUG = log.New(os.Stderr, "[paho] ", log.Ltime|log.Lmicroseconds)
	}

	opts := paho.NewClientOptions().
		AddBroker("tcp://" + *cf.host).
		SetClientID(clientID).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectTimeout(connectTimeout).
		SetWriteTimeout(connectTimeout).
		SetKeepAlive(30 * time.Second)
	if *cf.username != "" {
		opts.SetUsername(*cf.username)
		if *cf.password != "" {
			opts.SetPassword(*cf.password)
		}
	}
	if willTopic != "" {
		opts.SetWill(willTopic, willPayload, willQoS, willRetain)
	}

	c := paho.NewClient(opts)
	tok := c.Connect()
	if !tok.WaitTimeout(connectTimeout) {
		return nil, fmt.Errorf("连接 %s 超时", *cf.host)
	}
	if err := tok.Error(); err != nil {
		return nil, fmt.Errorf("连接 %s 失败: %w", *cf.host, err)
	}
	return c, nil
}

// runPub 实现 `mqttc pub`：发布消息，QoS 1/2 会等待 broker 的最终确认后退出。
func runPub(args []string) int {
	fs := flag.NewFlagSet("pub", flag.ContinueOnError)
	cf := addCommonFlags(fs)
	topic := fs.String("t", "", "发布主题（不能含通配符）")
	message := fs.String("m", "", "消息 payload")
	qos := fs.Int("q", 0, "QoS 0|1|2")
	retain := fs.Bool("r", false, "设置 RETAIN 标志（空 payload 表示清除保留消息）")
	willTopic := fs.String("will-topic", "", "遗嘱主题（需同时给 -will-payload）")
	willPayload := fs.String("will-payload", "", "遗嘱 payload")
	willQoS := fs.Int("will-qos", 0, "遗嘱 QoS 0|1|2")
	willRetain := fs.Bool("will-retain", false, "遗嘱是否保留")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *topic == "" {
		fmt.Fprintln(os.Stderr, "mqttc pub: 必须指定 -t TOPIC")
		return 2
	}
	if *qos < 0 || *qos > 2 {
		fmt.Fprintln(os.Stderr, "mqttc pub: -q 只能是 0/1/2")
		return 2
	}
	if *willQoS < 0 || *willQoS > 2 {
		fmt.Fprintln(os.Stderr, "mqttc pub: -will-qos 只能是 0/1/2")
		return 2
	}
	if (*willTopic == "") != (*willPayload == "") {
		fmt.Fprintln(os.Stderr, "mqttc pub: -will-topic 与 -will-payload 必须同时指定")
		return 2
	}
	// 复用我们自己的校验器：topic 不能为空、不能含通配符 [MQTT-3.3.2-1/2]
	if err := labmqtt.ValidateTopicName(*topic); err != nil {
		fmt.Fprintf(os.Stderr, "mqttc pub: 非法 topic: %v\n", err)
		return 2
	}
	if *willTopic != "" {
		if err := labmqtt.ValidateTopicName(*willTopic); err != nil {
			fmt.Fprintf(os.Stderr, "mqttc pub: 非法 will topic: %v\n", err)
			return 2
		}
	}

	c, err := newPahoClient(cf, *willTopic, *willPayload, byte(*willQoS), *willRetain, "mqttc-pub")
	if err != nil {
		fmt.Fprintln(os.Stderr, "mqttc pub:", err)
		return 1
	}
	defer c.Disconnect(100)

	// Publish 返回的 token 对 QoS 1 会在收到 PUBACK 后完成，QoS 2 在 PUBREC/PUBREL/PUBCOMP 走完后完成
	tok := c.Publish(*topic, byte(*qos), *retain, *message)
	if !tok.WaitTimeout(actionTimeout) {
		fmt.Fprintln(os.Stderr, "mqttc pub: 等待发布确认超时")
		return 1
	}
	if err := tok.Error(); err != nil {
		fmt.Fprintln(os.Stderr, "mqttc pub: 发布失败:", err)
		return 1
	}
	c.Disconnect(100)
	fmt.Fprintf(os.Stderr, "mqttc pub: 已发布 topic=%q qos=%d retain=%t payload_len=%d\n", *topic, *qos, *retain, len(*message))
	return 0
}

// verboseMessage 是 -v 模式输出的 JSON 结构，字段顺序固定便于阅读与 grep。
type verboseMessage struct {
	Topic    string `json:"topic"`
	QoS      byte   `json:"qos"`
	Retain   bool   `json:"retain"`
	Dup      bool   `json:"dup"`
	PacketID uint16 `json:"packet_id"`
	Payload  string `json:"payload"`
	Bytes    int    `json:"bytes"`
}

func printMessage(verbose bool, m paho.Message) {
	if !verbose {
		fmt.Println(string(m.Payload()))
		return
	}
	out := verboseMessage{
		Topic:    m.Topic(),
		QoS:      m.Qos(),
		Retain:   m.Retained(),
		Dup:      m.Duplicate(),
		PacketID: m.MessageID(),
		Payload:  string(m.Payload()),
		Bytes:    len(m.Payload()),
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
}

// runSub 实现 `mqttc sub`：订阅并持续打印收到的消息，直到 Ctrl-C。
func runSub(args []string) int {
	fs := flag.NewFlagSet("sub", flag.ContinueOnError)
	cf := addCommonFlags(fs)
	filter := fs.String("t", "", "订阅主题过滤器（支持 + 与 #）")
	qos := fs.Int("q", 0, "请求 QoS 0|1|2")
	verbose := fs.Bool("v", false, "以 JSON 打印 topic/qos/retain/dup/packet id/payload")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *filter == "" {
		fmt.Fprintln(os.Stderr, "mqttc sub: 必须指定 -t FILTER")
		return 2
	}
	if *qos < 0 || *qos > 2 {
		fmt.Fprintln(os.Stderr, "mqttc sub: -q 只能是 0/1/2")
		return 2
	}
	// 复用我们自己的过滤器校验 [MQTT-4.7.3]
	if err := labmqtt.ValidateTopicFilter(*filter); err != nil {
		fmt.Fprintf(os.Stderr, "mqttc sub: 非法 topic filter: %v\n", err)
		return 2
	}

	c, err := newPahoClient(cf, "", "", 0, false, "mqttc-sub")
	if err != nil {
		fmt.Fprintln(os.Stderr, "mqttc sub:", err)
		return 1
	}
	defer c.Disconnect(100)

	tok := c.Subscribe(*filter, byte(*qos), func(_ paho.Client, m paho.Message) {
		printMessage(*verbose, m)
	})
	if !tok.WaitTimeout(actionTimeout) {
		fmt.Fprintln(os.Stderr, "mqttc sub: 等待 SUBACK 超时")
		return 1
	}
	if err := tok.Error(); err != nil {
		fmt.Fprintln(os.Stderr, "mqttc sub: 订阅失败:", err)
		return 1
	}
	// 检查 SUBACK 授予的 QoS（paho 会把返回码放在 SubscribeToken.Result() 里）
	granted := *qos
	if st, ok := tok.(*paho.SubscribeToken); ok {
		for _, rc := range st.Result() {
			if rc == 0x80 {
				fmt.Fprintln(os.Stderr, "mqttc sub: broker 拒绝订阅 (SUBACK 0x80)")
				return 1
			}
			granted = int(rc)
		}
	}
	fmt.Fprintf(os.Stderr, "mqttc sub: 已订阅 %q，授予 QoS %d（Ctrl-C 退出）\n", *filter, granted)

	// Ctrl-C / SIGTERM：正常 DISCONNECT 后退出（broker 不会发布遗嘱）
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	c.Disconnect(100)
	return 0
}
