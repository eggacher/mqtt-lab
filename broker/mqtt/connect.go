package mqtt

import "fmt"

// CONNECT 报文 [MQTT-3.1]
//
// 固定头：0x10（类型 1，flags 必须为 0）
// 可变头：
//   Protocol Name    UTF-8 字符串 "MQTT"        [MQTT-3.1.2-1]
//   Protocol Level   1 字节，3.1.1 为 4         [MQTT-3.1.2-2]
//   Connect Flags    1 字节（见下）
//   Keep Alive       2 字节，秒
// 载荷（顺序固定）：
//   Client Identifier
//   Will Topic（仅 Will Flag=1）
//   Will Message（仅 Will Flag=1，二进制数据）
//   User Name（仅 User Name Flag=1）
//   Password（仅 Password Flag=1，二进制数据）
//
// Connect Flags 位布局：
//   bit 7 User Name | bit 6 Password | bit 5 Will Retain | bit 4-3 Will QoS
//   bit 2 Will Flag | bit 1 Clean Session | bit 0 Reserved（必须为 0）[MQTT-3.1.2-3]

// Will 是 CONNECT 里携带的遗嘱消息 [MQTT-3.1.3-9]。
type Will struct {
	Topic   string
	Payload []byte
	QoS     byte
	Retain  bool
}

// Connect 对应 CONNECT 报文。
type Connect struct {
	ProtocolName  string
	ProtocolLevel byte
	CleanSession  bool
	KeepAlive     uint16
	ClientID      string
	Will          *Will // nil 表示没有遗嘱
	Username      string
	HasUsername   bool
	Password      []byte
	HasPassword   bool
}

func (*Connect) Type() byte  { return TypeConnect }
func (*Connect) Flags() byte { return 0 }

// newConnect 返回一个填好默认协议名与级别的 CONNECT，测试与客户端可在此基础上改字段。
func NewConnect(clientID string) *Connect {
	return &Connect{ProtocolName: "MQTT", ProtocolLevel: 4, CleanSession: true, ClientID: clientID}
}

// Encode 把 Connect 编码成字节。
func (c *Connect) Encode() ([]byte, error) {
	if c.ProtocolName == "" {
		return nil, fmt.Errorf("%w: CONNECT 缺少 Protocol Name", ErrMalformedPacket)
	}
	if c.Will != nil {
		if c.Will.QoS > 2 {
			return nil, fmt.Errorf("%w: Will QoS 只能是 0/1/2", ErrMalformedPacket)
		}
		if err := ValidateTopicName(c.Will.Topic); err != nil {
			return nil, fmt.Errorf("will topic 非法: %w", err)
		}
	}
	if c.HasPassword && !c.HasUsername {
		// [MQTT-3.1.2-22] 没有 User Name Flag 时 Password Flag 必须为 0
		return nil, fmt.Errorf("%w: 设置密码时必须同时设置用户名 [MQTT-3.1.2-22]", ErrMalformedPacket)
	}

	var flags byte
	if c.CleanSession {
		flags |= 1 << 1
	}
	if c.Will != nil {
		flags |= 1 << 2
		flags |= (c.Will.QoS & 0x03) << 3
		if c.Will.Retain {
			flags |= 1 << 5
		}
	}
	if c.HasPassword {
		flags |= 1 << 6
	}
	if c.HasUsername {
		flags |= 1 << 7
	}

	var w bodyWriter
	if err := w.writeString(c.ProtocolName); err != nil {
		return nil, err
	}
	w.writeByte(c.ProtocolLevel)
	w.writeByte(flags)
	w.writeUint16(c.KeepAlive)
	if err := w.writeString(c.ClientID); err != nil {
		return nil, err
	}
	if c.Will != nil {
		if err := w.writeString(c.Will.Topic); err != nil {
			return nil, err
		}
		if err := w.writeBytes(c.Will.Payload); err != nil {
			return nil, err
		}
	}
	if c.HasUsername {
		if err := w.writeString(c.Username); err != nil {
			return nil, err
		}
	}
	if c.HasPassword {
		if err := w.writeBytes(c.Password); err != nil {
			return nil, err
		}
	}
	return fixedHeader(TypeConnect, 0, w.bytes())
}

func decodeConnect(body []byte) (*Connect, error) {
	r := newBodyReader(body)
	c := &Connect{}

	name, err := r.readString()
	if err != nil {
		return nil, err
	}
	c.ProtocolName = name

	level, err := r.readByte()
	if err != nil {
		return nil, err
	}
	c.ProtocolLevel = level

	flags, err := r.readByte()
	if err != nil {
		return nil, err
	}
	// bit 0 是保留位，必须为 0 [MQTT-3.1.2-3]
	if flags&0x01 != 0 {
		return nil, fmt.Errorf("%w: CONNECT 保留标志位必须为 0 [MQTT-3.1.2-3]", ErrMalformedPacket)
	}
	c.CleanSession = flags&(1<<1) != 0
	willFlag := flags&(1<<2) != 0
	willQoS := (flags >> 3) & 0x03
	willRetain := flags&(1<<5) != 0
	passwordFlag := flags&(1<<6) != 0
	usernameFlag := flags&(1<<7) != 0

	if willFlag {
		if willQoS == 3 {
			return nil, fmt.Errorf("%w: Will QoS 不能为 3 [MQTT-3.1.2-14]", ErrMalformedPacket)
		}
	} else {
		// [MQTT-3.1.2-13] Will Flag=0 时 Will QoS 必须为 0
		if willQoS != 0 {
			return nil, fmt.Errorf("%w: 无遗嘱时 Will QoS 必须为 0 [MQTT-3.1.2-13]", ErrMalformedPacket)
		}
		// [MQTT-3.1.2-15] Will Flag=0 时 Will Retain 必须为 0
		if willRetain {
			return nil, fmt.Errorf("%w: 无遗嘱时 Will Retain 必须为 0 [MQTT-3.1.2-15]", ErrMalformedPacket)
		}
	}
	// [MQTT-3.1.2-22] 没有用户名时不能有密码
	if passwordFlag && !usernameFlag {
		return nil, fmt.Errorf("%w: 无用户名时 Password Flag 必须为 0 [MQTT-3.1.2-22]", ErrMalformedPacket)
	}

	keepAlive, err := r.readUint16()
	if err != nil {
		return nil, err
	}
	c.KeepAlive = keepAlive

	clientID, err := r.readString()
	if err != nil {
		return nil, err
	}
	c.ClientID = clientID

	if willFlag {
		topic, err := r.readString()
		if err != nil {
			return nil, err
		}
		if err := ValidateTopicName(topic); err != nil {
			return nil, fmt.Errorf("will topic 非法: %w", err)
		}
		payload, err := r.readBytes()
		if err != nil {
			return nil, err
		}
		c.Will = &Will{Topic: topic, Payload: payload, QoS: willQoS, Retain: willRetain}
	}
	if usernameFlag {
		username, err := r.readString()
		if err != nil {
			return nil, err
		}
		c.Username = username
		c.HasUsername = true
	}
	if passwordFlag {
		password, err := r.readBytes()
		if err != nil {
			return nil, err
		}
		c.Password = password
		c.HasPassword = true
	}
	// 载荷读完还有剩余字节 -> 畸形
	if r.remaining() != 0 {
		return nil, fmt.Errorf("%w: CONNECT 尾部有 %d 字节多余数据", ErrMalformedPacket, r.remaining())
	}
	return c, nil
}
