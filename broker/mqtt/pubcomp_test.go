package mqtt

import "testing"

func TestPubcompGolden(t *testing.T) {
	var p Packet = &Pubcomp{PacketID: 10}
	checkGolden(t, p, "70 02 00 0A")
}

func TestPubcompMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度不是 2", "70 03 00 00 01")
	expectDecodeError(t, "packet id 为 0", "70 02 00 00")
	expectDecodeError(t, "flags 非 0", "71 02 00 01")
	expectEncodeError(t, "编码 packet id 0", &Pubcomp{PacketID: 0})
}
