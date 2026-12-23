package mqtt

import "testing"

func TestConnackGolden(t *testing.T) {
	// 20 02 | 01 | 00：Session Present=1，返回码 0x00
	checkGolden(t, &Connack{SessionPresent: true, ReturnCode: ConnackAccepted}, "20 02 01 00")
	// 返回码 0x02（ClientId 被拒），Session Present 必须为 0 [MQTT-3.2.2-4]
	checkGolden(t, &Connack{ReturnCode: ConnackIdentifierRejected}, "20 02 00 02")
}

func TestConnackMalformed(t *testing.T) {
	expectDecodeError(t, "剩余长度不是 2", "20 03 00 00 00")
	expectDecodeError(t, "保留位非 0", "20 02 02 00")
	expectDecodeError(t, "未知返回码", "20 02 00 09")
	expectDecodeError(t, "返回码非 0 却 SessionPresent=1", "20 02 01 05")
}

func TestConnackEncodeValidation(t *testing.T) {
	expectEncodeError(t, "返回码非 0 却 SessionPresent", &Connack{SessionPresent: true, ReturnCode: 2})
}
