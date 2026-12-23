package mqtt

import "testing"

func TestSubackGolden(t *testing.T) {
	// 90 04 | 00 01 | 01 80：第一个订阅授予 QoS 1，第二个失败
	s := &Suback{PacketID: 1, ReturnCodes: []byte{0x01, SubackFailure}}
	checkGolden(t, s, "90 04 00 01 01 80")
}

func TestSubackMalformed(t *testing.T) {
	expectDecodeError(t, "没有返回码", "90 02 00 01")
	expectDecodeError(t, "返回码非法", "90 03 00 01 03")
	expectDecodeError(t, "packet id 为 0", "90 03 00 00 00")
	expectDecodeError(t, "flags 非 0", "91 03 00 01 00")
	expectEncodeError(t, "没有返回码", &Suback{PacketID: 1})
	expectEncodeError(t, "返回码非法", &Suback{PacketID: 1, ReturnCodes: []byte{0x03}})
	expectEncodeError(t, "packet id 0", &Suback{PacketID: 0, ReturnCodes: []byte{0}})
}
