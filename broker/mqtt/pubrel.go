package mqtt

// PUBREL 报文 [MQTT-3.6]：QoS 2 消息的第二步（发布者 -> 接收者，释放消息）。
// 固定头 0x62（flags 必须为 0b0010 [MQTT-3.6.1-1]），剩余长度 2，报文体只有 Packet Identifier。

// Pubrel 对应 PUBREL 报文。
type Pubrel struct {
	PacketID uint16
}

func (*Pubrel) Type() byte  { return TypePubrel }
func (*Pubrel) Flags() byte { return 0x02 }

func (p *Pubrel) Encode() ([]byte, error) {
	if err := requirePacketID(p.PacketID); err != nil {
		return nil, err
	}
	return fixedHeader(TypePubrel, 0x02, []byte{byte(p.PacketID >> 8), byte(p.PacketID)})
}

func decodePubrel(body []byte) (*Pubrel, error) {
	id, err := decodeOnlyPacketID(body, "PUBREL")
	if err != nil {
		return nil, err
	}
	return &Pubrel{PacketID: id}, nil
}
