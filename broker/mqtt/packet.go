package mqtt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// 报文类型（固定头高 4 位）[MQTT-2.2.1]。
const (
	TypeConnect     byte = 1
	TypeConnack     byte = 2
	TypePublish     byte = 3
	TypePuback      byte = 4
	TypePubrec      byte = 5
	TypePubrel      byte = 6
	TypePubcomp     byte = 7
	TypeSubscribe   byte = 8
	TypeSuback      byte = 9
	TypeUnsubscribe byte = 10
	TypeUnsuback    byte = 11
	TypePingreq     byte = 12
	TypePingresp    byte = 13
	TypeDisconnect  byte = 14
)

// MaxRemainingLength 是剩余长度字段能表示的最大值（4 字节 VarInt）[MQTT-2.2.3]。
const MaxRemainingLength = 268435455

// MaxBodySize 是解码时愿意接受的最大报文剩余长度。
// 规范上限接近 256MB，这里收紧到 16MB，避免一个恶意剩余长度就让服务端分配巨量内存。
const MaxBodySize = 16 << 20

// 常见错误。调用方（broker）只需区分"协议错误 -> 断开连接"即可。
var (
	ErrMalformedPacket        = errors.New("mqtt: 报文格式错误")
	ErrRemainingLengthTooLong = errors.New("mqtt: 剩余长度超过 4 字节上限")
	ErrBodyTooLarge           = errors.New("mqtt: 报文超过服务端大小上限")
)

// Packet 是所有控制报文的公共接口。
//
// Flags 返回固定头低 4 位（只有 PUBLISH 会携带 DUP/QoS/RETAIN，PUBREL/SUBSCRIBE/UNSUBSCRIBE 固定为 2）。
// Encode 返回包含固定头和剩余长度在内的完整字节。
type Packet interface {
	Type() byte
	Flags() byte
	Encode() ([]byte, error)
	String() string
}

// TypeName 返回报文类型的中文/英文可读名字，用于日志与错误消息。
func TypeName(t byte) string {
	switch t {
	case TypeConnect:
		return "CONNECT"
	case TypeConnack:
		return "CONNACK"
	case TypePublish:
		return "PUBLISH"
	case TypePuback:
		return "PUBACK"
	case TypePubrec:
		return "PUBREC"
	case TypePubrel:
		return "PUBREL"
	case TypePubcomp:
		return "PUBCOMP"
	case TypeSubscribe:
		return "SUBSCRIBE"
	case TypeSuback:
		return "SUBACK"
	case TypeUnsubscribe:
		return "UNSUBSCRIBE"
	case TypeUnsuback:
		return "UNSUBACK"
	case TypePingreq:
		return "PINGREQ"
	case TypePingresp:
		return "PINGRESP"
	case TypeDisconnect:
		return "DISCONNECT"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", t)
	}
}

// ---------------------------------------------------------------------------
// 剩余长度（Remaining Length）VarInt [MQTT-2.2.3]
//
// 算法：每个字节低 7 位是数据，最高位是"后面还有字节"标志。
//   编码时 value % 128 取出低 7 位，value /= 128；
//   如果 value 还大于 0，就把当前字节或上 0x80 再继续。
// 1 字节：0..127；2 字节：128..16383；3 字节：16384..2097151；
// 4 字节：2097152..268435455。第 4 个字节不允许再出现延续位。
// ---------------------------------------------------------------------------

// EncodeRemainingLength 把剩余长度编码成 1~4 字节。
func EncodeRemainingLength(n int) ([]byte, error) {
	if n < 0 || n > MaxRemainingLength {
		return nil, fmt.Errorf("%w: %d", ErrRemainingLengthTooLong, n)
	}
	out := make([]byte, 0, 4)
	for {
		b := byte(n % 128)
		n /= 128
		if n > 0 {
			b |= 0x80 // 还有后续字节
		}
		out = append(out, b)
		if n == 0 {
			return out, nil
		}
	}
}

// DecodeRemainingLength 从字节切片开头解析剩余长度，返回数值与消耗的字节数。
// 用于测试与 Decode；网络读取用 readRemainingLength。
func DecodeRemainingLength(b []byte) (int, int, error) {
	value := 0
	multiplier := 1
	for i := 0; i < 4; i++ {
		if i >= len(b) {
			return 0, 0, fmt.Errorf("%w: 剩余长度被截断", ErrMalformedPacket)
		}
		encoded := b[i]
		value += int(encoded&0x7f) * multiplier
		if encoded&0x80 == 0 {
			return value, i + 1, nil
		}
		multiplier *= 128
		if i == 3 {
			// 第 4 个字节仍有延续位 -> 超过 4 字节，畸形 [MQTT-2.2.3]
			return 0, 0, ErrRemainingLengthTooLong
		}
	}
	return 0, 0, ErrRemainingLengthTooLong
}

