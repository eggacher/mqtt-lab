package mqtt

import "fmt"

// UNSUBSCRIBE 报文 [MQTT-3.10]
//
// 固定头：0xA2（flags 必须为 0b0010 [MQTT-3.10.1-1]）
// 可变头：Packet Identifier（2 字节，非 0）
// 载荷：一个或多个主题过滤器（UTF-8 字符串），至少一个 [MQTT-3.10.3-2]

// Unsubscribe 对应 UNSUBSCRIBE 报文。
type Unsubscribe struct {
	PacketID uint16
	Filters  []string
}

func (*Unsubscribe) Type() byte  { return TypeUnsubscribe }
func (*Unsubscribe) Flags() byte { return 0x02 }

func (u *Unsubscribe) Encode() ([]byte, error) {
	if err := requirePacketID(u.PacketID); err != nil {
		return nil, err
	}
	if len(u.Filters) == 0 {
		// [MQTT-3.10.3-2] 至少一个过滤器
		return nil, fmt.Errorf("%w: UNSUBSCRIBE 至少需要一个主题过滤器 [MQTT-3.10.3-2]", ErrMalformedPacket)
	}
	var w bodyWriter
	w.writeUint16(u.PacketID)
	for _, f := range u.Filters {
		if err := ValidateTopicFilter(f); err != nil {
			return nil, err
		}
		if err := w.writeString(f); err != nil {
			return nil, err
		}
	}
	return fixedHeader(TypeUnsubscribe, 0x02, w.bytes())
}

func decodeUnsubscribe(body []byte) (*Unsubscribe, error) {
	r := newBodyReader(body)
	id, err := r.readUint16()
	if err != nil {
		return nil, err
	}
	if err := requirePacketID(id); err != nil {
		return nil, err
	}
	u := &Unsubscribe{PacketID: id}
	for r.remaining() > 0 {
		filter, err := r.readString()
		if err != nil {
			return nil, err
		}
		if err := ValidateTopicFilter(filter); err != nil {
			return nil, err
		}
		u.Filters = append(u.Filters, filter)
	}
	if len(u.Filters) == 0 {
		return nil, fmt.Errorf("%w: UNSUBSCRIBE 至少需要一个主题过滤器 [MQTT-3.10.3-2]", ErrMalformedPacket)
	}
	return u, nil
}
