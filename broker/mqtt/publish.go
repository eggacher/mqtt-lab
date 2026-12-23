package mqtt

import "fmt"

// PUBLISH 报文 [MQTT-3.3]
//
// 固定头第 1 字节：0x30 | DUP<<3 | QoS<<1 | RETAIN
//   DUP    bit3：重传标志，仅 QoS>0 时可为 1 [MQTT-3.3.1-2]
//   QoS    bit2-1：0/1/2，3 非法 [MQTT-3.3.1-4]
//   RETAIN bit0：保留消息标志
// 可变头：
//   Topic Name     UTF-8 字符串，不能为空、不能含通配符 [MQTT-3.3.2-1/2]
//   Packet Identifier  2 字节，仅 QoS>0 时存在 [MQTT-2.3.1]
// 载荷：剩余全部字节（可以为 0 字节）

// Publish 对应 PUBLISH 报文。
type Publish struct {
	Dup      bool
	QoS      byte
	Retain   bool
	Topic    string
	PacketID uint16 // QoS 0 时必须为 0
	Payload  []byte
}

func (*Publish) Type() byte { return TypePublish }

func (p *Publish) Flags() byte {
	var f byte
	if p.Dup {
		f |= 1 << 3
	}
	f |= (p.QoS & 0x03) << 1
	if p.Retain {
		f |= 1 << 0
	}
	return f
}

func (p *Publish) Encode() ([]byte, error) {
	if p.QoS > 2 {
		return nil, fmt.Errorf("%w: PUBLISH QoS 不能为 3 [MQTT-3.3.1-4]", ErrMalformedPacket)
	}
	if p.QoS == 0 && p.Dup {
		// [MQTT-3.3.1-2] QoS 0 时 DUP 必须为 0
		return nil, fmt.Errorf("%w: QoS 0 的 PUBLISH 不能设置 DUP [MQTT-3.3.1-2]", ErrMalformedPacket)
	}
	if err := ValidateTopicName(p.Topic); err != nil {
		return nil, err
	}
	var w bodyWriter
	if err := w.writeString(p.Topic); err != nil {
		return nil, err
	}
	if p.QoS > 0 {
		if err := requirePacketID(p.PacketID); err != nil {
			return nil, err
		}
		w.writeUint16(p.PacketID)
	}
	w.b = append(w.b, p.Payload...)
	return fixedHeader(TypePublish, p.Flags(), w.bytes())
}

func decodePublish(flags byte, body []byte) (*Publish, error) {
	p := &Publish{}
	p.Dup = flags&(1<<3) != 0
	p.QoS = (flags >> 1) & 0x03
	p.Retain = flags&0x01 != 0

	if p.QoS == 3 {
		// [MQTT-3.3.1-4] QoS=3 非法
		return nil, fmt.Errorf("%w: PUBLISH QoS 不能为 3 [MQTT-3.3.1-4]", ErrMalformedPacket)
	}
	if p.QoS == 0 && p.Dup {
		// [MQTT-3.3.1-2] QoS 0 时 DUP 必须为 0
		return nil, fmt.Errorf("%w: QoS 0 的 PUBLISH 不能设置 DUP [MQTT-3.3.1-2]", ErrMalformedPacket)
	}

	r := newBodyReader(body)
	topic, err := r.readString()
	if err != nil {
		return nil, err
	}
	if err := ValidateTopicName(topic); err != nil {
		return nil, err
	}
	p.Topic = topic

	if p.QoS > 0 {
		id, err := r.readUint16()
		if err != nil {
			return nil, err
		}
		if err := requirePacketID(id); err != nil {
			return nil, err
		}
		p.PacketID = id
	}
	p.Payload = r.readRest()
	return p, nil
}
