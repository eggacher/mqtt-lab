package mqtt

import "fmt"

// PINGREQ 报文 [MQTT-3.12]：心跳请求。固定头 0xC0，剩余长度 0。

// Pingreq 对应 PINGREQ 报文。
type Pingreq struct{}

func (*Pingreq) Type() byte  { return TypePingreq }
func (*Pingreq) Flags() byte { return 0 }

func (*Pingreq) Encode() ([]byte, error) { return []byte{0xC0, 0x00}, nil }

func decodePingreq(body []byte) (*Pingreq, error) {
	if len(body) != 0 {
		return nil, fmt.Errorf("%w: PINGREQ 剩余长度必须为 0，得到 %d", ErrMalformedPacket, len(body))
	}
	return &Pingreq{}, nil
}
