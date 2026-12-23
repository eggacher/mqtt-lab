package mqtt

import (
	"bytes"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	mochipk "github.com/mochi-mqtt/server/v2/packets"
)

// 交叉验证：用 mochi-mqtt 的 packets 包（业界在用的 MQTT 实现）当参照，
// 证明我们手写的 Encode/Decode 不是"自己跟自己对答案"。
//
// 两个方向都比对：
//   1. 我们的 Encode 出的字节 == mochi 对等报文 Encode 出的字节；再用 mochi 解码，字段一致。
//   2. mochi Encode 出的字节，用我们的 Decode 解回来，字段一致。
// 下面还有随机生成 200+ 组报文做同样的往返。

// mochiEncode 用 mochi 的 packets 包把一个报文编码成完整字节（MQTT 3.1.1）。
func mochiEncode(pk mochipk.Packet) ([]byte, error) {
	pk.ProtocolVersion = 4
	var buf bytes.Buffer
	var err error
	switch pk.FixedHeader.Type {
	case mochipk.Connect:
		err = pk.ConnectEncode(&buf)
	case mochipk.Connack:
		err = pk.ConnackEncode(&buf)
	case mochipk.Publish:
		err = pk.PublishEncode(&buf)
	case mochipk.Puback:
		err = pk.PubackEncode(&buf)
	case mochipk.Pubrec:
		err = pk.PubrecEncode(&buf)
	case mochipk.Pubrel:
		err = pk.PubrelEncode(&buf)
	case mochipk.Pubcomp:
		err = pk.PubcompEncode(&buf)
	case mochipk.Subscribe:
		err = pk.SubscribeEncode(&buf)
	case mochipk.Suback:
		err = pk.SubackEncode(&buf)
	case mochipk.Unsubscribe:
		err = pk.UnsubscribeEncode(&buf)
	case mochipk.Unsuback:
		err = pk.UnsubackEncode(&buf)
	case mochipk.Pingreq:
		err = pk.PingreqEncode(&buf)
	case mochipk.Pingresp:
		err = pk.PingrespEncode(&buf)
	case mochipk.Disconnect:
		err = pk.DisconnectEncode(&buf)
	default:
		err = fmt.Errorf("mochi: 不支持的报文类型 %d", pk.FixedHeader.Type)
	}
	return buf.Bytes(), err
}

// mochiDecode 用 mochi 的 packets 包解码一段完整字节。
// mochi 的网络读取拆在 Client.ReadFixedHeader/ReadPacket 里，这里按同样步骤手工拼起来。
func mochiDecode(raw []byte) (mochipk.Packet, error) {
	var pk mochipk.Packet
	if len(raw) < 2 {
		return pk, fmt.Errorf("mochi: 报文太短")
	}
	fh := mochipk.FixedHeader{}
	if err := fh.Decode(raw[0]); err != nil {
		return pk, err
	}
	remaining, n, err := mochipk.DecodeLength(bytes.NewReader(raw[1:]))
	if err != nil {
		return pk, err
	}
	body := raw[1+n:]
	if len(body) != remaining {
		return pk, fmt.Errorf("mochi: 剩余长度 %d 与实际 %d 不符", remaining, len(body))
	}
	fh.Remaining = remaining
	pk = mochipk.Packet{FixedHeader: fh, ProtocolVersion: 4}
	switch fh.Type {
	case mochipk.Connect:
		err = pk.ConnectDecode(body)
	case mochipk.Connack:
		err = pk.ConnackDecode(body)
	case mochipk.Publish:
		err = pk.PublishDecode(body)
	case mochipk.Puback:
		err = pk.PubackDecode(body)
	case mochipk.Pubrec:
		err = pk.PubrecDecode(body)
	case mochipk.Pubrel:
		err = pk.PubrelDecode(body)
	case mochipk.Pubcomp:
		err = pk.PubcompDecode(body)
	case mochipk.Subscribe:
		err = pk.SubscribeDecode(body)
	case mochipk.Suback:
		err = pk.SubackDecode(body)
	case mochipk.Unsubscribe:
		err = pk.UnsubscribeDecode(body)
	case mochipk.Unsuback:
		err = pk.UnsubackDecode(body)
	case mochipk.Pingreq, mochipk.Pingresp, mochipk.Disconnect:
		// 没有报文体
	default:
		err = fmt.Errorf("mochi: 不支持的报文类型 %d", fh.Type)
	}
	return pk, err
}

func cloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return append([]byte(nil), b...)
}

