package mqtt

import "fmt"

// DISCONNECT 报文 [MQTT-3.14]：客户端正常断开。固定头 0xE0，剩余长度 0。
// 收到 DISCONNECT 后服务端不能发布遗嘱 [MQTT-3.14.4-3]。

// Disconnect 对应 DISCONNECT 报文。
type Disconnect struct{}

func (*Disconnect) Type() byte  { return TypeDisconnect }
func (*Disconnect) Flags() byte { return 0 }

func (*Disconnect) Encode() ([]byte, error) { return []byte{0xE0, 0x00}, nil }

func decodeDisconnect(body []byte) (*Disconnect, error) {
	if len(body) != 0 {
		return nil, fmt.Errorf("%w: DISCONNECT 剩余长度必须为 0，得到 %d", ErrMalformedPacket, len(body))
	}
	return &Disconnect{}, nil
}
