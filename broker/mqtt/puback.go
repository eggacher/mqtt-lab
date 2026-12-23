package mqtt

import "fmt"

// PUBACK 报文 [MQTT-3.4]：QoS 1 消息的接收确认。
// 固定头 0x40，剩余长度 2，报文体只有 Packet Identifier。

// Puback 对应 PUBACK 报文。
type Puback struct {
	PacketID uint16
}

func (*Puback) Type() byte  { return TypePuback }
func (*Puback) Flags() byte { return 0 }

func (p *Puback) Encode() ([]byte, error) {
	if err := requirePacketID(p.PacketID); err != nil {
		return nil, err
	}
	return fixedHeader(TypePuback, 0, []byte{byte(p.PacketID >> 8), byte(p.PacketID)})
}

func decodePuback(body []byte) (*Puback, error) {
	id, err := decodeOnlyPacketID(body, "PUBACK")
	if err != nil {
		return nil, err
	}
	return &Puback{PacketID: id}, nil
}

// decodeOnlyPacketID 解析"剩余长度恰好为 2，内容只有 packet id"的报文。
func decodeOnlyPacketID(body []byte, name string) (uint16, error) {
	if len(body) != 2 {
		return 0, fmt.Errorf("%w: %s 剩余长度必须为 2，得到 %d", ErrMalformedPacket, name, len(body))
	}
	id := uint16(body[0])<<8 | uint16(body[1])
	if err := requirePacketID(id); err != nil {
		return 0, err
	}
	return id, nil
}
