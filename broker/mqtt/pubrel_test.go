package mqtt

import "testing"

func TestPubrelGolden(t *testing.T) {
	// PUBREL 固定头必须是 0x62 [MQTT-3.6.1-1]
	var p Packet = &Pubrel{PacketID: 10}
	checkGolden(t, p, "62 02 00 0A")
}

func TestPubrelMalformed(t *testing.T) {
	expectDecodeError(t, "flags 为 0", "60 02 00 0A")
	expectDecodeError(t, "flags 带 DUP", "6A 02 00 0A")
	expectDecodeError(t, "剩余长度不是 2", "62 03 00 00 01")
	expectDecodeError(t, "packet id 为 0", "62 02 00 00")
	expectDecodeError(t, "剩余长度为 0", "62 00")
	expectEncodeError(t, "编码 packet id 0", &Pubrel{PacketID: 0})
}
