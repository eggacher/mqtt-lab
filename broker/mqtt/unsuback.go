package mqtt

// UNSUBACK 报文 [MQTT-3.11]：取消订阅确认。
// 固定头 0xB0，剩余长度 2，报文体只有 Packet Identifier。

// Unsuback 对应 UNSUBACK 报文。
type Unsuback struct {
	PacketID uint16
}

func (*Unsuback) Type() byte  { return TypeUnsuback }
func (*Unsuback) Flags() byte { return 0 }

func (u *Unsuback) Encode() ([]byte, error) {
	if err := requirePacketID(u.PacketID); err != nil {
		return nil, err
	}
	return fixedHeader(TypeUnsuback, 0, []byte{byte(u.PacketID >> 8), byte(u.PacketID)})
}

func decodeUnsuback(body []byte) (*Unsuback, error) {
	id, err := decodeOnlyPacketID(body, "UNSUBACK")
	if err != nil {
		return nil, err
	}
	return &Unsuback{PacketID: id}, nil
}