// toMochi 把我们的报文转成 mochi 的 Packet（MQTT 3.1.1，ProtocolVersion=4）。
func toMochi(p Packet) mochipk.Packet {
	switch v := p.(type) {
	case *Connect:
		c := mochipk.ConnectParams{
			ProtocolName:     []byte(v.ProtocolName),
			ClientIdentifier: v.ClientID,
			Clean:            v.CleanSession,
			Keepalive:        v.KeepAlive,
			Username:         []byte(v.Username),
			UsernameFlag:     v.HasUsername,
			Password:         cloneBytes(v.Password),
			PasswordFlag:     v.HasPassword,
		}
		if v.Will != nil {
			c.WillFlag = true
			c.WillTopic = v.Will.Topic
			c.WillPayload = cloneBytes(v.Will.Payload)
			c.WillQos = v.Will.QoS
			c.WillRetain = v.Will.Retain
		}
		return mochipk.Packet{
			FixedHeader:     mochipk.FixedHeader{Type: mochipk.Connect},
			ProtocolVersion: v.ProtocolLevel,
			Connect:         c,
		}
	case *Connack:
		return mochipk.Packet{
			FixedHeader:    mochipk.FixedHeader{Type: mochipk.Connack},
			SessionPresent: v.SessionPresent,
			ReasonCode:     v.ReturnCode,
		}
	case *Publish:
		return mochipk.Packet{
			FixedHeader: mochipk.FixedHeader{
				Type:   mochipk.Publish,
				Qos:    v.QoS,
				Dup:    v.Dup,
				Retain: v.Retain,
			},
			TopicName: v.Topic,
			PacketID:  v.PacketID,
			Payload:   cloneBytes(v.Payload),
		}
	case *Puback:
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Puback}, PacketID: v.PacketID}
	case *Pubrec:
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Pubrec}, PacketID: v.PacketID}
	case *Pubrel:
		// mochi 用 FixedHeader.Qos=1 表示 fixed header flags = 0b0010
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Pubrel, Qos: 1}, PacketID: v.PacketID}
	case *Pubcomp:
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Pubcomp}, PacketID: v.PacketID}
	case *Subscribe:
		filters := make(mochipk.Subscriptions, 0, len(v.Subscriptions))
		for _, s := range v.Subscriptions {
			filters = append(filters, mochipk.Subscription{Filter: s.Filter, Qos: s.QoS})
		}
		return mochipk.Packet{
			FixedHeader: mochipk.FixedHeader{Type: mochipk.Subscribe, Qos: 1},
			PacketID:    v.PacketID,
			Filters:     filters,
		}
	case *Suback:
		return mochipk.Packet{
			FixedHeader: mochipk.FixedHeader{Type: mochipk.Suback},
			PacketID:    v.PacketID,
			ReasonCodes: append([]byte(nil), v.ReturnCodes...),
		}
	case *Unsubscribe:
		filters := make(mochipk.Subscriptions, 0, len(v.Filters))
		for _, f := range v.Filters {
			filters = append(filters, mochipk.Subscription{Filter: f})
		}
		return mochipk.Packet{
			FixedHeader: mochipk.FixedHeader{Type: mochipk.Unsubscribe, Qos: 1},
			PacketID:    v.PacketID,
			Filters:     filters,
		}
	case *Unsuback:
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Unsuback}, PacketID: v.PacketID}
	case *Pingreq:
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Pingreq}}
	case *Pingresp:
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Pingresp}}
	case *Disconnect:
		return mochipk.Packet{FixedHeader: mochipk.FixedHeader{Type: mochipk.Disconnect}}
	default:
		panic(fmt.Sprintf("toMochi: 未知报文类型 %T", p))
	}
}

