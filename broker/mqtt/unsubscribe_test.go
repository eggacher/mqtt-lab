package mqtt

import (
	"reflect"
	"testing"
)

func TestUnsubscribeGolden(t *testing.T) {
	// A2 0C | 00 07 | 00 03 "a/b" | 00 03 "c/#"
	u := &Unsubscribe{PacketID: 7, Filters: []string{"a/b", "c/#"}}
	checkGolden(t, u, "A2 0C 00 07 00 03 61 2F 62 00 03 63 2F 23")

	raw := mustHex(t, "A2 0C 00 07 00 03 61 2F 62 00 03 63 2F 23")
	p, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.(*Unsubscribe).Filters, u.Filters) {
		t.Fatalf("过滤器列表解码不符: %+v", p.(*Unsubscribe).Filters)
	}
}

func TestUnsubscribeMalformed(t *testing.T) {
	expectDecodeError(t, "没有过滤器 [MQTT-3.10.3-2]", "A2 02 00 01")
	expectDecodeError(t, "packet id 为 0", "A2 05 00 00 00 01 61")
	expectDecodeError(t, "过滤器非法", "A2 06 00 01 00 03 61 23 62")
	expectDecodeError(t, "flags 不是 2 [MQTT-3.10.1-1]", "A0 05 00 01 00 01 61")
	expectEncodeError(t, "没有过滤器", &Unsubscribe{PacketID: 1})
	expectEncodeError(t, "packet id 0", &Unsubscribe{PacketID: 0, Filters: []string{"a"}})
	expectEncodeError(t, "过滤器非法", &Unsubscribe{PacketID: 1, Filters: []string{"a/#/b"}})
}