// readRemainingLength 从流里逐字节读取剩余长度（同时把原始字节追加到 raw）。
// 注意这里必须"一个字节一个字节读"，否则会把报文体也吞掉。
func readRemainingLength(r io.Reader, raw []byte) (int, []byte, error) {
	value := 0
	multiplier := 1
	var one [1]byte
	for i := 0; i < 4; i++ {
		if _, err := io.ReadFull(r, one[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return 0, raw, fmt.Errorf("%w: 读取剩余长度时连接关闭", ErrMalformedPacket)
			}
			return 0, raw, err
		}
		encoded := one[0]
		raw = append(raw, encoded)
		value += int(encoded&0x7f) * multiplier
		if encoded&0x80 == 0 {
			return value, raw, nil
		}
		multiplier *= 128
	}
	// 读了 4 个字节仍带延续位：第 5 个字节是非法的
	return 0, raw, ErrRemainingLengthTooLong
}

// fixedHeader 把"报文类型 + 低 4 位 flags"和剩余长度拼成固定头 + 报文体。
func fixedHeader(typ byte, flags byte, body []byte) ([]byte, error) {
	rl, err := EncodeRemainingLength(len(body))
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 1+len(rl)+len(body))
	out = append(out, typ<<4|flags&0x0f)
	out = append(out, rl...)
	out = append(out, body...)
	return out, nil
}

// ReadPacket 从网络流中读取一个完整报文。
// 返回解码后的 Packet、这个报文的原始字节（给 -trace 打印十六进制用）以及错误。
//
// 读取顺序严格按规范：先读固定头第 1 字节，再读变长剩余长度，最后按长度读报文体。
func ReadPacket(r io.Reader) (Packet, []byte, error) {
	var first [1]byte
	if _, err := io.ReadFull(r, first[:]); err != nil {
		return nil, nil, err
	}
	raw := []byte{first[0]}
	pktType := first[0] >> 4
	flags := first[0] & 0x0f

	remaining, raw, err := readRemainingLength(r, raw)
	if err != nil {
		return nil, raw, err
	}
	if remaining > MaxBodySize {
		return nil, raw, fmt.Errorf("%w: 剩余长度 %d", ErrBodyTooLarge, remaining)
	}
	body := make([]byte, remaining)
	if _, err := io.ReadFull(r, body); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, raw, err
	}
	raw = append(raw, body...)
	p, err := decodeBody(pktType, flags, body)
	if err != nil {
		return nil, raw, err
	}
	return p, raw, nil
}

// Decode 从一段完整字节（单个报文）解码。字节必须刚好是一个报文，不能多也不能少。
func Decode(data []byte) (Packet, error) {
	if len(data) < 2 {
		return nil, fmt.Errorf("%w: 报文过短", ErrMalformedPacket)
	}
	pktType := data[0] >> 4
	flags := data[0] & 0x0f
	remaining, consumed, err := DecodeRemainingLength(data[1:])
	if err != nil {
		return nil, err
	}
	if remaining > MaxBodySize {
		return nil, fmt.Errorf("%w: 剩余长度 %d", ErrBodyTooLarge, remaining)
	}
	body := data[1+consumed:]
	if len(body) != remaining {
		return nil, fmt.Errorf("%w: 剩余长度声明 %d 字节，实际 %d 字节", ErrMalformedPacket, remaining, len(body))
	}
	return decodeBody(pktType, flags, body)
}

