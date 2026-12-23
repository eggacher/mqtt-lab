package mqtt

import "fmt"

// PINGRESP 报文 [MQTT-3.13]：心跳响应。固定头 0xD0，剩余长度 0。

// Pingresp 对应 PINGRESP 报文。
type Pingresp struct{}

func (*Pingresp) Type() byte  { return TypePingresp }
func (*Pingresp) Flags() byte { return 0 }

func (*Pingresp) Encode() ([]byte, error) { return []byte{0xD0, 0x00}, nil }

func decodePingresp(body []byte) (*Pingresp, error) {
	if len(body) != 0 {
		return nil, fmt.Errorf("%w: PINGRESP 剩余长度必须为 0，得到 %d", ErrMalformedPacket, len(body))
	}
	return &Pingresp{}, nil
}
