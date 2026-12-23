package mqtt

// PUBREC 报文 [MQTT-3.5]：QoS 2 消息的第一步确认（发布者 -> 接收者）。
// 固定头 0x50，剩余长度 2，报文体只有 Packet Identifier。

// Pubrec 对应 PUBREC 报文。
type Pubrec struct {
	PacketID uint16
}

func (*Pubrec) Type() byte  { return TypePubrec }
func (*Pubrec) Flags() byte { return 0 }

func (p *Pubrec) Encode() ([]byte, error) {
	if err := requirePacketID(p.PacketID); err != nil {
		return nil, err
	}
	return fixedHeader(TypePubrec, 0, []byte{byte(p.PacketID >> 8), byte(p.PacketID)})
}

func decodePubrec(body []byte) (*Pubrec, error) {
	id, err := decodeOnlyPacketID(body, "PUBREC")
	if err != nil {
		return nil, err
	}
	return &Pubrec{PacketID: id}, nil
}
