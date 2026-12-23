// Package eventlog 是一个 mochi-mqtt 学习用 hook：
// 它实现 mochi 的全部事件回调，把每个协议事件打成一行政可读日志。
//
// 用法（见 cmd/mqttd）：
//
//	h := eventlog.New(eventlog.Options{Trace: trace, Out: os.Stdout})
//	srv.AddHook(h, nil)
//
// 日志格式统一为：
//
//	event=<事件名> key=value key=value ...
//
// 每个事件都尽量带上 client、topic、qos、retain、packet_id、keepalive、
// clean_session、will 等字段，方便对照 MQTT 3.1.1 规范阅读 mochi 的行为。
package eventlog

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
	"github.com/mochi-mqtt/server/v2/system"

	labmqtt "github.com/eggacher/mqtt-lab/broker/mqtt"
)

const (
	// defaultPayloadPreview 是默认打印 payload 前多少字节。
	defaultPayloadPreview = 16
	// tracePayloadPreview 是 -trace 模式下的 payload 预览字节数。
	tracePayloadPreview = 64
	// traceRawPreview 是 -trace 模式下原始报文十六进制最多打印多少字节。
	traceRawPreview = 128
)

// Options 是 eventlog hook 的配置。
type Options struct {
	// Trace=true 时打印更长的 payload 预览、原始报文十六进制、以及 OnPacketEncode 等底层事件。
	Trace bool
	// Out 是日志输出目标，默认 os.Stdout。
	Out io.Writer
	// Prefix 是日志前缀，默认空（只有时间戳）。
	Prefix string
}

// Hook 实现 mochi 的 Hook 接口（内嵌 HookBase，按需覆盖回调）。
type Hook struct {
	mqtt.HookBase

	trace          bool
	payloadPreview int
	logger         *log.Logger

	// willPublished 记录本次连接是否已经触发过遗嘱（OnWill 被调用）。
	// mochi 的 sendLWT 在发布遗嘱后会把 cl.Properties.Will.Flag 清 0，
	// 等到 OnDisconnect 时再读 Flag 永远是 false，所以改在 OnWill 里打标记、OnDisconnect 消费。
	willPublished sync.Map // map[*mqtt.Client]struct{}
}

// New 创建一个 eventlog hook。传给 AddHook 的 config 可以留 nil。
func New(opts Options) *Hook {
	h := &Hook{}
	h.apply(opts)
	return h
}

// ID 返回 hook 的唯一标识。
func (h *Hook) ID() string { return "lab-eventlog" }

// Provides 声明本 hook 覆盖的事件。列表与 mochi hooks.Hook 接口一一对应
// （Stored* 是持久化存储回调，不属于协议事件，这里不提供）。
func (h *Hook) Provides(b byte) bool {
	return bytes.Contains([]byte{
		mqtt.OnStarted,
		mqtt.OnStopped,
		mqtt.OnSysInfoTick,
		mqtt.OnConnectAuthenticate,
		mqtt.OnACLCheck,
		mqtt.OnConnect,
		mqtt.OnSessionEstablish,
		mqtt.OnSessionEstablished,
		mqtt.OnDisconnect,
		mqtt.OnAuthPacket,
		mqtt.OnPacketRead,
		mqtt.OnPacketEncode,
		mqtt.OnPacketSent,
		mqtt.OnPacketProcessed,
		mqtt.OnSubscribe,
		mqtt.OnSubscribed,
		mqtt.OnSelectSubscribers,
		mqtt.OnUnsubscribe,
		mqtt.OnUnsubscribed,
		mqtt.OnPublish,
		mqtt.OnPublished,
		mqtt.OnPublishDropped,
		mqtt.OnRetainMessage,
		mqtt.OnRetainPublished,
		mqtt.OnQosPublish,
		mqtt.OnQosComplete,
		mqtt.OnQosDropped,
		mqtt.OnPacketIDExhausted,
		mqtt.OnWill,
		mqtt.OnWillSent,
		mqtt.OnClientExpired,
		mqtt.OnRetainedExpired,
	}, []byte{b})
}

