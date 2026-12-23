package mqtt

// PUBCOMP 报文 [MQTT-3.7]：QoS 2 消息的最后一步确认（接收者 -> 发布者）。
// 固定头 0x70，剩余长度 2，报文体只有 Packet Identifier。

// Pubcomp 对应 PUBCOMP 报文。
type Pubcomp struct {
	PacketID uint16
}

func (*Pubcomp) Type() byte  { return TypePubcomp }
func (*Pubcomp) Flags() byte { return 0 }

func (p *Pubcomp) Encode() ([]byte, error) {
	if err := requirePacketID(p.PacketID); err != nil {
		return nil, err
	}
	return fixedHeader(TypePubcomp, 0, []byte{byte(p.PacketID >> 8), byte(p.PacketID)})
}

func decodePubcomp(body []byte) (*Pubcomp, error) {
	id, err := decodeOnlyPacketID(body, "PUBCOMP")
	if err != nil {
		return nil, err
	}
	return &Pubcomp{PacketID: id}, nil
}
