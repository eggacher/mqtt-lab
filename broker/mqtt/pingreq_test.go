package mqtt

import "testing"

func TestPingreqGolden(t *testing.T) {
	checkGolden(t, &Pingreq{}, "C0 00")
}

func TestPingreqMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度非 0", "C0 01 00")
	expectDecodeError(t, "flags 非 0", "C1 00")
}
