package mqtt

import "fmt"

// SUBSCRIBE 报文 [MQTT-3.8]
//
// 固定头：0x82（flags 必须为 0b0010 [MQTT-3.8.1-1]）
// 可变头：Packet Identifier（2 字节，非 0）
// 载荷：一个或多个"主题过滤器 + 请求 QoS"对，至少一对 [MQTT-3.8.3-3]
//   请求 QoS 字节：高 6 位保留必须为 0 [MQTT-3.8.3-4]，低 2 位只能是 0/1/2 [MQTT-3.8.3-4]

// Subscription 是 SUBSCRIBE 里的一项：过滤器与请求的最大 QoS。
type Subscription struct {
	Filter string
	QoS    byte
}

// Subscribe 对应 SUBSCRIBE 报文。
type Subscribe struct {
	PacketID      uint16
	Subscriptions []Subscription
}

func (*Subscribe) Type() byte  { return TypeSubscribe }
func (*Subscribe) Flags() byte { return 0x02 }

func (s *Subscribe) Encode() ([]byte, error) {
	if err := requirePacketID(s.PacketID); err != nil {
		return nil, err
	}
	if len(s.Subscriptions) == 0 {
		// [MQTT-3.8.3-3] SUBSCRIBE 至少要有一个过滤器
		return nil, fmt.Errorf("%w: SUBSCRIBE 至少需要一个主题过滤器 [MQTT-3.8.3-3]", ErrMalformedPacket)
	}
	var w bodyWriter
	w.writeUint16(s.PacketID)
	for _, sub := range s.Subscriptions {
		if err := ValidateTopicFilter(sub.Filter); err != nil {
			return nil, err
		}
		if sub.QoS > 2 {
			return nil, fmt.Errorf("%w: 订阅请求 QoS 只能是 0/1/2 [MQTT-3.8.3-4]", ErrMalformedPacket)
		}
		if err := w.writeString(sub.Filter); err != nil {
			return nil, err
		}
		w.writeByte(sub.QoS)
	}
	return fixedHeader(TypeSubscribe, 0x02, w.bytes())
}

func decodeSubscribe(body []byte) (*Subscribe, error) {
	r := newBodyReader(body)
	id, err := r.readUint16()
	if err != nil {
		return nil, err
	}
	if err := requirePacketID(id); err != nil {
		return nil, err
	}
	s := &Subscribe{PacketID: id}
	for r.remaining() > 0 {
		filter, err := r.readString()
		if err != nil {
			return nil, err
		}
		if err := ValidateTopicFilter(filter); err != nil {
			return nil, err
		}
		qos, err := r.readByte()
		if err != nil {
			return nil, err
		}
		// [MQTT-3.8.3-4] 高 6 位保留位必须为 0，QoS 不能为 3
		if qos&0xfc != 0 || qos > 2 {
			return nil, fmt.Errorf("%w: SUBSCRIBE 请求 QoS 字节非法 %#x [MQTT-3.8.3-4]", ErrMalformedPacket, qos)
		}
		s.Subscriptions = append(s.Subscriptions, Subscription{Filter: filter, QoS: qos})
	}
	if len(s.Subscriptions) == 0 {
		// [MQTT-3.8.3-3]
		return nil, fmt.Errorf("%w: SUBSCRIBE 至少需要一个主题过滤器 [MQTT-3.8.3-3]", ErrMalformedPacket)
	}
	return s, nil
}
