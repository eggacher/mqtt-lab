package mqtt

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// UTF-8 编码字符串 [MQTT-1.5.3]
//
// 规范要求：
//   - 合法 UTF-8 (RFC 3629)；
//   - 不能包含 U+0000（字符串终止符），见 [MQTT-1.5.3-2]；
//   - 不能包含 U+D800..U+DFFF 的代理项（Go 的 utf8.Valid 已经拒绝非法 UTF-8 序列）。
// 另外检查字符串长度字段与实际内容一致（由 readString 完成）。
// ---------------------------------------------------------------------------

// ValidateUTF8 校验原始字节是否是 MQTT 允许的 UTF-8 字符串。
func ValidateUTF8(raw []byte) error {
	if !utf8.Valid(raw) {
		return fmt.Errorf("%w: 字符串不是合法 UTF-8", ErrMalformedPacket)
	}
	for _, r := range string(raw) {
		if r == 0 {
			return fmt.Errorf("%w: 字符串包含 U+0000 [MQTT-1.5.3-2]", ErrMalformedPacket)
		}
		// Go 的 range 对非法编码会给 U+FFFD，但上面 utf8.Valid 已经拦住；
		// 这里额外显式拒绝代理项范围，便于对着规范读。
		if r >= 0xd800 && r <= 0xdfff {
			return fmt.Errorf("%w: 字符串包含 UTF-16 代理项 [MQTT-1.5.3]", ErrMalformedPacket)
		}
	}
	return nil
}

// ValidateTopicName 校验 PUBLISH / Will 的 topic name。
//   - 长度至少 1 个字符 [MQTT-4.7.3-1]
//   - 不能包含通配符 '+' '#' [MQTT-3.3.2-2]
//   - 合法 UTF-8、不含 U+0000
func ValidateTopicName(topic string) error {
	if topic == "" {
		return fmt.Errorf("%w: topic 不能为空 [MQTT-4.7.3-1]", ErrMalformedPacket)
	}
	if err := ValidateUTF8([]byte(topic)); err != nil {
		return err
	}
	if strings.ContainsAny(topic, "+#") {
		return fmt.Errorf("%w: PUBLISH topic 不能包含通配符 %q [MQTT-3.3.2-2]", ErrMalformedPacket, topic)
	}
	return nil
}

// ValidateTopicFilter 校验 SUBSCRIBE / UNSUBSCRIBE 里的主题过滤器 [MQTT-4.7.3]：
//   - 至少 1 个字符；
//   - '#' 只能作为最后一层出现，且必须独占一层（"sport/#" 合法，"sport#" 非法）；
//   - '+' 必须独占一层（"sport/+/x" 合法，"sport+" 非法）。
func ValidateTopicFilter(filter string) error {
	if filter == "" {
		return fmt.Errorf("%w: topic filter 不能为空 [MQTT-4.7.3-1]", ErrMalformedPacket)
	}
	if err := ValidateUTF8([]byte(filter)); err != nil {
		return err
	}
	// 按 '/' 分层后逐层检查通配符位置 [MQTT-4.7.3]
	levels := strings.Split(filter, "/")
	for i, level := range levels {
		if strings.ContainsRune(level, '#') {
			// '#' 必须独占该层，并且是最后一层 [MQTT-4.7.3-2]
			if level != "#" || i != len(levels)-1 {
				return fmt.Errorf("%w: '#' 只能在最后一层且独占一层 %q [MQTT-4.7.3-2]", ErrMalformedPacket, filter)
			}
		}
		if strings.ContainsRune(level, '+') {
			// '+' 必须独占该层 [MQTT-4.7.3-3]
			if level != "+" {
				return fmt.Errorf("%w: '+' 必须独占一层 %q [MQTT-4.7.3-3]", ErrMalformedPacket, filter)
			}
		}
	}
	return nil
}