// fromMochi 把 mochi 解码得到的 Packet 转回我们的结构。
func fromMochi(mp mochipk.Packet) Packet {
	switch mp.FixedHeader.Type {
	case mochipk.Connect:
		c := &Connect{
			ProtocolName:  string(mp.Connect.ProtocolName),
			ProtocolLevel: mp.ProtocolVersion,
			CleanSession:  mp.Connect.Clean,
			KeepAlive:     mp.Connect.Keepalive,
			ClientID:      mp.Connect.ClientIdentifier,
			Username:      string(mp.Connect.Username),
			HasUsername:   mp.Connect.UsernameFlag,
			Password:      cloneBytes(mp.Connect.Password),
			HasPassword:   mp.Connect.PasswordFlag,
		}
		if mp.Connect.WillFlag {
			c.Will = &Will{
				Topic:   mp.Connect.WillTopic,
				Payload: cloneBytes(mp.Connect.WillPayload),
				QoS:     mp.Connect.WillQos,
				Retain:  mp.Connect.WillRetain,
			}
		}
		return c
	case mochipk.Connack:
		return &Connack{SessionPresent: mp.SessionPresent, ReturnCode: mp.ReasonCode}
	case mochipk.Publish:
		return &Publish{
			Dup:      mp.FixedHeader.Dup,
			QoS:      mp.FixedHeader.Qos,
			Retain:   mp.FixedHeader.Retain,
			Topic:    mp.TopicName,
			PacketID: mp.PacketID,
			Payload:  cloneBytes(mp.Payload),
		}
	case mochipk.Puback:
		return &Puback{PacketID: mp.PacketID}
	case mochipk.Pubrec:
		return &Pubrec{PacketID: mp.PacketID}
	case mochipk.Pubrel:
		return &Pubrel{PacketID: mp.PacketID}
	case mochipk.Pubcomp:
		return &Pubcomp{PacketID: mp.PacketID}
	case mochipk.Subscribe:
		subs := make([]Subscription, 0, len(mp.Filters))
		for _, f := range mp.Filters {
			subs = append(subs, Subscription{Filter: f.Filter, QoS: f.Qos})
		}
		return &Subscribe{PacketID: mp.PacketID, Subscriptions: subs}
	case mochipk.Suback:
		codes := append([]byte(nil), mp.ReasonCodes...)
		if len(codes) == 0 {
			codes = nil
		}
		return &Suback{PacketID: mp.PacketID, ReturnCodes: codes}
	case mochipk.Unsubscribe:
		filters := make([]string, 0, len(mp.Filters))
		for _, f := range mp.Filters {
			filters = append(filters, f.Filter)
		}
		return &Unsubscribe{PacketID: mp.PacketID, Filters: filters}
	case mochipk.Unsuback:
		return &Unsuback{PacketID: mp.PacketID}
	case mochipk.Pingreq:
		return &Pingreq{}
	case mochipk.Pingresp:
		return &Pingresp{}
	case mochipk.Disconnect:
		return &Disconnect{}
	default:
		panic(fmt.Sprintf("fromMochi: 未知报文类型 %d", mp.FixedHeader.Type))
	}
}

// normalize 把空切片统一成 nil，方便用 reflect.DeepEqual 比较字段。
func normalize(p Packet) Packet {
	switch v := p.(type) {
	case *Connect:
		cp := *v
		if len(cp.Password) == 0 {
			cp.Password = nil
		}
		if cp.Will != nil {
			w := *cp.Will
			if len(w.Payload) == 0 {
				w.Payload = nil
			}
			cp.Will = &w
		}
		return &cp
	case *Publish:
		cp := *v
		if len(cp.Payload) == 0 {
			cp.Payload = nil
		}
		return &cp
	case *Suback:
		cp := *v
		if len(cp.ReturnCodes) == 0 {
			cp.ReturnCodes = nil
		}
		return &cp
	default:
		return p
	}
}

// crossCheck 做完整的双向交叉验证。
func crossCheck(t *testing.T, our Packet) {
	t.Helper()
	our = normalize(our)
	mp := toMochi(our)

	// --- 方向 1：我们编码 -> mochi 解码 ---
	ourBytes, err := our.Encode()
	if err != nil {
		t.Fatalf("%s 我们的 Encode 失败: %v", TypeName(our.Type()), err)
	}
	mochiBytes, err := mochiEncode(mp)
	if err != nil {
		t.Fatalf("%s mochi Encode 失败: %v", TypeName(our.Type()), err)
	}
	if !bytes.Equal(ourBytes, mochiBytes) {
		t.Fatalf("%s 编码字节与 mochi 不一致\n ours: % X\nmochi: % X", TypeName(our.Type()), ourBytes, mochiBytes)
	}
	decodedByMochi, err := mochiDecode(ourBytes)
	if err != nil {
		t.Fatalf("%s 用 mochi 解码我们的字节失败: %v (bytes=% X)", TypeName(our.Type()), err, ourBytes)
	}
	if got := normalize(fromMochi(decodedByMochi)); !reflect.DeepEqual(got, our) {
		t.Fatalf("%s 经 mochi 解码后字段不一致\n got: %+v\nwant: %+v", TypeName(our.Type()), got, our)
	}

	// --- 方向 2：mochi 编码 -> 我们解码 ---
	decodedByUs, err := Decode(mochiBytes)
	if err != nil {
		t.Fatalf("%s 用我们的 Decode 解码 mochi 字节失败: %v (bytes=% X)", TypeName(our.Type()), err, mochiBytes)
	}
	if got := normalize(decodedByUs); !reflect.DeepEqual(got, our) {
		t.Fatalf("%s 解码 mochi 字节后字段不一致\n got: %+v\nwant: %+v", TypeName(our.Type()), got, our)
	}
}

