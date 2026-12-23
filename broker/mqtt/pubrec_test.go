package mqtt

import "testing"

func TestPubrecGolden(t *testing.T) {
	var p Packet = &Pubrec{PacketID: 10}
	checkGolden(t, p, "50 02 00 0A")
}

func TestPubrecMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度不是 2", "50 03 00 00 01")
	expectDecodeError(t, "packet id 为 0", "50 02 00 00")
	expectDecodeError(t, "flags 非 0", "51 02 00 01")
	expectEncodeError(t, "编码 packet id 0", &Pubrec{PacketID: 0})
}
