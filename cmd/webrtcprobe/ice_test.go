package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestBuildICEServersFlags(t *testing.T) {
	specs, err := buildICEServers("stun:stun.a.example:3478, stun:stun.b.example:3478", "turn:alice:secret@turn.example.com:3478?transport=udp", "")
	if err != nil {
		t.Fatalf("buildICEServers: %v", err)
	}
	if len(specs) != 3 {
		t.Fatalf("specs 数量 = %d，期望 3: %+v", len(specs), specs)
	}
	if len(specs[0].URLs) != 1 || specs[0].URLs[0] != "stun:stun.a.example:3478" {
		t.Errorf("STUN #1 = %+v", specs[0])
	}
	if len(specs[1].URLs) != 1 || specs[1].URLs[0] != "stun:stun.b.example:3478" {
		t.Errorf("STUN #2 = %+v", specs[1])
	}
	turn := specs[2]
	if len(turn.URLs) != 1 || turn.URLs[0] != "turn:turn.example.com:3478?transport=udp" {
		t.Errorf("TURN URL = %+v", turn.URLs)
	}
	if turn.Username != "alice" || turn.Credential != "secret" {
		t.Errorf("TURN 凭据 = user=%q pass=%q", turn.Username, turn.Credential)
	}
	desc := describeICEServers(specs)
	if strings.Contains(desc, "secret") {
		t.Errorf("日志描述不应泄露 credential: %q", desc)
	}
	if !strings.Contains(desc, "user=alice") {
		t.Errorf("日志描述应包含用户名: %q", desc)
	}

	// turns: 与不带 scheme 的写法
	turns, err := buildICEServers("", "turns:bob:pw@turn.example.com:443?transport=tcp", "")
	if err != nil {
		t.Fatalf("turns parse: %v", err)
	}
	if turns[0].URLs[0] != "turns:turn.example.com:443?transport=tcp" || turns[0].Username != "bob" || turns[0].Credential != "pw" {
		t.Errorf("turns 解析结果不对: %+v", turns[0])
	}

	for _, bad := range []string{"turn:alice@host:3478", "turn:alice:pw", "turn::pw@host:3478", "turn:alice:@host:3478"} {
		if _, err := buildICEServers("", bad, ""); err == nil {
			t.Errorf("非法 -turn %q 应报错", bad)
		}
	}

	empty, err := buildICEServers("", "", "")
	if err != nil || len(empty) != 0 {
		t.Errorf("空配置应得到空列表: specs=%+v err=%v", empty, err)
	}
}

func TestBuildICEServersJSON(t *testing.T) {
	raw := `[
		{"urls":"stun:stun.example.com:3478"},
		{"urls":["turn:turn.example.com:3478?transport=udp","turn:turn.example.com:443?transport=tcp"],"username":"u","credential":"p"}
	]`
	specs, err := buildICEServers("stun:ignored.example:3478", "turn:ignored:ignored@ignored:3478", raw)
	if err != nil {
		t.Fatalf("buildICEServers(json): %v", err)
	}
	if len(specs) != 2 {
		t.Fatalf("specs = %d，期望 2（json 应优先于 -stun/-turn）", len(specs))
	}
	if len(specs[0].URLs) != 1 || specs[0].URLs[0] != "stun:stun.example.com:3478" {
		t.Errorf("json STUN = %+v", specs[0])
	}
	if len(specs[1].URLs) != 2 || specs[1].URLs[1] != "turn:turn.example.com:443?transport=tcp" {
		t.Errorf("json TURN urls = %+v", specs[1].URLs)
	}
	if specs[1].Username != "u" || specs[1].Credential != "p" {
		t.Errorf("json TURN 凭据 = %+v", specs[1])
	}
	// 转成 pion 配置时 credential 要落到 Credential 字段
	pion := toPionICEServers(specs)
	if len(pion) != 2 {
		t.Fatalf("pion ICEServers = %d，期望 2", len(pion))
	}
	if pion[1].Username != "u" || pion[1].Credential != "p" {
		t.Errorf("pion ICEServer = %+v", pion[1])
	}

	for _, bad := range []string{
		`not json`,
		`[]`,
		`[{"username":"u"}]`,
		`[{"urls":[]}]`,
		`[{"urls":"stun:x","credential":123}]`,
	} {
		if _, err := buildICEServers("", "", bad); err == nil {
			t.Errorf("非法 -ice-servers-json %q 应报错", bad)
		}
	}
}