// samplePackets 覆盖全部 14 种报文的固定样例（含遗嘱/用户名密码/多过滤器/大 payload）。
func samplePackets() []Packet {
	return []Packet{
		func() *Connect {
			c := NewConnect("mqtt-lab")
			c.KeepAlive = 60
			return c
		}(),
		func() *Connect {
			c := NewConnect("c1")
			c.CleanSession = false
			c.KeepAlive = 10
			c.Will = &Will{Topic: "w/t", Payload: []byte("bye"), QoS: 1, Retain: true}
			c.Username = "u"
			c.HasUsername = true
			c.Password = []byte("p")
			c.HasPassword = true
			return c
		}(),
		&Connack{SessionPresent: true, ReturnCode: ConnackAccepted},
		&Connack{ReturnCode: ConnackIdentifierRejected},
		&Publish{Topic: "a/b", Payload: []byte("hi")},
		&Publish{QoS: 1, Retain: true, Topic: "sport/tennis", PacketID: 10, Payload: []byte("x")},
		&Publish{Dup: true, QoS: 2, Topic: "t", PacketID: 1},
		&Puback{PacketID: 10},
		&Pubrec{PacketID: 10},
		&Pubrel{PacketID: 10},
		&Pubcomp{PacketID: 10},
		&Subscribe{PacketID: 1, Subscriptions: []Subscription{{Filter: "a/b", QoS: 1}, {Filter: "c/#", QoS: 2}}},
		&Suback{PacketID: 1, ReturnCodes: []byte{0x01, SubackFailure}},
		&Unsubscribe{PacketID: 7, Filters: []string{"a/b", "c/#"}},
		&Unsuback{PacketID: 7},
		&Pingreq{},
		&Pingresp{},
		&Disconnect{},
	}
}

func TestCrossGoldenWithMochi(t *testing.T) {
	for _, p := range samplePackets() {
		t.Run(TypeName(p.Type()), func(t *testing.T) { crossCheck(t, p) })
	}
}

// 随机字段生成器：所有字段都限制在合法取值范围内，保证 mochi 也能接受。
type randGen struct{ *rand.Rand }

func (g randGen) topic() string {
	levels := 1 + g.Intn(4)
	b := ""
	alphabet := []string{"a", "b", "sport", "tennis", "room1", "temp", "x", "01"}
	for i := 0; i < levels; i++ {
		if i > 0 {
			b += "/"
		}
		b += alphabet[g.Intn(len(alphabet))]
	}
	return b
}

func (g randGen) filter() string {
	levels := 1 + g.Intn(4)
	b := ""
	parts := []string{"a", "b", "sport", "+", "room1", "temp"}
	for i := 0; i < levels; i++ {
		if i > 0 {
			b += "/"
		}
		p := parts[g.Intn(len(parts))]
		// '#' 只能放最后一层
		if i == levels-1 && g.Intn(4) == 0 {
			p = "#"
		}
		b += p
	}
	return b
}

func (g randGen) payload() []byte {
	n := g.Intn(40)
	if g.Intn(10) == 0 {
		n = 200 + g.Intn(200)
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(g.Intn(256))
	}
	return b
}

func (g randGen) id(max int) string {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"
	n := 1 + g.Intn(max)
	b := make([]byte, n)
	for i := range b {
		b[i] = chars[g.Intn(len(chars))]
	}
	return string(b)
}

func (g randGen) bool() bool { return g.Intn(2) == 0 }

func (g randGen) packetID() uint16 { return uint16(1 + g.Intn(65535)) }