// decodeBody 校验固定头类型/flags 后分派到各报文的解码函数。
func decodeBody(pktType, flags byte, body []byte) (Packet, error) {
	switch pktType {
	case TypeConnect:
		if flags != 0 {
			return nil, fmt.Errorf("%w: CONNECT 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodeConnect(body)
	case TypeConnack:
		if flags != 0 {
			return nil, fmt.Errorf("%w: CONNACK 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodeConnack(body)
	case TypePublish:
		return decodePublish(flags, body)
	case TypePuback:
		if flags != 0 {
			return nil, fmt.Errorf("%w: PUBACK 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodePuback(body)
	case TypePubrec:
		if flags != 0 {
			return nil, fmt.Errorf("%w: PUBREC 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodePubrec(body)
	case TypePubrel:
		// [MQTT-3.6.1-1] 固定头 flags 必须为 0b0010
		if flags != 0x02 {
			return nil, fmt.Errorf("%w: PUBREL 固定头 flags 必须为 2，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodePubrel(body)
	case TypePubcomp:
		if flags != 0 {
			return nil, fmt.Errorf("%w: PUBCOMP 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodePubcomp(body)
	case TypeSubscribe:
		// [MQTT-3.8.1-1] 固定头 flags 必须为 0b0010
		if flags != 0x02 {
			return nil, fmt.Errorf("%w: SUBSCRIBE 固定头 flags 必须为 2，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodeSubscribe(body)
	case TypeSuback:
		if flags != 0 {
			return nil, fmt.Errorf("%w: SUBACK 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodeSuback(body)
	case TypeUnsubscribe:
		// [MQTT-3.10.1-1] 固定头 flags 必须为 0b0010
		if flags != 0x02 {
			return nil, fmt.Errorf("%w: UNSUBSCRIBE 固定头 flags 必须为 2，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodeUnsubscribe(body)
	case TypeUnsuback:
		if flags != 0 {
			return nil, fmt.Errorf("%w: UNSUBACK 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodeUnsuback(body)
	case TypePingreq:
		if flags != 0 {
			return nil, fmt.Errorf("%w: PINGREQ 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodePingreq(body)
	case TypePingresp:
		if flags != 0 {
			return nil, fmt.Errorf("%w: PINGRESP 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodePingresp(body)
	case TypeDisconnect:
		if flags != 0 {
			return nil, fmt.Errorf("%w: DISCONNECT 固定头 flags 必须为 0，得到 %#x", ErrMalformedPacket, flags)
		}
		return decodeDisconnect(body)
	default:
		// 类型 0 与 15 都是保留值，不允许出现 [MQTT-2.2.1]
		return nil, fmt.Errorf("%w: 未知报文类型 %d", ErrMalformedPacket, pktType)
	}
}

// ---------------------------------------------------------------------------
// 报文体读写小工具（大端序，与规范一致）
// ---------------------------------------------------------------------------

type bodyReader struct {
	b   []byte
	pos int
}

func newBodyReader(b []byte) *bodyReader { return &bodyReader{b: b} }

func (r *bodyReader) remaining() int { return len(r.b) - r.pos }

func (r *bodyReader) readByte() (byte, error) {
	if r.remaining() < 1 {
		return 0, fmt.Errorf("%w: 报文体提前结束", ErrMalformedPacket)
	}
	v := r.b[r.pos]
	r.pos++
	return v, nil
}

func (r *bodyReader) readUint16() (uint16, error) {
	if r.remaining() < 2 {
		return 0, fmt.Errorf("%w: 报文体提前结束（需要 2 字节）", ErrMalformedPacket)
	}
	v := binary.BigEndian.Uint16(r.b[r.pos : r.pos+2])
	r.pos += 2
	return v, nil
}

// readBytes 读取"两字节长度 + 内容"的二进制数据或字符串原始字节。
func (r *bodyReader) readBytes() ([]byte, error) {
	n, err := r.readUint16()
	if err != nil {
		return nil, err
	}
	if r.remaining() < int(n) {
		return nil, fmt.Errorf("%w: 声明长度 %d 超过剩余字节 %d", ErrMalformedPacket, n, r.remaining())
	}
	out := make([]byte, int(n))
	copy(out, r.b[r.pos:r.pos+int(n)])
	r.pos += int(n)
	return out, nil
}

// readString 读取 UTF-8 字符串并校验 [MQTT-1.5.3]。
func (r *bodyReader) readString() (string, error) {
	raw, err := r.readBytes()
	if err != nil {
		return "", err
	}
	if err := ValidateUTF8(raw); err != nil {
		return "", err
	}
	return string(raw), nil
}

func (r *bodyReader) readRest() []byte {
	out := make([]byte, r.remaining())
	copy(out, r.b[r.pos:])
	r.pos = len(r.b)
	return out
}

// bodyWriter 拼报文体。
type bodyWriter struct{ b []byte }

func (w *bodyWriter) writeByte(v byte) { w.b = append(w.b, v) }

func (w *bodyWriter) writeUint16(v uint16) {
	w.b = append(w.b, byte(v>>8), byte(v))
}

func (w *bodyWriter) writeBytes(raw []byte) error {
	if len(raw) > 0xffff {
		return fmt.Errorf("%w: 长度 %d 超过 65535", ErrMalformedPacket, len(raw))
	}
	w.writeUint16(uint16(len(raw)))
	w.b = append(w.b, raw...)
	return nil
}

func (w *bodyWriter) writeString(s string) error {
	// 编码前同样校验，避免产出服务端自己都不接受的报文 [MQTT-1.5.3]
	if err := ValidateUTF8([]byte(s)); err != nil {
		return err
	}
	return w.writeBytes([]byte(s))
}

func (w *bodyWriter) bytes() []byte { return w.b }

// requirePacketID 校验 packet id 非 0：QoS 1/2 与订阅类报文都必须带非 0 packet id。
func requirePacketID(id uint16) error {
	if id == 0 {
		return fmt.Errorf("%w: packet id 不能为 0", ErrMalformedPacket)
	}
	return nil
}
