package mqtt

import (
	"bytes"
	"strings"
	"testing"
)

func TestPublishGolden(t *testing.T) {
	// QoS 0：30 07 | 00 03 "a/b" | "hi"
	checkGolden(t, &Publish{Topic: "a/b", Payload: []byte("hi")},
		"30 07 00 03 61 2F 62 68 69")

	// QoS 1 + RETAIN：flags = 0x02|0x01 = 0x03 -> 0x33
	// 33 11 | 00 0C "sport/tennis" | 00 0A | "x"
	checkGolden(t, &Publish{QoS: 1, Retain: true, Topic: "sport/tennis", PacketID: 10, Payload: []byte("x")},
		"33 11 00 0C 73 70 6F 72 74 2F 74 65 6E 6E 69 73 00 0A 78")

	// QoS 2 + DUP：flags = 0x08|0x04 = 0x0C -> 0x3C，空 payload
	checkGolden(t, &Publish{Dup: true, QoS: 2, Topic: "t", PacketID: 1},
		"3C 05 00 01 74 00 01")
}

func TestPublishLargePayload(t *testing.T) {
	// 100KB payload 的剩余长度要占 3 字节 VarInt：100005 -> A5 8D 06（交叉验证见 cross_mochi_test.go）
	payload := bytes.Repeat([]byte("A"), 100*1024)
	p := &Publish{Topic: "big", Payload: payload}
	raw, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	// 报文总长 = 1 + VarInt(102425=0x19019 -> A5 80 06) + 102426；剩余长度 = 2 + 3 + len(payload) = 102405
	rl, n, err := DecodeRemainingLength(raw[1:])
	if err != nil || rl != 2+3+len(payload) || n != 3 {
		t.Fatalf("大 payload 剩余长度不对: rl=%d n=%d err=%v", rl, n, err)
	}
	got, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.(*Publish).Payload, payload) {
		t.Fatal("大 payload 往返后内容不一致")
	}
}

func TestPublishMalformed(t *testing.T) {
	expectDecodeError(t, "QoS 3", "36 05 00 01 61 00 01")
	expectDecodeError(t, "QoS 0 且 DUP=1 [MQTT-3.3.1-2]", "38 04 00 01 61 78")
	expectDecodeError(t, "topic 为空 [MQTT-3.3.2-1]", "30 02 00 00")
	expectDecodeError(t, "topic 含 '+' [MQTT-3.3.2-2]", "30 03 00 01 2B")
	expectDecodeError(t, "topic 含 '#' [MQTT-3.3.2-2]", "30 04 00 02 61 23")
	expectDecodeError(t, "QoS 1 缺 packet id", "32 03 00 01 61")
	expectDecodeError(t, "QoS 1 packet id=0", "32 04 00 01 61 00 00")
	expectDecodeError(t, "topic 不是合法 UTF-8", "30 03 00 01 FF")
	expectDecodeError(t, "topic 含 U+0000", "30 03 00 01 00")
	expectDecodeError(t, "topic 截断", "30 05 00 05 61 62")
}

func TestPublishEncodeValidation(t *testing.T) {
	expectEncodeError(t, "QoS 3", &Publish{QoS: 3, Topic: "a", PacketID: 1})
	expectEncodeError(t, "QoS 0 带 DUP", &Publish{Dup: true, Topic: "a"})
	expectEncodeError(t, "topic 为空", &Publish{Topic: ""})
	expectEncodeError(t, "topic 含通配符", &Publish{Topic: "a/+"})
	expectEncodeError(t, "QoS 1 无 packet id", &Publish{QoS: 1, Topic: "a"})
	expectEncodeError(t, "topic 含 U+0000", &Publish{Topic: "a\x00b"})
}

func TestPublishEmptyAndUTF8Payload(t *testing.T) {
	// payload 是二进制数据，不做 UTF-8 校验，允许空 payload 与任意字节
	p := &Publish{Topic: "bin", Payload: []byte{0x00, 0xff, 0xfe}}
	raw, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.(*Publish).Payload, p.Payload) {
		t.Fatal("二进制 payload 不一致")
	}
	// String() 里要有截断提示
	if !strings.Contains(p.String(), "payload_len=3") {
		t.Fatalf("String() 缺少 payload 长度: %s", p)
	}
}
