package mqtt

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// 这个文件负责把报文变成"人读的一行摘要"，给 broker 的 -debug 与 mqttc 的日志用。
// 每个 Packet 类型的 String() 都走 describePacket，避免重复逻辑。

// DescribePayloadPreview 是 debug 输出里 payload 预览的字节数。
const DescribePayloadPreview = 16

// Describe 返回报文的字段摘要：
// 类型、flags、剩余长度、packet id、topic、qos、retain、dup、payload 长度与前 N 字节。
func Describe(p Packet) string { return describePacket(p) }

func previewBytes(b []byte) string {
	if len(b) == 0 {
		return "\"\""
	}
	n := len(b)
	truncated := false
	if n > DescribePayloadPreview {
		n = DescribePayloadPreview
		truncated = true
	}
	// 用空格分隔的十六进制，和 -trace 的原始字节格式一致，读起来更清楚
	s := strings.TrimSpace(hex.Dump(b[:n]))
	// hex.Dump 每行形如 "00000000  68 65 6c 6c 6f                                       |hello|"
	// 这里只取中间十六进制部分，去掉偏移、ASCII 列与换行。
	lines := strings.Split(s, "\n")
	hexParts := make([]string, 0, len(lines))
	for _, line := range lines {
		// 去掉开头的 8 位偏移 + 两个空格
		line = strings.TrimSpace(line)
		if len(line) < 10 {
			continue
		}
		line = line[10:]
		if i := strings.Index(line, "|"); i >= 0 {
			line = line[:i]
		}
		hexParts = append(hexParts, strings.TrimSpace(strings.Join(strings.Fields(line), " ")))
	}
	s = strings.Join(hexParts, " ")
	if truncated {
		s += fmt.Sprintf("...(共 %d 字节)", len(b))
	}
	return s
}

func remainingLengthOf(p Packet) int {
	raw, err := p.Encode()
	if err != nil {
		return -1
	}
	rl, _, err := DecodeRemainingLength(raw[1:])
	if err != nil {
		return -1
	}
	return rl
}

func describePacket(p Packet) string {
	var parts []string
	parts = append(parts, TypeName(p.Type()))
	parts = append(parts, fmt.Sprintf("flags=0x%x", p.Flags()))
	parts = append(parts, fmt.Sprintf("remaining_length=%d", remainingLengthOf(p)))

	switch v := p.(type) {
	case *Connect:
		parts = append(parts, fmt.Sprintf("protocol=%s/%d", v.ProtocolName, v.ProtocolLevel))
		parts = append(parts, fmt.Sprintf("clean_session=%t", v.CleanSession))
		parts = append(parts, fmt.Sprintf("keep_alive=%d", v.KeepAlive))
		parts = append(parts, fmt.Sprintf("client_id=%q", v.ClientID))
		parts = append(parts, fmt.Sprintf("username=%t", v.HasUsername))
		parts = append(parts, fmt.Sprintf("password=%t", v.HasPassword))
		parts = append(parts, fmt.Sprintf("will=%s", describeWill(v.Will)))
	case *Connack:
		parts = append(parts, fmt.Sprintf("session_present=%t", v.SessionPresent))
		parts = append(parts, fmt.Sprintf("return_code=0x%02x(%s)", v.ReturnCode, ConnackCodeText(v.ReturnCode)))
	case *Publish:
		parts = append(parts, fmt.Sprintf("dup=%t", v.Dup))
		parts = append(parts, fmt.Sprintf("qos=%d", v.QoS))
		parts = append(parts, fmt.Sprintf("retain=%t", v.Retain))
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
		parts = append(parts, fmt.Sprintf("topic=%q", v.Topic))
		parts = append(parts, fmt.Sprintf("payload_len=%d", len(v.Payload)))
		parts = append(parts, fmt.Sprintf("payload=%s", previewBytes(v.Payload)))
	case *Puback:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
	case *Pubrec:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
	case *Pubrel:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
	case *Pubcomp:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
	case *Subscribe:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
		subs := make([]string, 0, len(v.Subscriptions))
		for _, s := range v.Subscriptions {
			subs = append(subs, fmt.Sprintf("%s@qos%d", s.Filter, s.QoS))
		}
		parts = append(parts, fmt.Sprintf("subscriptions=[%s]", strings.Join(subs, ",")))
	case *Suback:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
		parts = append(parts, fmt.Sprintf("return_codes=%v", v.ReturnCodes))
	case *Unsubscribe:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
		parts = append(parts, fmt.Sprintf("filters=%q", v.Filters))
	case *Unsuback:
		parts = append(parts, fmt.Sprintf("packet_id=%d", v.PacketID))
	case *Pingreq, *Pingresp, *Disconnect:
		// 没有额外字段
	}
	return strings.Join(parts, " ")
}

func describeWill(w *Will) string {
	if w == nil {
		return "none"
	}
	return fmt.Sprintf("{topic=%q qos=%d retain=%t payload_len=%d payload=%s}",
		w.Topic, w.QoS, w.Retain, len(w.Payload), previewBytes(w.Payload))
}

// 每种报文的 String()。
func (c *Connect) String() string     { return describePacket(c) }
func (c *Connack) String() string     { return describePacket(c) }
func (p *Publish) String() string     { return describePacket(p) }
func (p *Puback) String() string      { return describePacket(p) }
func (p *Pubrec) String() string      { return describePacket(p) }
func (p *Pubrel) String() string      { return describePacket(p) }
func (p *Pubcomp) String() string     { return describePacket(p) }
func (s *Subscribe) String() string   { return describePacket(s) }
func (s *Suback) String() string      { return describePacket(s) }
func (u *Unsubscribe) String() string { return describePacket(u) }
func (u *Unsuback) String() string    { return describePacket(u) }
func (*Pingreq) String() string       { return describePacket(&Pingreq{}) }
func (*Pingresp) String() string      { return describePacket(&Pingresp{}) }
func (*Disconnect) String() string    { return describePacket(&Disconnect{}) }
