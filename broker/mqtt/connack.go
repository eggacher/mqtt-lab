package mqtt

import "fmt"

// CONNACK 报文 [MQTT-3.2]
//
// 固定头：0x20
// 可变头（2 字节）：
//   Byte 1  Connect Acknowledge Flags：bit0 = Session Present，其余位保留为 0 [MQTT-3.2.2-1]
//   Byte 2  Connect Return Code：
//           0x00 接受
//           0x01 不支持的协议版本
//           0x02 Client Identifier 被拒绝
//           0x03 服务不可用
//           0x04 用户名或密码错误
//           0x05 未授权

// CONNACK 返回码 [MQTT-3.2.2.3]。
const (
	ConnackAccepted             byte = 0x00
	ConnackUnacceptableProtocol byte = 0x01
	ConnackIdentifierRejected   byte = 0x02
	ConnackServerUnavailable    byte = 0x03
	ConnackBadUsernameOrPass    byte = 0x04
	ConnackNotAuthorized        byte = 0x05
)

// Connack 对应 CONNACK 报文。
type Connack struct {
	SessionPresent bool
	ReturnCode     byte
}

func (*Connack) Type() byte  { return TypeConnack }
func (*Connack) Flags() byte { return 0 }

func (c *Connack) Encode() ([]byte, error) {
	if c.ReturnCode != 0 && c.SessionPresent {
		// [MQTT-3.2.2-4] 返回码非 0 时 Session Present 必须为 0
		return nil, fmt.Errorf("%w: 返回码非 0 时 Session Present 必须为 0 [MQTT-3.2.2-4]", ErrMalformedPacket)
	}
	var flags byte
	if c.SessionPresent {
		flags = 1
	}
	return fixedHeader(TypeConnack, 0, []byte{flags, c.ReturnCode})
}

func decodeConnack(body []byte) (*Connack, error) {
	if len(body) != 2 {
		return nil, fmt.Errorf("%w: CONNACK 剩余长度必须为 2，得到 %d", ErrMalformedPacket, len(body))
	}
	// [MQTT-3.2.2-1] 保留位必须为 0
	if body[0]&0xfe != 0 {
		return nil, fmt.Errorf("%w: CONNACK 保留位必须为 0 [MQTT-3.2.2-1]", ErrMalformedPacket)
	}
	c := &Connack{SessionPresent: body[0]&0x01 != 0, ReturnCode: body[1]}
	if c.ReturnCode > ConnackNotAuthorized {
		return nil, fmt.Errorf("%w: 未知 CONNACK 返回码 %#x", ErrMalformedPacket, c.ReturnCode)
	}
	if c.ReturnCode != 0 && c.SessionPresent {
		return nil, fmt.Errorf("%w: 返回码非 0 时 Session Present 必须为 0 [MQTT-3.2.2-4]", ErrMalformedPacket)
	}
	return c, nil
}

// ConnackCodeText 返回码的中文说明，日志用。
func ConnackCodeText(code byte) string {
	switch code {
	case ConnackAccepted:
		return "accepted"
	case ConnackUnacceptableProtocol:
		return "unacceptable protocol version"
	case ConnackIdentifierRejected:
		return "identifier rejected"
	case ConnackServerUnavailable:
		return "server unavailable"
	case ConnackBadUsernameOrPass:
		return "bad user name or password"
	case ConnackNotAuthorized:
		return "not authorized"
	default:
		return fmt.Sprintf("unknown(%#x)", code)
	}
}
