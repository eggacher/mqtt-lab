package mqtt

import "testing"

func TestUnsubackGolden(t *testing.T) {
	checkGolden(t, &Unsuback{PacketID: 7}, "B0 02 00 07")
}

func TestUnsubackMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度不是 2", "B0 03 00 00 01")
	expectDecodeError(t, "packet id 为 0", "B0 02 00 00")
	expectDecodeError(t, "flags 非 0", "B1 02 00 01")
	expectEncodeError(t, "编码 packet id 0", &Unsuback{PacketID: 0})
}
