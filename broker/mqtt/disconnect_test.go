package mqtt

import "testing"

func TestDisconnectGolden(t *testing.T) {
	checkGolden(t, &Disconnect{}, "E0 00")
}

func TestDisconnectMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度非 0", "E0 01 00")
	expectDecodeError(t, "flags 非 0", "E1 00")
}