func TestEncodeOfferWithICEServers(t *testing.T) {
	raw, err := encodeOffer("ab12cd34", "v=0\r\n")
	if err != nil {
		t.Fatalf("encodeOffer: %v", err)
	}
	if strings.Contains(string(raw), "iceServers") {
		t.Errorf("未配置 ICE 服务器时不应带 iceServers（向后兼容）: %s", raw)
	}

	specs := []iceServerSpec{
		{URLs: []string{"stun:stun.example.com:3478"}},
		{URLs: []string{"turn:turn.example.com:3478?transport=udp", "turn:turn.example.com:443?transport=tcp"}, Username: "u", Credential: "p"},
	}
	raw, err = encodeOffer("ab12cd34", "v=0\r\n", specs)
	if err != nil {
		t.Fatalf("encodeOffer(ice): %v", err)
	}
	var got struct {
		V          int               `json:"v"`
		Type       string            `json:"type"`
		From       string            `json:"from"`
		SDP        string            `json:"sdp"`
		ICEServers []json.RawMessage `json:"iceServers"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal offer: %v", err)
	}
	if got.V != 1 || got.Type != "offer" || got.From != "ab12cd34" || got.SDP != "v=0\r\n" {
		t.Errorf("offer 基础字段不对: %+v", got)
	}
	if len(got.ICEServers) != 2 {
		t.Fatalf("iceServers 数量 = %d，期望 2: %s", len(got.ICEServers), raw)
	}
	if !strings.Contains(string(got.ICEServers[0]), `"urls":"stun:stun.example.com:3478"`) {
		t.Errorf("单 URL 应序列化为字符串: %s", got.ICEServers[0])
	}
	if !strings.Contains(string(got.ICEServers[1]), `"username":"u"`) || !strings.Contains(string(got.ICEServers[1]), `"credential":"p"`) {
		t.Errorf("TURN 凭据缺失: %s", got.ICEServers[1])
	}
}

func TestParseCandidateStringAndConclusion(t *testing.T) {
	host := parseCandidateString("candidate:1 1 udp 2122260223 192.168.2.16 50000 typ host generation 0")
	if host == nil {
		t.Fatal("host candidate 解析失败")
	}
	if host.Type != "host" || host.Address != "192.168.2.16" || host.Port != "50000" || host.Protocol != "udp" {
		t.Errorf("host 解析结果 = %+v", host)
	}
	if got := formatCandidateInfo(host); got != "host 192.168.2.16:50000 udp" {
		t.Errorf("host 格式化 = %q", got)
	}

	srflx := parseCandidateString("candidate:2 1 udp 1686052607 203.0.113.5 40000 typ srflx raddr 192.168.2.16 rport 50000 generation 0")
	if srflx == nil || srflx.Type != "srflx" || srflx.Raddr != "192.168.2.16" || srflx.Rport != "50000" {
		t.Fatalf("srflx 解析结果 = %+v", srflx)
	}
	if got := formatCandidateInfo(srflx); got != "srflx 203.0.113.5:40000 udp（raddr 192.168.2.16:50000）" {
		t.Errorf("srflx 格式化 = %q", got)
	}

	relay := parseCandidateString("candidate:3 1 tcp 1518280447 198.51.100.9 3478 typ relay raddr 203.0.113.5 rport 40000 tcptype active")
	if relay == nil || relay.Type != "relay" || relay.Protocol != "tcp" {
		t.Fatalf("relay 解析结果 = %+v", relay)
	}
	if parseCandidateString("not a candidate") != nil {
		t.Error("非法 candidate 应返回 nil")
	}

	cases := []struct {
		local, remote, want string
	}{
		{"host", "host", "局域网直连"},
		{"host", "srflx", "打洞直连"},
		{"srflx", "prflx", "打洞直连"},
		{"relay", "host", "TURN 中继"},
		{"srflx", "relay", "TURN 中继"},
		{"", "host", "等待 ICE 连通后判断"},
	}
	for _, c := range cases {
		if got := concludePair(c.local, c.remote); got != c.want {
			t.Errorf("concludePair(%q,%q) = %q，期望 %q", c.local, c.remote, got, c.want)
		}
	}
}

func TestExtractSelectedPairFromStats(t *testing.T) {
	local := webrtc.ICECandidateStats{
		Type:          webrtc.StatsTypeLocalCandidate,
		ID:            "L1",
		IP:            "192.168.2.16",
		Port:          50000,
		Protocol:      "udp",
		CandidateType: webrtc.ICECandidateTypeHost,
	}
	remote := webrtc.ICECandidateStats{
		Type:          webrtc.StatsTypeRemoteCandidate,
		ID:            "R1",
		IP:            "192.168.2.20",
		Port:          50001,
		Protocol:      "udp",
		CandidateType: webrtc.ICECandidateTypeHost,
	}
	pair := webrtc.ICECandidatePairStats{
		Type:                 webrtc.StatsTypeCandidatePair,
		ID:                   "CP1",
		TransportID:          "T1",
		LocalCandidateID:     "L1",
		RemoteCandidateID:    "R1",
		State:                webrtc.StatsICECandidatePairStateSucceeded,
		Nominated:            true,
		CurrentRoundTripTime: 0.008,
		BytesSent:            1234,
		BytesReceived:        5678,
	}
	report := webrtc.StatsReport{
		"T1":  webrtc.TransportStats{Type: webrtc.StatsTypeTransport, ID: "T1", SelectedCandidatePairID: "CP1"},
		"CP1": pair,
		"L1":  local,
		"R1":  remote,
	}
	got := extractSelectedPairFromStats(report)
	if got == nil {
		t.Fatal("应提取到选中的候选对")
	}
	if got.LocalID != "L1" || got.RemoteID != "R1" || got.LocalType != "host" || got.RemoteType != "host" {
		t.Errorf("候选对字段不对: %+v", got)
	}
	if got.LocalText != "host 192.168.2.16:50000 udp" || got.RemoteText != "host 192.168.2.20:50001 udp" {
		t.Errorf("候选地址格式化不对: local=%q remote=%q", got.LocalText, got.RemoteText)
	}
	if got.RTTMs < 7.9 || got.RTTMs > 8.1 {
		t.Errorf("RTT = %.2f ms，期望约 8ms", got.RTTMs)
	}
	if got.BytesSent != 1234 || got.BytesReceived != 5678 || !got.Selected || !got.Nominated {
		t.Errorf("统计字段不对: %+v", got)
	}
	if conclusion := concludePair(got.LocalType, got.RemoteType); conclusion != "局域网直连" {
		t.Errorf("结论 = %q，期望 局域网直连", conclusion)
	}

	// 没有 transport.SelectedCandidatePairID 时退回 nominated+succeeded
	reportNoTransport := webrtc.StatsReport{
		"CP1": pair,
		"L1":  local,
		"R1":  remote,
	}
	got = extractSelectedPairFromStats(reportNoTransport)
	if got == nil || !got.Selected || !got.Nominated || got.RTTMs < 7.9 {
		t.Errorf("nominated 回退逻辑不对: %+v", got)
	}

	// relay 候选 → TURN 中继
	relayLocal := local
	relayLocal.CandidateType = webrtc.ICECandidateTypeRelay
	got = extractSelectedPairFromStats(webrtc.StatsReport{"CP1": pair, "L1": relayLocal, "R1": remote})
	if got == nil || concludePair(got.LocalType, got.RemoteType) != "TURN 中继" {
		t.Errorf("relay 结论不对: %+v", got)
	}

	if extractSelectedPairFromStats(webrtc.StatsReport{}) != nil {
		t.Error("空 stats 应返回 nil")
	}
}
