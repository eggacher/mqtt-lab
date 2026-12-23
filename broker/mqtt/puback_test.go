package mqtt

import "testing"

func TestPubackGolden(t *testing.T) {
	var p Packet = &Puback{PacketID: 10}
	checkGolden(t, p, "40 02 00 0A")
}

func TestPubackMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度不是 2", "40 03 00 00 01")
	expectDecodeError(t, "packet id 为 0", "40 02 00 00")
	expectDecodeError(t, "剩余长度为 0", "40 00")
	expectDecodeError(t, "flags 非 0", "41 02 00 01")
	expectEncodeError(t, "编码 packet id 0", &Puback{PacketID: 0})
}
