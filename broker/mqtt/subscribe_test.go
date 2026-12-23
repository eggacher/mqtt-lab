package mqtt

import (
	"reflect"
	"testing"
)

func TestSubscribeGolden(t *testing.T) {
	// 82 0E | 00 01 | 00 03 "a/b" 01 | 00 03 "c/#" 02
	s := &Subscribe{
		PacketID: 1,
		Subscriptions: []Subscription{
			{Filter: "a/b", QoS: 1},
			{Filter: "c/#", QoS: 2},
		},
	}
	checkGolden(t, s, "82 0E 00 01 00 03 61 2F 62 01 00 03 63 2F 23 02")

	// 解码后的过滤器和 QoS 要一一对应
	raw := mustHex(t, "82 0E 00 01 00 03 61 2F 62 01 00 03 63 2F 23 02")
	p, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.(*Subscribe).Subscriptions, s.Subscriptions) {
		t.Fatalf("订阅列表解码不符: %+v", p.(*Subscribe).Subscriptions)
	}
}

func TestSubscribeWildcardFilters(t *testing.T) {
	// 合法的过滤器写法
	valid := []string{"#", "+", "+/+", "a/+/b", "a/#", "a/b/#", "sport/tennis/+/#", "$SYS/#", "/"}
	for _, f := range valid {
		if err := ValidateTopicFilter(f); err != nil {
			t.Fatalf("过滤器 %q 应该合法: %v", f, err)
		}
	}
	// 非法的过滤器写法 [MQTT-4.7.3]
	invalid := []string{"", "sport#", "sport/#/x", "sport+", "sport/+x", "a/b+c", "a/#b", "#/a", "+/a/+x"}
	for _, f := range invalid {
		if err := ValidateTopicFilter(f); err == nil {
			t.Fatalf("过滤器 %q 应该非法", f)
		}
	}
}

func TestSubscribeMalformed(t *testing.T) {
	// 没有订阅项 [MQTT-3.8.3-3]
	expectDecodeError(t, "没有订阅项", "82 02 00 01")
	// packet id 为 0
	expectDecodeError(t, "packet id 为 0", "82 06 00 00 00 01 61 01")
	// 请求 QoS 高保留位非 0 [MQTT-3.8.3-4]
	expectDecodeError(t, "请求 QoS 字节高位非 0", "82 06 00 01 00 01 61 41")
	// 请求 QoS=3
	expectDecodeError(t, "请求 QoS=3", "82 06 00 01 00 01 61 03")
	// 过滤器非法
	expectDecodeError(t, "过滤器含非法通配符", "82 06 00 01 00 03 61 23 62 00")
	// 固定头 flags 不是 2 [MQTT-3.8.1-1]
	expectDecodeError(t, "flags=0", "80 06 00 01 00 01 61 01")
	// QoS 字节缺失
	expectDecodeError(t, "缺少 QoS 字节", "82 04 00 01 00 01 61")
}

func TestSubscribeEncodeValidation(t *testing.T) {
	expectEncodeError(t, "packet id 0", &Subscribe{PacketID: 0, Subscriptions: []Subscription{{Filter: "a", QoS: 0}}})
	expectEncodeError(t, "没有订阅项", &Subscribe{PacketID: 1})
	expectEncodeError(t, "QoS 3", &Subscribe{PacketID: 1, Subscriptions: []Subscription{{Filter: "a", QoS: 3}}})
	expectEncodeError(t, "过滤器非法", &Subscribe{PacketID: 1, Subscriptions: []Subscription{{Filter: "a/#/b", QoS: 0}}})
}
