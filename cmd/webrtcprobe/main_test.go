package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestEncodeOfferMatchesProtocol 检查 probe 发出的 offer 与共用合同逐字一致（字段名不能改）。
func TestEncodeOfferMatchesProtocol(t *testing.T) {
	raw, err := encodeOffer("ab12cd34", "v=0\r\n")
	if err != nil {
		t.Fatalf("encodeOffer: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["v"] != float64(1) {
		t.Errorf("v = %v, want 1", got["v"])
	}
	if got["type"] != "offer" {
		t.Errorf("type = %v, want offer", got["type"])
	}
	if got["from"] != "ab12cd34" {
		t.Errorf("from = %v, want ab12cd34", got["from"])
	}
	if got["sdp"] != "v=0\r\n" {
		t.Errorf("sdp = %v", got["sdp"])
	}
}

func TestEncodeCandidateCarriesNullMid(t *testing.T) {
	raw, err := encodeCandidate("ab12cd34", "phone", "candidate:1 1 udp 1 192.168.2.16 5000 typ host", nil, 0)
	if err != nil {
		t.Fatalf("encodeCandidate: %v", err)
	}
	// sdpMid 必须是显式的 null，而不是空字符串
	if !strings.Contains(string(raw), `"sdpMid":null`) {
		t.Errorf("candidate JSON 缺少 sdpMid:null：%s", raw)
	}
	if !strings.Contains(string(raw), `"to":"phone"`) {
		t.Errorf("candidate JSON 缺少 to:phone：%s", raw)
	}
	mid := "0"
	raw2, err := encodeCandidate("ab12cd34", "phone", "candidate:2", &mid, 1)
	if err != nil {
		t.Fatalf("encodeCandidate: %v", err)
	}
	if !strings.Contains(string(raw2), `"sdpMid":"0"`) || !strings.Contains(string(raw2), `"sdpMLineIndex":1`) {
		t.Errorf("candidate JSON 字段不对：%s", raw2)
	}
}

func TestDecodeSignal(t *testing.T) {
	answer := `{"v":1,"type":"answer","from":"phone","to":"ab12cd34","sdp":"v=0"}`
	msg, err := decodeSignal([]byte(answer))
	if err != nil {
		t.Fatalf("decodeSignal(answer): %v", err)
	}
	if msg.Type != "answer" || msg.From != "phone" || msg.To != "ab12cd34" || msg.SDP != "v=0" {
		t.Errorf("answer 解析结果不对：%+v", msg)
	}

	bye := `{"v":1,"type":"bye","from":"phone","to":"ab12cd34","reason":"replaced"}`
	msg, err = decodeSignal([]byte(bye))
	if err != nil {
		t.Fatalf("decodeSignal(bye): %v", err)
	}
	if msg.Type != "bye" || msg.Reason != "replaced" {
		t.Errorf("bye 解析结果不对：%+v", msg)
	}

	cand := `{"v":1,"type":"candidate","from":"phone","to":"ab12cd34","candidate":"candidate:1","sdpMid":null,"sdpMLineIndex":0}`
	msg, err = decodeSignal([]byte(cand))
	if err != nil {
		t.Fatalf("decodeSignal(candidate): %v", err)
	}
	if msg.SDPMid != nil {
		t.Errorf("sdpMid 应为 nil，得到 %v", *msg.SDPMid)
	}
	if msg.SDPMIdx0 == nil || *msg.SDPMIdx0 != 0 {
		t.Errorf("sdpMLineIndex 应为 0，得到 %v", msg.SDPMIdx0)
	}

	if _, err := decodeSignal([]byte(`{"v":2,"type":"answer"}`)); err == nil {
		t.Error("版本不为 1 时应报错")
	}
	if _, err := decodeSignal([]byte("not json")); err == nil {
		t.Error("非法 JSON 时应报错")
	}
}

func TestParseSDPVideoInfo(t *testing.T) {
	sdp := strings.Join([]string{
		"v=0",
		"m=audio 9 UDP/TLS/RTP/SAVPF 111",
		"a=rtpmap:111 opus/48000/2",
		"m=video 9 UDP/TLS/RTP/SAVPF 96",
		"a=rtpmap:96 VP8/90000",
		"a=rtpmap:98 H264/90000",
		"a=imageattr:96 send [x=1280,y=720]",
		"",
	}, "\r\n")
	info := parseSDPVideoInfo(sdp)
	if info.Width != 1280 || info.Height != 720 {
		t.Errorf("分辨率 = %dx%d，期望 1280x720", info.Width, info.Height)
	}
	if len(info.Codecs) != 2 || info.Codecs[0] != "VP8" || info.Codecs[1] != "H264" {
		t.Errorf("编码器 = %v，期望 [VP8 H264]", info.Codecs)
	}

	noImageAttr := "v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\na=rtpmap:96 VP8/90000\r\n"
	info = parseSDPVideoInfo(noImageAttr)
	if info.Width != 0 || info.Height != 0 {
		t.Errorf("没有 imageattr 时分辨率应为 0，得到 %dx%d", info.Width, info.Height)
	}
	if len(info.Codecs) != 1 || info.Codecs[0] != "VP8" {
		t.Errorf("编码器 = %v，期望 [VP8]", info.Codecs)
	}
}

func TestParseVP8KeyframeSize(t *testing.T) {
	// VP8 payload descriptor（S=1，无扩展）+ 关键帧头：frame tag(3) + 0x9d 0x01 0x2a + 宽高
	payload := []byte{
		0x10,             // S=1, PID=0
		0x00, 0x00, 0x00, // frame tag
		0x9d, 0x01, 0x2a, // key frame start code
		0x00, 0x05, // width = 1280 (0x0500 & 0x3fff)
		0xd0, 0x02, // height = 720 (0x02d0)
	}
	w, h, ok := parseVP8KeyframeSize(payload)
	if !ok {
		t.Fatal("解析 VP8 关键帧失败")
	}
	if w != 1280 || h != 720 {
		t.Errorf("分辨率 = %dx%d，期望 1280x720", w, h)
	}

	// 非关键帧（start code 不对）不应解析出分辨率
	notKey := []byte{0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x05, 0xd0, 0x02}
	if _, _, ok := parseVP8KeyframeSize(notKey); ok {
		t.Error("非关键帧不应解析出分辨率")
	}
	if _, _, ok := parseVP8KeyframeSize(nil); ok {
		t.Error("空载荷不应解析出分辨率")
	}
}
