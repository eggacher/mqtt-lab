package mqtt

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 测试公用小工具：黄金样例、往返编码、畸形输入
// ---------------------------------------------------------------------------

// mustHex 把带空格的十六进制字符串转成字节，方便在测试里"对着规范手抄字节"。
func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	s = strings.ReplaceAll(s, " ", "")
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("测试里的十六进制串写错了: %v", err)
	}
	return b
}

// checkGolden 验证 p 编码后等于手工字节；同时验证从手工字节解码回来与 p 一致（往返）。
func checkGolden(t *testing.T, p Packet, hexStr string) {
	t.Helper()
	want := mustHex(t, hexStr)

	got, err := p.Encode()
	if err != nil {
		t.Fatalf("Encode(%s) 返回错误: %v", TypeName(p.Type()), err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s 编码结果不符\n got: % X\nwant: % X", TypeName(p.Type()), got, want)
	}

	decoded, err := Decode(want)
	if err != nil {
		t.Fatalf("Decode(% X) 返回错误: %v", want, err)
	}
	re, err := decoded.Encode()
	if err != nil {
		t.Fatalf("解码后重新 Encode 返回错误: %v", err)
	}
	if !bytes.Equal(re, want) {
		t.Fatalf("%s 解码再编码不一致\n got: % X\nwant: % X", TypeName(p.Type()), re, want)
	}
	if decoded.String() == "" {
		t.Fatalf("%s 的 String() 不应为空", TypeName(p.Type()))
	}

	// 逐字节截断都必须返回错误，不能 panic
	for i := 0; i < len(want); i++ {
		if _, err := Decode(want[:i]); err == nil {
			t.Fatalf("%s 截断到 %d 字节仍被接受", TypeName(p.Type()), i)
		}
	}
}

// expectDecodeError 断言某段字节解码失败（畸形输入必须报错而不是 panic）。
func expectDecodeError(t *testing.T, name, hexStr string) {
	t.Helper()
	data := mustHex(t, hexStr)
	if _, err := Decode(data); err == nil {
		t.Fatalf("%s: 期望 Decode 拒绝 % X，但它被接受了", name, data)
	}
}

// expectEncodeError 断言编码失败。
func expectEncodeError(t *testing.T, name string, p Packet) {
	t.Helper()
	if _, err := p.Encode(); err == nil {
		t.Fatalf("%s: 期望 Encode 返回错误，但成功了", name)
	}
}

// ---------------------------------------------------------------------------
// 固定头与剩余长度
// ---------------------------------------------------------------------------

func TestEncodeRemainingLength(t *testing.T) {
	// 规范 2.2.3 的示例值
	cases := []struct {
		n    int
		want string
	}{
		{0, "00"},
		{127, "7F"},
		{128, "8001"},
		{16383, "FF7F"},
		{16384, "808001"},
		{2097151, "FFFF7F"},
		{2097152, "80808001"},
		{268435455, "FFFFFF7F"},
	}
	for _, c := range cases {
		got, err := EncodeRemainingLength(c.n)
		if err != nil {
			t.Fatalf("EncodeRemainingLength(%d) 错误: %v", c.n, err)
		}
		if have := hex.EncodeToString(got); !strings.EqualFold(have, c.want) {
			t.Fatalf("EncodeRemainingLength(%d) = %s, want %s", c.n, have, c.want)
		}
		// 解码回来
		val, consumed, err := DecodeRemainingLength(mustHex(t, c.want))
		if err != nil || val != c.n || consumed != len(got) {
			t.Fatalf("DecodeRemainingLength(%s) = %d,%d,%v; want %d,%d,nil", c.want, val, consumed, err, c.n, len(got))
		}
	}
	// 超长
	if _, err := EncodeRemainingLength(MaxRemainingLength + 1); !errors.Is(err, ErrRemainingLengthTooLong) {
		t.Fatalf("超过上限应返回 ErrRemainingLengthTooLong，得到 %v", err)
	}
	if _, err := EncodeRemainingLength(-1); !errors.Is(err, ErrRemainingLengthTooLong) {
		t.Fatalf("负数应返回 ErrRemainingLengthTooLong，得到 %v", err)
	}
}

func TestDecodeRemainingLengthMalformed(t *testing.T) {
	// 5 字节：4 个字节都带延续位
	if _, _, err := DecodeRemainingLength([]byte{0xff, 0xff, 0xff, 0xff, 0x7f}); !errors.Is(err, ErrRemainingLengthTooLong) {
		t.Fatalf("4 字节仍带延续位应报错，得到 %v", err)
	}
	// 截断：只有延续字节
	if _, _, err := DecodeRemainingLength([]byte{0x80}); !errors.Is(err, ErrMalformedPacket) {
		t.Fatalf("截断的剩余长度应报错，得到 %v", err)
	}
}

func TestFixedHeaderFlagsValidation(t *testing.T) {
	// 保留位/固定 flags 错误 [MQTT-2.2.2]
	cases := []struct {
		name string
		hex  string
	}{
		{"CONNECT flags=1", "11 00"},
		{"CONNACK flags=1", "21 02 00 00"},
		{"PUBACK flags=1", "41 02 00 01"},
		{"PUBREC flags=1", "51 02 00 01"},
		{"PUBREL flags=0", "60 02 00 01"},
		{"PUBREL flags=3", "63 02 00 01"},
		{"PUBCOMP flags=1", "71 02 00 01"},
		{"SUBSCRIBE flags=0", "80 05 00 01 00 01 61"},
		{"SUBSCRIBE flags=3", "83 05 00 01 00 01 61"},
		{"UNSUBSCRIBE flags=0", "A0 05 00 01 00 01 61"},
		{"UNSUBSCRIBE flags=3", "A3 05 00 01 00 01 61"},
		{"UNSUBACK flags=1", "B1 02 00 01"},
		{"PINGREQ flags=1", "C1 00"},
		{"PINGRESP flags=1", "D1 00"},
		{"DISCONNECT flags=1", "E1 00"},
		{"type 0", "00 00"},
		{"type 15", "F0 00"},
		{"PUBLISH qos3", "36 05 00 01 61 00 01"},
		{"PUBLISH qos0 dup", "38 05 00 01 61 68 69"},
	}
	for _, c := range cases {
		expectDecodeError(t, c.name, c.hex)
	}
}

func TestReadPacketStreaming(t *testing.T) {
	// 两个报文粘在一起，ReadPacket 应逐个读出并返回原始字节
	p1 := &Publish{Topic: "a", Payload: []byte("1")}
	p2 := &Puback{PacketID: 9}
	b1, _ := p1.Encode()
	b2, _ := p2.Encode()
	stream := bytes.NewReader(append(append([]byte{}, b1...), b2...))

	got1, raw1, err := ReadPacket(stream)
	if err != nil {
		t.Fatalf("ReadPacket 1: %v", err)
	}
	if got1.(*Publish).Topic != "a" || !bytes.Equal(raw1, b1) {
		t.Fatalf("第一个报文不符: %v raw=% X", got1, raw1)
	}
	got2, raw2, err := ReadPacket(stream)
	if err != nil {
		t.Fatalf("ReadPacket 2: %v", err)
	}
	if got2.(*Puback).PacketID != 9 || !bytes.Equal(raw2, b2) {
		t.Fatalf("第二个报文不符: %v raw=% X", got2, raw2)
	}
	if _, _, err := ReadPacket(stream); !errors.Is(err, io.EOF) {
		t.Fatalf("流结束后应返回 EOF，得到 %v", err)
	}
}

func TestDecodeTrailingAndOversize(t *testing.T) {
	// 剩余长度声明 2 字节但多给了 1 字节
	expectDecodeError(t, "多出字节", "D0 02 00 00")
	// 剩余长度超过 MaxBodySize
	// 剩余长度 = 16MB+1 -> 0x81 0x80 0x80 0x08
	expectDecodeError(t, "超过服务端上限", "30 81 80 80 08")
}

// TestDecodeRandomBytesNoPanic 用随机字节串狂轰 Decode，确保任何输入都不会 panic。
// （真正的模糊测试在 fuzz_test.go 的 FuzzDecode。）
func TestDecodeRandomBytesNoPanic(t *testing.T) {
	rng := rand.New(rand.NewSource(20240501))
	for i := 0; i < 5000; i++ {
		n := rng.Intn(64)
		buf := make([]byte, n)
		for j := range buf {
			buf[j] = byte(rng.Intn(256))
		}
		// 一半的样本强制首字节落在合法类型 1..14，保证能走到报文体解码
		if n > 0 && i%2 == 0 {
			buf[0] = byte((1+rng.Intn(14))<<4 | rng.Intn(16))
		}
		p, err := Decode(buf)
		if err == nil && p == nil {
			t.Fatalf("Decode 成功但返回 nil: % X", buf)
		}
	}
}