func (g randGen) onePacket() Packet {
	switch g.Intn(14) {
	case 0: // CONNECT
		c := &Connect{
			ProtocolName:  "MQTT",
			ProtocolLevel: 4,
			CleanSession:  g.bool(),
			KeepAlive:     uint16(g.Intn(3600)),
			ClientID:      g.id(20),
		}
		// 空 ClientId 只允许配 CleanSession=1（否则 broker 会拒绝，但编码本身合法）
		if c.ClientID == "" {
			c.CleanSession = true
		}
		if g.bool() {
			c.Will = &Will{Topic: g.topic(), Payload: g.payload(), QoS: byte(g.Intn(3)), Retain: g.bool()}
		}
		if g.bool() {
			c.HasUsername = true
			c.Username = g.id(12)
			if g.bool() {
				c.HasPassword = true
				c.Password = g.payload()
			}
		}
		return c
	case 1: // CONNACK
		code := byte(0)
		present := false
		if g.Intn(3) == 0 {
			code = byte(1 + g.Intn(5))
		} else {
			present = g.bool()
		}
		return &Connack{SessionPresent: present, ReturnCode: code}
	case 2: // PUBLISH
		qos := byte(g.Intn(3))
		p := &Publish{
			QoS:     qos,
			Retain:  g.bool(),
			Topic:   g.topic(),
			Payload: g.payload(),
		}
		if qos > 0 {
			p.PacketID = g.packetID()
			p.Dup = g.bool()
		}
		return p
	case 3:
		return &Puback{PacketID: g.packetID()}
	case 4:
		return &Pubrec{PacketID: g.packetID()}
	case 5:
		return &Pubrel{PacketID: g.packetID()}
	case 6:
		return &Pubcomp{PacketID: g.packetID()}
	case 7: // SUBSCRIBE
		n := 1 + g.Intn(3)
		subs := make([]Subscription, 0, n)
		for i := 0; i < n; i++ {
			subs = append(subs, Subscription{Filter: g.filter(), QoS: byte(g.Intn(3))})
		}
		return &Subscribe{PacketID: g.packetID(), Subscriptions: subs}
	case 8: // SUBACK
		n := 1 + g.Intn(4)
		codes := make([]byte, n)
		choices := []byte{0x00, 0x01, 0x02, SubackFailure}
		for i := range codes {
			codes[i] = choices[g.Intn(len(choices))]
		}
		return &Suback{PacketID: g.packetID(), ReturnCodes: codes}
	case 9: // UNSUBSCRIBE
		n := 1 + g.Intn(3)
		filters := make([]string, 0, n)
		for i := 0; i < n; i++ {
			filters = append(filters, g.filter())
		}
		return &Unsubscribe{PacketID: g.packetID(), Filters: filters}
	case 10:
		return &Unsuback{PacketID: g.packetID()}
	case 11:
		return &Pingreq{}
	case 12:
		return &Pingresp{}
	default:
		return &Disconnect{}
	}
}

// TestCrossRandomWithMochi 随机生成 224 组报文（14 种类型 × 16 组）做双向交叉验证。
func TestCrossRandomWithMochi(t *testing.T) {
	rng := &randGen{rand.New(rand.NewSource(20261223))}
	const perType = 16
	total := 0
	seen := map[byte]int{}
	for i := 0; i < 14*perType; i++ {
		p := rng.onePacket()
		seen[p.Type()]++
		total++
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("交叉验证 %s 时 panic: %v (%+v)", TypeName(p.Type()), r, p)
				}
			}()
			crossCheck(t, p)
		}()
	}
	if total < 200 {
		t.Fatalf("交叉验证样本数 = %d，应 >= 200", total)
	}
	if len(seen) != 14 {
		t.Fatalf("只覆盖了 %d 种报文，应覆盖全部 14 种", len(seen))
	}
	t.Logf("交叉验证通过：%d 组随机报文 + %d 组固定样例，覆盖全部 14 种报文，字节与字段均与 mochi 一致", total, len(samplePackets()))
}

// TestRemainingLengthCrossMochi 单独核对剩余长度 VarInt 与 mochi 的 DecodeLength 一致。
func TestRemainingLengthCrossMochi(t *testing.T) {
	values := []int{0, 1, 127, 128, 16383, 16384, 2097151, 2097152, 100005, MaxRemainingLength}
	for _, v := range values {
		ours, err := EncodeRemainingLength(v)
		if err != nil {
			t.Fatalf("EncodeRemainingLength(%d): %v", v, err)
		}
		// 用 mochi 的 DecodeLength 读我们的编码
		n, bu, err := mochipk.DecodeLength(bytes.NewReader(ours))
		if err != nil || n != v || bu != len(ours) {
			t.Fatalf("mochi DecodeLength(% X) = %d,%d,%v；期望 %d,%d", ours, n, bu, err, v, len(ours))
		}
		// 反过来：用 mochi 编码（借助 FixedHeader.Encode）再让我们解码
		fh := mochipk.FixedHeader{Type: mochipk.Pingreq, Remaining: v}
		var buf bytes.Buffer
		fh.Encode(&buf)
		raw := buf.Bytes()
		got, consumed, err := DecodeRemainingLength(raw[1:])
		if err != nil || got != v || consumed != len(ours) {
			t.Fatalf("我们 DecodeRemainingLength(% X) = %d,%d,%v；期望 %d,%d", raw[1:], got, consumed, err, v, len(ours))
		}
	}
}
