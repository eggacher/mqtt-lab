package mqtt

import "testing"

func TestConnectGolden(t *testing.T) {
	// 手工字节：
	// 10 14                         固定头：CONNECT，剩余长度 20
	// 00 04 4D 51 54 54             协议名 "MQTT"
	// 04                            协议级别 4
	// 02                            Connect Flags：CleanSession=1
	// 00 3C                         Keep Alive = 60
	// 00 08 6D 71 74 74 2D 6C 61 62 Client Identifier = "mqtt-lab"
	c := NewConnect("mqtt-lab")
	c.KeepAlive = 60
	checkGolden(t, c, "10 14 00 04 4D 51 54 54 04 02 00 3C 00 08 6D 71 74 74 2D 6C 61 62")
}

func TestConnectGoldenWithWillAndAuth(t *testing.T) {
	// CleanSession=0, WillFlag=1, WillQoS=1, WillRetain=1, Password=1, UserName=1
	// flags = 0x80|0x40|0x20|0x08|0x04 = 0xEC
	c := NewConnect("c1")
	c.CleanSession = false
	c.KeepAlive = 10
	c.Will = &Will{Topic: "w/t", Payload: []byte("bye"), QoS: 1, Retain: true}
	c.Username = "u"
	c.HasUsername = true
	c.Password = []byte("p")
	c.HasPassword = true
	// 00 04 MQTT 04 EC 00 0A | 00 02 c1 | 00 03 w/t 00 03 bye | 00 01 u | 00 01 p
	checkGolden(t, c, "10 1E 00 04 4D 51 54 54 04 EC 00 0A 00 02 63 31 00 03 77 2F 74 00 03 62 79 65 00 01 75 00 01 70")

	// 解码后字段要完整还原
	p, err := Decode(mustHex(t, "10 1E 00 04 4D 51 54 54 04 EC 00 0A 00 02 63 31 00 03 77 2F 74 00 03 62 79 65 00 01 75 00 01 70"))
	if err != nil {
		t.Fatal(err)
	}
	got := p.(*Connect)
	if got.CleanSession || got.KeepAlive != 10 || got.ClientID != "c1" || got.Username != "u" || string(got.Password) != "p" {
		t.Fatalf("CONNECT 解码字段不符: %+v", got)
	}
	if got.Will == nil || got.Will.Topic != "w/t" || string(got.Will.Payload) != "bye" || got.Will.QoS != 1 || !got.Will.Retain {
		t.Fatalf("CONNECT Will 解码字段不符: %+v", got.Will)
	}
}

func TestConnectEmptyClientID(t *testing.T) {
	// 空 ClientId + CleanSession=1 是合法的 [MQTT-3.1.3-7]
	c := NewConnect("")
	checkGolden(t, c, "10 0C 00 04 4D 51 54 54 04 02 00 00 00 00")
}

func TestConnectMalformed(t *testing.T) {
	// 固定头 flags 非 0
	expectDecodeError(t, "flags 非 0", "11 0C 00 04 4D 51 54 54 04 02 00 00 00 00")
	// 保留标志位 bit0 = 1 [MQTT-3.1.2-3]
	expectDecodeError(t, "保留位为 1", "10 0C 00 04 4D 51 54 54 04 03 00 00 00 00")
	// Will Flag=0 但 Will QoS=1 [MQTT-3.1.2-13]
	expectDecodeError(t, "无遗嘱却有 Will QoS", "10 0C 00 04 4D 51 54 54 04 0A 00 00 00 00")
	// Will Flag=0 但 Will Retain=1 [MQTT-3.1.2-15]
	expectDecodeError(t, "无遗嘱却有 Will Retain", "10 0C 00 04 4D 51 54 54 04 22 00 00 00 00")
	// Will QoS=3 [MQTT-3.1.2-14]
	expectDecodeError(t, "Will QoS 3", "10 0C 00 04 4D 51 54 54 04 1E 00 00 00 00")
	// 密码标志但没有用户名 [MQTT-3.1.2-22]
	expectDecodeError(t, "只有密码没有用户名", "10 0C 00 04 4D 51 54 54 04 42 00 00 00 00")
	// 协议名长度不够 / 载荷被截断
	expectDecodeError(t, "载荷截断", "10 0C 00 04 4D 51 54 54 04 02 00 00 00 05 61")
	// 尾部多数据
	expectDecodeError(t, "尾部多字节", "10 0D 00 04 4D 51 54 54 04 02 00 00 00 00 FF")
	// 字符串含 U+0000 [MQTT-1.5.3-2]
	expectDecodeError(t, "ClientID 含 U+0000", "10 0E 00 04 4D 51 54 54 04 02 00 00 00 02 61 00")
	// 非法 UTF-8
	expectDecodeError(t, "协议名非法 UTF-8", "10 0C 00 04 FF FE FE FE 04 02 00 00 00 00")
}

func TestConnectEncodeValidation(t *testing.T) {
	c := NewConnect("x")
	c.Will = &Will{Topic: "a/+", Payload: []byte("x"), QoS: 1} // 遗嘱 topic 不能有通配符
	expectEncodeError(t, "遗嘱 topic 含通配符", c)

	c = NewConnect("x")
	c.Will = &Will{Topic: "a", QoS: 3} // QoS 非法
	expectEncodeError(t, "遗嘱 QoS=3", c)

	c = NewConnect("x")
	c.HasPassword = true
	c.Password = []byte("p") // 没有用户名却设置密码
	expectEncodeError(t, "无用户名设置密码", c)
}
