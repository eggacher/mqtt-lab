package mqtt

import "fmt"

// SUBACK 报文 [MQTT-3.9]
//
// 固定头：0x90
// 可变头：Packet Identifier（2 字节）
// 载荷：每个订阅过滤器一个返回码，顺序与 SUBSCRIBE 一致：
//   0x00 最大 QoS 0
//   0x01 最大 QoS 1
//   0x02 最大 QoS 2
//   0x80 失败 [MQTT-3.9.3-2]

// SubackFailure 是 SUBACK 的失败返回码。
const SubackFailure byte = 0x80

// Suback 对应 SUBACK 报文。
type Suback struct {
	PacketID    uint16
	ReturnCodes []byte
}

func (*Suback) Type() byte  { return TypeSuback }
func (*Suback) Flags() byte { return 0 }

func (s *Suback) Encode() ([]byte, error) {
	if err := requirePacketID(s.PacketID); err != nil {
		return nil, err
	}
	if len(s.ReturnCodes) == 0 {
		return nil, fmt.Errorf("%w: SUBACK 至少需要一个返回码", ErrMalformedPacket)
	}
	var w bodyWriter
	w.writeUint16(s.PacketID)
	for _, code := range s.ReturnCodes {
		if code != 0x00 && code != 0x01 && code != 0x02 && code != SubackFailure {
			return nil, fmt.Errorf("%w: SUBACK 返回码非法 %#x [MQTT-3.9.3-2]", ErrMalformedPacket, code)
		}
		w.writeByte(code)
	}
	return fixedHeader(TypeSuback, 0, w.bytes())
}

func decodeSuback(body []byte) (*Suback, error) {
	r := newBodyReader(body)
	id, err := r.readUint16()
	if err != nil {
		return nil, err
	}
	if err := requirePacketID(id); err != nil {
		return nil, err
	}
	s := &Suback{PacketID: id}
	for r.remaining() > 0 {
		code, err := r.readByte()
		if err != nil {
			return nil, err
		}
		if code != 0x00 && code != 0x01 && code != 0x02 && code != SubackFailure {
			return nil, fmt.Errorf("%w: SUBACK 返回码非法 %#x [MQTT-3.9.3-2]", ErrMalformedPacket, code)
		}
		s.ReturnCodes = append(s.ReturnCodes, code)
	}
	if len(s.ReturnCodes) == 0 {
		return nil, fmt.Errorf("%w: SUBACK 至少需要一个返回码 [MQTT-3.9.3-1]", ErrMalformedPacket)
	}
	return s, nil
}
