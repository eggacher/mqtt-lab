package mqtt

import "testing"

func TestPingrespGolden(t *testing.T) {
	checkGolden(t, &Pingresp{}, "D0 00")
}

func TestPingrespMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度非 0", "D0 01 00")
	expectDecodeError(t, "flags 非 0", "D1 00")
}