// Init 在 AddHook 时被 mochi 调用；config 可以是 *Options。
func (h *Hook) Init(config any) error {
	if config != nil {
		opts, ok := config.(*Options)
		if !ok {
			return mqtt.ErrInvalidConfigType
		}
		h.apply(*opts)
	}
	if h.logger == nil {
		h.apply(Options{})
	}
	return nil
}

func (h *Hook) apply(opts Options) {
	h.trace = opts.Trace
	h.payloadPreview = defaultPayloadPreview
	if opts.Trace {
		h.payloadPreview = tracePayloadPreview
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	h.logger = log.New(out, opts.Prefix, log.Ltime|log.Lmicroseconds)
}

// ---------------------------------------------------------------------------
// 日志格式化小工具
// ---------------------------------------------------------------------------

func (h *Hook) emit(event string, kv ...string) {
	line := "event=" + event
	if len(kv) > 0 {
		line += " " + strings.Join(kv, " ")
	}
	h.logger.Print(line)
}

func quote(s string) string { return fmt.Sprintf("%q", s) }
func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
func num(n int) string     { return strconv.Itoa(n) }
func num64(n int64) string { return strconv.FormatInt(n, 10) }

// hexPreview 返回带空格分隔的十六进制预览；超长时截断并标注总长度。
func hexPreview(b []byte, maxBytes int) string {
	if len(b) == 0 {
		return `""`
	}
	// 先记住原始长度：截断后 len(b) 只是预览长度，不能再拿来当"共 N 字节"。
	total := len(b)
	truncated := false
	if len(b) > maxBytes {
		b = b[:maxBytes]
		truncated = true
	}
	// 把 hex.EncodeToString 的结果两字符一组拼成 "68 65 6c 6c 6f" 形式
	raw := hex.EncodeToString(b)
	parts := make([]string, 0, len(b))
	for i := 0; i+1 < len(raw); i += 2 {
		parts = append(parts, raw[i:i+2])
	}
	s := strings.Join(parts, " ")
	if truncated {
		s += fmt.Sprintf("...(共 %d 字节)", total)
	}
	return s
}

// clientID 安全取 client id（某些回调里 cl 可能为 nil）。
func clientID(cl *mqtt.Client) string {
	if cl == nil {
		return ""
	}
	return cl.ID
}

// typeName 返回报文类型名，例如 CONNECT / PUBLISH。
func typeName(pk packets.Packet) string {
	name, ok := packets.PacketNames[pk.FixedHeader.Type]
	if !ok || name == "" {
		return "TYPE(" + num(int(pk.FixedHeader.Type)) + ")"
	}
	return strings.ToUpper(name)
}

// packetFields 生成一个报文的通用字段摘要：类型、flags、packet id、topic、qos、retain、dup、payload。
// flags 只有 PUBLISH 会带 DUP/QoS/RETAIN，其余报文的固定头 flags 由类型决定。
func (h *Hook) packetFields(pk packets.Packet) []string {
	kv := []string{
		"type=" + typeName(pk),
		"packet_id=" + num(int(pk.PacketID)),
		"topic=" + quote(pk.TopicName),
		"qos=" + num(int(pk.FixedHeader.Qos)),
		"retain=" + boolStr(pk.FixedHeader.Retain),
		"dup=" + boolStr(pk.FixedHeader.Dup),
	}
	if pk.FixedHeader.Type == packets.Publish || len(pk.Payload) > 0 {
		kv = append(kv,
			"payload_len="+num(len(pk.Payload)),
			"payload="+hexPreview(pk.Payload, h.payloadPreview),
		)
	}
	if len(pk.Filters) > 0 {
		kv = append(kv, "filters="+bracketFilters(pk.Filters))
	}
	if len(pk.ReasonCodes) > 0 {
		kv = append(kv, "reason_codes="+fmt.Sprintf("%v", pk.ReasonCodes))
	}
	return kv
}

// remainingLength 从原始报文里解析剩余长度（复用我们自己写的 broker/mqtt 编解码）。
func remainingLength(raw []byte) int {
	if len(raw) < 2 {
		return -1
	}
	n, _, err := labmqtt.DecodeRemainingLength(raw[1:])
	if err != nil {
		return -1
	}
	return n
}

// ---------------------------------------------------------------------------
// 生命周期事件
// ---------------------------------------------------------------------------

// OnStarted 在 broker 启动完成后触发。
func (h *Hook) OnStarted() {
	h.emit("STARTED")
}

// OnStopped 在 broker 优雅关闭后触发。
func (h *Hook) OnStopped() {
	h.emit("STOPPED")
}

// OnSysInfoTick 在 mochi 发布 $SYS/broker/* 统计时触发（brokerapp 设为每 10s 一次）。
func (h *Hook) OnSysInfoTick(info *system.Info) {
	if info == nil {
		return
	}
	h.emit("SYSINFO",
		"clients_connected="+num64(info.ClientsConnected),
		"clients_total="+num64(info.ClientsTotal),
		"clients_maximum="+num64(info.ClientsMaximum),
		"messages_received="+num64(info.MessagesReceived),
		"messages_sent="+num64(info.MessagesSent),
		"messages_dropped="+num64(info.MessagesDropped),
		"packets_received="+num64(info.PacketsReceived),
		"packets_sent="+num64(info.PacketsSent),
		"subscriptions="+num64(info.Subscriptions),
		"retained="+num64(info.Retained),
		"inflight="+num64(info.Inflight),
		"bytes_received="+num64(info.BytesReceived),
		"bytes_sent="+num64(info.BytesSent),
	)
}

// ---------------------------------------------------------------------------
// 连接与认证事件
// ---------------------------------------------------------------------------

// OnConnectAuthenticate 在 CONNECT 解析完成后做认证判断。
func (h *Hook) OnConnectAuthenticate(cl *mqtt.Client, pk packets.Packet) bool {
	// 注意：mochi 的 Hooks.OnConnectAuthenticate 会按注册顺序遍历提供该回调的 hook，
	// 只要有一个返回 true 就放行。所以 eventlog 必须注册在 auth hook 之前，并且
	// 固定返回 false，把放行决定权留给后面的 auth hook；本回调只负责记录这次认证尝试。
	h.emit("AUTH",
		"client="+quote(clientID(cl)),
		"remote="+quote(remoteAddr(cl)),
		"username="+quote(string(pk.Connect.Username)),
		"password_set="+boolStr(pk.Connect.PasswordFlag),
		"decision=deferred_to_auth_hook",
	)
	return false
}

// OnACLCheck 在发布/订阅前做主题权限检查（本 lab 的 auth hook 一律放行，这里只记录）。
func (h *Hook) OnACLCheck(cl *mqtt.Client, topic string, write bool) bool {
	h.emit("ACL",
		"client="+quote(clientID(cl)),
		"topic="+quote(topic),
		"write="+boolStr(write),
	)
	return false // 同样不参与放行决定，交给 auth hook
}

// OnConnect 在客户端发来 CONNECT 并通过基础校验后触发。
func (h *Hook) OnConnect(cl *mqtt.Client, pk packets.Packet) error {
	kv := []string{
		"client=" + quote(clientID(cl)),
		"remote=" + quote(remoteAddr(cl)),
		"protocol_version=" + num(int(pk.ProtocolVersion)),
		"clean_session=" + boolStr(pk.Connect.Clean),
		"keepalive=" + num(int(pk.Connect.Keepalive)),
		"client_id=" + quote(pk.Connect.ClientIdentifier),
		"username=" + quote(string(pk.Connect.Username)),
		"will=" + boolStr(pk.Connect.WillFlag),
	}
	if pk.Connect.WillFlag {
		kv = append(kv,
			"will_topic="+quote(pk.Connect.WillTopic),
			"will_qos="+num(int(pk.Connect.WillQos)),
			"will_retain="+boolStr(pk.Connect.WillRetain),
			"will_payload_len="+num(len(pk.Connect.WillPayload)),
			"will_payload="+hexPreview(pk.Connect.WillPayload, h.payloadPreview),
		)
	}
	h.emit("CONNECT", kv...)
	return nil
}

func remoteAddr(cl *mqtt.Client) string {
	if cl == nil {
		return ""
	}
	return cl.Net.Remote
}

// OnSessionEstablish 在认证通过后、继承/新建会话之前触发。
func (h *Hook) OnSessionEstablish(cl *mqtt.Client, pk packets.Packet) {
	h.emit("SESSION_ESTABLISH",
		"client="+quote(clientID(cl)),
		"clean_session="+boolStr(cl.Properties.Clean),
		"keepalive="+num(int(cl.State.Keepalive)),
	)
}

// OnSessionEstablished 在 CONNACK 发出、会话建立完成后触发（mqtt 3.1.1 的 session present 已确定）。
func (h *Hook) OnSessionEstablished(cl *mqtt.Client, pk packets.Packet) {
	subs := 0
	if cl != nil && cl.State.Subscriptions != nil {
		subs = cl.State.Subscriptions.Len()
	}
	h.emit("SESSION_ESTABLISHED",
		"client="+quote(clientID(cl)),
		"clean_session="+boolStr(cl.Properties.Clean),
		"keepalive="+num(int(cl.State.Keepalive)),
		"subscriptions="+num(subs),
		"inflight="+num(inflightLen(cl)),
	)
}

func inflightLen(cl *mqtt.Client) int {
	if cl == nil || cl.State.Inflight == nil {
		return 0
	}
	return cl.State.Inflight.Len()
}

// OnDisconnect 在客户端断开时触发（err 非 nil 表示异常断开，会触发遗嘱）。
func (h *Hook) OnDisconnect(cl *mqtt.Client, err error, expire bool) {
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	will := false
	if cl != nil {
		_, will = h.willPublished.LoadAndDelete(cl)
	}
	h.emit("DISCONNECT",
		"client="+quote(clientID(cl)),
		"error="+quote(errStr),
		"expire="+boolStr(expire),
		"clean_session="+boolStr(clientClean(cl)),
		"will="+boolStr(will),
	)
}

func clientClean(cl *mqtt.Client) bool {
	if cl == nil {
		return false
	}
	return cl.Properties.Clean
}

// OnAuthPacket 在收到 MQTT v5 AUTH 报文时触发（3.1.1 用不到，但接口要求实现）。
func (h *Hook) OnAuthPacket(cl *mqtt.Client, pk packets.Packet) (packets.Packet, error) {
	h.emit("AUTH_PACKET", append([]string{"client=" + quote(clientID(cl))}, h.packetFields(pk)...)...)
	return pk, nil
}

// ---------------------------------------------------------------------------
// 报文收发事件
// ---------------------------------------------------------------------------

// OnPacketRead 在 mochi 解码出一个报文后、处理之前触发。
func (h *Hook) OnPacketRead(cl *mqtt.Client, pk packets.Packet) (packets.Packet, error) {
	kv := []string{"client=" + quote(clientID(cl))}
	kv = append(kv, h.packetFields(pk)...)
	kv = append(kv, "remaining_length="+num(pk.FixedHeader.Remaining))
	h.emit("PACKET_READ", kv...)
	return pk, nil
}

// OnPacketEncode 在报文被编码发出去之前触发；只有 -trace 时打印，避免默认输出过密。
func (h *Hook) OnPacketEncode(cl *mqtt.Client, pk packets.Packet) packets.Packet {
	if h.trace {
		kv := []string{"client=" + quote(clientID(cl))}
		kv = append(kv, h.packetFields(pk)...)
		h.emit("PACKET_ENCODE", kv...)
	}
	return pk
}

// OnPacketSent 在报文写入 socket 后触发，b 是实际发出的原始字节。
//
// 注意 mochi v2.7.9 的一个小怪癖：Client.WritePacket 先把缓冲区 WriteTo 到 conn
// 再调用本回调，所以 b 通常是空的。此时改用 pk.FixedHeader.Remaining（编码时已填好）
// 计算总字节数；只有 b 非空（例如单测直接调用）时才打印 raw 十六进制。
func (h *Hook) OnPacketSent(cl *mqtt.Client, pk packets.Packet, b []byte) {
	kv := []string{
		"client=" + quote(clientID(cl)),
		"type=" + typeName(pk),
	}
	if len(b) > 0 {
		kv = append(kv,
			"bytes="+num(len(b)),
			"remaining_length="+num(remainingLength(b)),
		)
		if h.trace {
			kv = append(kv, "raw="+hexPreview(b, traceRawPreview))
		}
	} else {
		rem := pk.FixedHeader.Remaining
		kv = append(kv,
			"bytes="+num(encodedSize(rem)),
			"remaining_length="+num(rem),
		)
	}
	h.emit("PACKET_SENT", kv...)
}

// encodedSize 由剩余长度算出整个报文的总字节数：固定头 1 字节 + 剩余长度 VarInt + 报文体。
func encodedSize(remaining int) int {
	rl, err := labmqtt.EncodeRemainingLength(remaining)
	if err != nil {
		return 1 + remaining
	}
	return 1 + len(rl) + remaining
}

// OnPacketProcessed 在 mochi 处理完一个入站报文后触发。
func (h *Hook) OnPacketProcessed(cl *mqtt.Client, pk packets.Packet, err error) {
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	h.emit("PACKET_PROCESSED",
		"client="+quote(clientID(cl)),
		"type="+typeName(pk),
		"packet_id="+num(int(pk.PacketID)),
		"error="+quote(errStr),
	)
}

// ---------------------------------------------------------------------------
// 订阅相关事件
// ---------------------------------------------------------------------------

// OnSubscribe 在收到 SUBSCRIBE 且校验通过后触发。
func (h *Hook) OnSubscribe(cl *mqtt.Client, pk packets.Packet) packets.Packet {
	kv := []string{
		"client=" + quote(clientID(cl)),
		"packet_id=" + num(int(pk.PacketID)),
		"subscriptions=" + bracketFilters(pk.Filters),
	}
	h.emit("SUBSCRIBE", kv...)
	return pk
}

// OnSubscribed 在订阅生效、SUBACK 发出前触发。
func (h *Hook) OnSubscribed(cl *mqtt.Client, pk packets.Packet, reasonCodes []byte) {
	h.emit("SUBSCRIBED",
		"client="+quote(clientID(cl)),
		"packet_id="+num(int(pk.PacketID)),
		"subscriptions="+bracketFilters(pk.Filters),
		"reason_codes="+fmt.Sprintf("%v", reasonCodes),
	)
}

// OnSelectSubscribers 在 mochi 选出匹配的订阅者后触发。
func (h *Hook) OnSelectSubscribers(subs *mqtt.Subscribers, pk packets.Packet) *mqtt.Subscribers {
	count := 0
	if subs != nil {
		count = len(subs.Subscriptions) + len(subs.SharedSelected)
	}
	h.emit("SELECT_SUBSCRIBERS",
		"topic="+quote(pk.TopicName),
		"qos="+num(int(pk.FixedHeader.Qos)),
		"subscribers="+num(count),
	)
	return subs
}

// OnUnsubscribe 在收到 UNSUBSCRIBE 后触发。
func (h *Hook) OnUnsubscribe(cl *mqtt.Client, pk packets.Packet) packets.Packet {
	h.emit("UNSUBSCRIBE",
		"client="+quote(clientID(cl)),
		"packet_id="+num(int(pk.PacketID)),
		"filters="+bracketFilterNames(pk.Filters),
	)
	return pk
}

// OnUnsubscribed 在取消订阅生效、UNSUBACK 发出前触发。
func (h *Hook) OnUnsubscribed(cl *mqtt.Client, pk packets.Packet) {
	h.emit("UNSUBSCRIBED",
		"client="+quote(clientID(cl)),
		"packet_id="+num(int(pk.PacketID)),
		"filters="+bracketFilterNames(pk.Filters),
	)
}

// bracketFilters 把订阅列表格式化为 "[filter@qosN,...]"（带方括号，和 packetFields 风格一致）。
func bracketFilters(filters packets.Subscriptions) string {
	parts := make([]string, 0, len(filters))
	for _, f := range filters {
		parts = append(parts, f.Filter+"@qos"+num(int(f.Qos)))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// bracketFilterNames 只列过滤器名（UNSUBSCRIBE 没有 QoS 字段），格式 "[filter,...]"。
func bracketFilterNames(filters packets.Subscriptions) string {
	parts := make([]string, 0, len(filters))
	for _, f := range filters {
		parts = append(parts, f.Filter)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// ---------------------------------------------------------------------------
// 发布 / 保留消息 / QoS 事件
// ---------------------------------------------------------------------------

// OnPublish 在收到 PUBLISH 后、投递之前触发。
func (h *Hook) OnPublish(cl *mqtt.Client, pk packets.Packet) (packets.Packet, error) {
	kv := []string{"client=" + quote(clientID(cl))}
	kv = append(kv, h.packetFields(pk)...)
	h.emit("PUBLISH_RECV", kv...)
	return pk, nil
}

// OnPublished 在 PUBLISH 被 mochi 处理完成（已入队投递）后触发。
func (h *Hook) OnPublished(cl *mqtt.Client, pk packets.Packet) {
	kv := []string{"client=" + quote(clientID(cl))}
	kv = append(kv, h.packetFields(pk)...)
	h.emit("PUBLISHED", kv...)
}

// OnPublishDropped 在出站队列满等原因丢弃消息时触发 [MQTT-3.1.2-24]。
func (h *Hook) OnPublishDropped(cl *mqtt.Client, pk packets.Packet) {
	h.emit("PUBLISH_DROPPED",
		"client="+quote(clientID(cl)),
		"type="+typeName(pk),
		"topic="+quote(pk.TopicName),
		"qos="+num(int(pk.FixedHeader.Qos)),
		"packet_id="+num(int(pk.PacketID)),
	)
}

// OnRetainMessage 在保留消息被保存/删除时触发；r 是 mochi 的内部结果码（1=保存，-1=清除了原有保留消息，0=无需清除）。
func (h *Hook) OnRetainMessage(cl *mqtt.Client, pk packets.Packet, r int64) {
	h.emit("RETAIN_SET",
		"client="+quote(clientID(cl)),
		"topic="+quote(pk.TopicName),
		"qos="+num(int(pk.FixedHeader.Qos)),
		"retain="+boolStr(pk.FixedHeader.Retain),
		"payload_len="+num(len(pk.Payload)),
		"payload="+hexPreview(pk.Payload, h.payloadPreview),
		"result="+num64(r),
	)
}

// OnRetainPublished 在把保留消息补发给新订阅者时触发 [MQTT-3.3.1-8]。
func (h *Hook) OnRetainPublished(cl *mqtt.Client, pk packets.Packet) {
	h.emit("RETAIN_SENT",
		"client="+quote(clientID(cl)),
		"topic="+quote(pk.TopicName),
		"qos="+num(int(pk.FixedHeader.Qos)),
		"retain="+boolStr(pk.FixedHeader.Retain),
		"packet_id="+num(int(pk.PacketID)),
		"payload_len="+num(len(pk.Payload)),
		"payload="+hexPreview(pk.Payload, h.payloadPreview),
	)
}

// OnQosPublish 在 QoS 1/2 消息进入 inflight（出站）时触发。
func (h *Hook) OnQosPublish(cl *mqtt.Client, pk packets.Packet, sent int64, resends int) {
	h.emit("QOS_PUBLISH",
		"client="+quote(clientID(cl)),
		"type="+typeName(pk),
		"topic="+quote(pk.TopicName),
		"qos="+num(int(pk.FixedHeader.Qos)),
		"retain="+boolStr(pk.FixedHeader.Retain),
		"dup="+boolStr(pk.FixedHeader.Dup),
		"packet_id="+num(int(pk.PacketID)),
		"sent="+num64(sent),
		"resends="+num(resends),
	)
}

// OnQosComplete 在 QoS 1 收到 PUBACK 或 QoS 2 收到 PUBCOMP 后触发。
func (h *Hook) OnQosComplete(cl *mqtt.Client, pk packets.Packet) {
	h.emit("QOS_COMPLETE",
		"client="+quote(clientID(cl)),
		"type="+typeName(pk),
		"topic="+quote(pk.TopicName),
		"qos="+num(int(pk.FixedHeader.Qos)),
		"packet_id="+num(int(pk.PacketID)),
	)
}

// OnQosDropped 在 inflight 消息被丢弃时触发。
func (h *Hook) OnQosDropped(cl *mqtt.Client, pk packets.Packet) {
	h.emit("QOS_DROPPED",
		"client="+quote(clientID(cl)),
		"type="+typeName(pk),
		"topic="+quote(pk.TopicName),
		"qos="+num(int(pk.FixedHeader.Qos)),
		"packet_id="+num(int(pk.PacketID)),
	)
}

// OnPacketIDExhausted 在 1..65535 的 packet id 用光时触发。
func (h *Hook) OnPacketIDExhausted(cl *mqtt.Client, pk packets.Packet) {
	h.emit("PACKET_ID_EXHAUSTED",
		"client="+quote(clientID(cl)),
		"type="+typeName(pk),
		"topic="+quote(pk.TopicName),
	)
}

// ---------------------------------------------------------------------------
// 遗嘱与过期事件
// ---------------------------------------------------------------------------

// OnWill 在发布遗嘱前触发，可修改遗嘱内容；这里只记录并原样返回。
func (h *Hook) OnWill(cl *mqtt.Client, will mqtt.Will) (mqtt.Will, error) {
	if cl != nil {
		h.willPublished.Store(cl, struct{}{})
	}
	h.emit("WILL",
		"client="+quote(clientID(cl)),
		"topic="+quote(will.TopicName),
		"qos="+num(int(will.Qos)),
		"retain="+boolStr(will.Retain),
		"payload_len="+num(len(will.Payload)),
		"payload="+hexPreview(will.Payload, h.payloadPreview),
	)
	return will, nil
}

// OnWillSent 在遗嘱真正发布后触发 [MQTT-3.1.2-8]。
func (h *Hook) OnWillSent(cl *mqtt.Client, pk packets.Packet) {
	kv := []string{"client=" + quote(clientID(cl))}
	kv = append(kv, h.packetFields(pk)...)
	h.emit("WILL_SENT", kv...)
}

// OnClientExpired 在持久会话的客户端过期被清理时触发。
func (h *Hook) OnClientExpired(cl *mqtt.Client) {
	h.emit("CLIENT_EXPIRED", "client="+quote(clientID(cl)))
}

// OnRetainedExpired 在保留消息过期被清理时触发。
func (h *Hook) OnRetainedExpired(filter string) {
	h.emit("RETAIN_EXPIRED", "topic="+quote(filter))
}
