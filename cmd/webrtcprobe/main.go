// Command webrtcprobe 是「直播」页的手机端（Android WebRTC 摄像头端）自动化验证工具：
// 它扮演观看端（网页端的替身），用 paho 走 MQTT 信令、用 pion/webrtc 收 RTP 媒体流。
//
// 信令协议（与 android 端逐字一致，字段名不要改）：
//
//	webrtc/{camId}/cmd    观看端 → 摄像头端（probe 发布 offer / candidate / bye）
//	webrtc/{camId}/event  摄像头端 → 观看端（probe 订阅，收 answer / candidate / state / bye）
//
// 每条 payload 都是 UTF-8 JSON，带 v(=1)、type、from；to 指明接收方。
// offer 可带可选 iceServers 字段（与 RTCConfiguration.iceServers 同形，向后兼容）。
// 默认不配置 STUN/TURN（同一 Wi-Fi 只走 host candidate）；可用 -stun/-turn/-ice-servers-json 做 NAT 穿透实验。
//
// 用法:
//
//	webrtcprobe -h 127.0.0.1:1883 -cam phone -dur 10s
//	webrtcprobe -h 127.0.0.1:1883 -stun stun:stun.example.com:3478
//	webrtcprobe -h 127.0.0.1:1883 -turn turn:user:pass@turn.example.com:3478
//	webrtcprobe -h 127.0.0.1:1883 -ice-servers-json '[{"urls":"stun:stun.example.com:3478"}]'
//
// 退出码：0 = 连接成功并在统计窗口内收到视频 RTP 包（或收到 bye 前已收到）；1 = 失败。
package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/pion/webrtc/v4"
)

const (
	protocolVersion = 1
	connectTimeout  = 15 * time.Second
	connectedWait   = 25 * time.Second
	publishTimeout  = 10 * time.Second
)

// ---------------------------------------------------------------------------
// 信令协议
// ---------------------------------------------------------------------------

// signalMessage 是入站信令的并集结构（按 type 取需要的字段）。
type signalMessage struct {
	V         int     `json:"v"`
	Type      string  `json:"type"`
	From      string  `json:"from"`
	To        string  `json:"to"`
	SDP       string  `json:"sdp"`
	Candidate string  `json:"candidate"`
	SDPMid    *string `json:"sdpMid"`
	SDPMIdx0  *int    `json:"sdpMLineIndex"`
	Reason    string  `json:"reason"`
	Value     string  `json:"value"`
	Detail    string  `json:"detail"`
}

type offerOut struct {
	V          int             `json:"v"`
	Type       string          `json:"type"`
	From       string          `json:"from"`
	SDP        string          `json:"sdp"`
	ICEServers []iceServerSpec `json:"iceServers,omitempty"`
}

type candidateOut struct {
	V             int     `json:"v"`
	Type          string  `json:"type"`
	From          string  `json:"from"`
	To            string  `json:"to"`
	Candidate     string  `json:"candidate"`
	SDPMid        *string `json:"sdpMid"`
	SDPMLineIndex int     `json:"sdpMLineIndex"`
}

type byeOut struct {
	V      int    `json:"v"`
	Type   string `json:"type"`
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason,omitempty"`
}

func cmdTopic(camID string) string   { return "webrtc/" + camID + "/cmd" }
func eventTopic(camID string) string { return "webrtc/" + camID + "/event" }

// encodeOffer 生成 offer；可选传入 iceServers（不传或为空时向后兼容，不带该字段）。
func encodeOffer(viewerID, sdp string, iceServers ...[]iceServerSpec) ([]byte, error) {
	out := offerOut{V: protocolVersion, Type: "offer", From: viewerID, SDP: sdp}
	if len(iceServers) > 0 && len(iceServers[0]) > 0 {
		out.ICEServers = iceServers[0]
	}
	return json.Marshal(out)
}

func encodeCandidate(viewerID, camID, cand string, mid *string, idx int) ([]byte, error) {
	return json.Marshal(candidateOut{
		V:             protocolVersion,
		Type:          "candidate",
		From:          viewerID,
		To:            camID,
		Candidate:     cand,
		SDPMid:        mid,
		SDPMLineIndex: idx,
	})
}

func encodeBye(viewerID, camID, reason string) ([]byte, error) {
	return json.Marshal(byeOut{V: protocolVersion, Type: "bye", From: viewerID, To: camID, Reason: reason})
}

func decodeSignal(payload []byte) (*signalMessage, error) {
	var m signalMessage
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if m.V != protocolVersion {
		return nil, fmt.Errorf("协议版本不支持: v=%d", m.V)
	}
	if m.Type == "" {
		return nil, errors.New("缺少 type 字段")
	}
	return &m, nil
}

// ---------------------------------------------------------------------------
// SDP 分辨率提取
// ---------------------------------------------------------------------------

type sdpVideoInfo struct {
	Codecs     []string
	Width      int
	Height     int
	Resolution string
}

// parseSDPVideoInfo 从 SDP 的 m=video 段提取编码器名和分辨率。
// 标准 WebRTC SDP 通常不带分辨率，只有带 a=imageattr 时才拿得到；
// 拿不到时 Resolution 会说明原因，最终分辨率由 RTP 关键帧兜底解析。
func parseSDPVideoInfo(sdp string) sdpVideoInfo {
	info := sdpVideoInfo{}
	inVideo := false
	seen := map[string]bool{}
	for _, raw := range strings.Split(sdp, "\r\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "m=") {
			inVideo = strings.HasPrefix(line, "m=video")
			continue
		}
		if !inVideo {
			continue
		}
		if strings.HasPrefix(line, "a=rtpmap:") {
			// a=rtpmap:96 VP8/90000
			parts := strings.Fields(strings.TrimPrefix(line, "a=rtpmap:"))
			if len(parts) >= 2 {
				codec := strings.SplitN(parts[1], "/", 2)[0]
				if codec != "" && !seen[codec] {
					seen[codec] = true
					info.Codecs = append(info.Codecs, codec)
				}
			}
			continue
		}
		if strings.Contains(line, "a=imageattr:") {
			// a=imageattr:96 send [x=1280,y=720]
			if x, y, ok := parseImageAttr(line); ok {
				info.Width, info.Height = x, y
				info.Resolution = fmt.Sprintf("%dx%d（SDP a=imageattr）", x, y)
			}
		}
	}
	if info.Resolution == "" {
		info.Resolution = "SDP 中未携带分辨率（标准 WebRTC SDP 无 imageattr），由 RTP 关键帧兜底解析"
	}
	return info
}

func parseImageAttr(line string) (int, int, bool) {
	xIdx := strings.Index(line, "x=")
	if xIdx < 0 {
		return 0, 0, false
	}
	var w, h int
	rest := line[xIdx:]
	if _, err := fmt.Sscanf(rest, "x=%d,y=%d", &w, &h); err != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	if w > 8192 || h > 8192 {
		return 0, 0, false
	}
	return w, h, true
}

// parseVP8KeyframeSize 从 VP8 RTP 载荷里解析关键帧分辨率（VP8 payload descriptor + key frame header）。
// 只在没有 SDP 分辨率时兜底；解析失败返回 0,0,false。
func parseVP8KeyframeSize(payload []byte) (int, int, bool) {
	if len(payload) < 3 {
		return 0, 0, false
	}
	i := 0
	// VP8 payload descriptor: X R N S PID(3bit)
	b0 := payload[i]
	extended := b0&0x80 != 0
	startOfPartition := b0&0x10 != 0
	i++
	// 帧的第一个 RTP 包（S=1）才带 VP8 帧头
	if !startOfPartition {
		return 0, 0, false
	}
	if extended {
		if len(payload) <= i {
			return 0, 0, false
		}
		ext := payload[i]
		i++
		if ext&0x80 != 0 { // I (picture ID)：首字节的 M 位决定是 1 字节还是 2 字节
			if len(payload) <= i {
				return 0, 0, false
			}
			m := payload[i]&0x80 != 0
			i++
			if m {
				i++
			}
		}
		if ext&0x40 != 0 { // L (TL0PICIDX)
			i++
		}
		if ext&0x20 != 0 || ext&0x10 != 0 { // T or K
			i++
		}
	}
	if len(payload) < i+10 {
		return 0, 0, false
	}
	// 关键帧（P 位 = 0）才有 0x9d 0x01 0x2a 起始码，后面跟 2 字节宽、2 字节高（小端，14 位数值）
	if payload[i]&0x01 != 0 {
		return 0, 0, false
	}
	if payload[i+3] != 0x9d || payload[i+4] != 0x01 || payload[i+5] != 0x2a {
		return 0, 0, false
	}
	w := int(binary.LittleEndian.Uint16(payload[i+6:i+8]) & 0x3fff)
	h := int(binary.LittleEndian.Uint16(payload[i+8:i+10]) & 0x3fff)
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 {
		return 0, 0, false
	}
	return w, h, true
}

// ---------------------------------------------------------------------------
// 运行状态
// ---------------------------------------------------------------------------

type probeState struct {
	mu                  sync.Mutex
	remoteDescription   bool
	pendingCandidates   []webrtc.ICECandidateInit
	answerSeen          bool
	answerSDP           string
	states              []string
	localCandidates     []string
	remoteCandidates    []string
	localSeen           map[string]bool
	remoteSeen          map[string]bool
	iceTimeline         []string
	byeSeen             bool
	byeReason           string
	connectedAt         time.Time
	connected           bool
	videoPackets        atomic.Int64
	videoBytes          atomic.Int64
	videoFrames         atomic.Int64
	keyframes           atomic.Int64
	audioPackets        atomic.Int64
	keyframeWidth       atomic.Int64
	keyframeHeight      atomic.Int64
	remoteCandidateSeen atomic.Int64
}

// isVP8FrameStart 判断一个 VP8 RTP 包是不是帧的起始包（payload descriptor 的 S 位）。
// 用它统计帧数，弥补 pion getStats 里 framesDecoded 恒为 0（pion 不做解码）的问题。
func isVP8FrameStart(payload []byte) bool {
	return len(payload) > 0 && payload[0]&0x10 != 0
}

func (s *probeState) rememberState(value, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := value
	if detail != "" {
		entry += "（" + detail + "）"
	}
	s.states = append(s.states, entry)
}

func (s *probeState) addLocalCandidate(raw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.localSeen == nil {
		s.localSeen = map[string]bool{}
	}
	if s.localSeen[raw] {
		return
	}
	s.localSeen[raw] = true
	s.localCandidates = append(s.localCandidates, raw)
}

func (s *probeState) addRemoteCandidate(raw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remoteSeen == nil {
		s.remoteSeen = map[string]bool{}
	}
	if s.remoteSeen[raw] {
		return
	}
	s.remoteSeen[raw] = true
	s.remoteCandidates = append(s.remoteCandidates, raw)
}

func (s *probeState) addIceState(state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.iceTimeline = append(s.iceTimeline, time.Now().Format("15:04:05.000")+" "+state)
}

func randomViewerID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "beefcafe"
	}
	return hex.EncodeToString(b[:])
}

func main() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("webrtcprobe", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	host := fs.String("h", "127.0.0.1:1883", "MQTT broker 地址（HOST:PORT）")
	camID := fs.String("cam", "phone", "摄像头端 camId（[a-z0-9-]{1,32}，默认 phone）")
	dur := fs.Duration("dur", 10*time.Second, "连接成功后的统计时长")
	user := fs.String("u", "", "MQTT 用户名（可选）")
	pass := fs.String("P", "", "MQTT 密码（可选）")
	stunFlag := fs.String("stun", "", "STUN 服务器 URL，逗号分隔多个（例如 stun:stun.example.com:3478,stun:stun.qq.com:3478）")
	turnFlag := fs.String("turn", "", "TURN 服务器 turn:user:pass@host:port（也支持 turns:...）")
	iceJSONFlag := fs.String("ice-servers-json", "", "RTCConfiguration.iceServers 形状的 JSON 数组（优先于 -stun/-turn）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *camID == "" {
		fmt.Fprintln(os.Stderr, "camId 不能为空")
		return 2
	}
	if *dur <= 0 {
		fmt.Fprintln(os.Stderr, "-dur 必须大于 0")
		return 2
	}
	iceSpecs, err := buildICEServers(*stunFlag, *turnFlag, *iceJSONFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ICE 服务器配置错误：%v\n", err)
		return 2
	}

	viewerID := randomViewerID()
	log.Printf("webrtcprobe 启动：broker=tcp://%s camId=%s viewerId=%s dur=%s", *host, *camID, viewerID, *dur)
	log.Printf("信令主题：发布 %s · 订阅 %s（QoS 1，retain=false）", cmdTopic(*camID), eventTopic(*camID))
	log.Printf("ICE 服务器：%s", describeICEServers(iceSpecs))

	st := &probeState{}

	// ---- 1. MQTT 连接（paho，协议 3.1.1） ----
	opts := paho.NewClientOptions().
		AddBroker("tcp://" + *host).
		SetClientID("webrtcprobe-" + viewerID).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectTimeout(connectTimeout).
		SetWriteTimeout(publishTimeout).
		SetOrderMatters(false)
	if *user != "" {
		opts.SetUsername(*user)
		opts.SetPassword(*pass)
	}
	mqttClient := paho.NewClient(opts)
	connectToken := mqttClient.Connect()
	if !connectToken.WaitTimeout(connectTimeout) {
		log.Printf("连接 broker 超时（%s）", *host)
		return 1
	}
	if err := connectToken.Error(); err != nil {
		log.Printf("连接 broker 失败：%v", err)
		return 1
	}
	defer mqttClient.Disconnect(250)
	log.Printf("已连接 broker tcp://%s", *host)

	// ---- 2. PeerConnection（pion/webrtc，Unified Plan，使用 -stun/-turn/-ice-servers-json 配置） ----
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		log.Printf("注册默认编解码器失败：%v", err)
		return 1
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(m))
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: toPionICEServers(iceSpecs)})
	if err != nil {
		log.Printf("创建 PeerConnection 失败：%v", err)
		return 1
	}
	defer func() {
		_ = pc.Close()
	}()

	// 观看端：video recvonly + audio recvonly
	for _, kind := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeVideo, webrtc.RTPCodecTypeAudio} {
		if _, err := pc.AddTransceiverFromKind(kind, webrtc.RTPTransceiverInit{
			Direction: webrtc.RTPTransceiverDirectionRecvonly,
		}); err != nil {
			log.Printf("添加 %v transceiver 失败：%v", kind, err)
			return 1
		}
	}

	byeCh := make(chan struct{}, 1)
	connectedCh := make(chan struct{}, 1)

	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		kind := track.Kind()
		log.Printf("ontrack：收到远端 %v 轨道 codec=%s ssrc=%d", kind, track.Codec().MimeType, track.SSRC())
		if kind != webrtc.RTPCodecTypeVideo {
			go func() {
				for {
					if _, _, err := track.ReadRTP(); err != nil {
						return
					}
					st.audioPackets.Add(1)
				}
			}()
			return
		}
		go func() {
			for {
				pkt, _, err := track.ReadRTP()
				if err != nil {
					return
				}
				st.videoPackets.Add(1)
				st.videoBytes.Add(int64(len(pkt.Payload)))
				if isVP8FrameStart(pkt.Payload) {
					st.videoFrames.Add(1)
					if w, h, ok := parseVP8KeyframeSize(pkt.Payload); ok {
						if st.keyframeWidth.Swap(int64(w)) != int64(w) {
							log.Printf("解析到 VP8 关键帧：%dx%d（第 %d 帧）", w, h, st.videoFrames.Load())
						}
						st.keyframeHeight.Store(int64(h))
						st.keyframes.Add(1)
					}
				}
			}
		}()
	})

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			log.Printf("本地 candidate 收集结束")
			return
		}
		init := c.ToJSON()
		st.addLocalCandidate(init.Candidate)
		idx := 0
		if init.SDPMLineIndex != nil {
			idx = int(*init.SDPMLineIndex)
		}
		payload, err := encodeCandidate(viewerID, *camID, init.Candidate, init.SDPMid, idx)
		if err != nil {
			log.Printf("编码 candidate 失败：%v", err)
			return
		}
		log.Printf("→ candidate to=%s %s（%s）", *camID, truncate(init.Candidate, 90), formatCandidateString(init.Candidate))
		if tok := mqttClient.Publish(cmdTopic(*camID), 1, false, payload); !tok.WaitTimeout(publishTimeout) || tok.Error() != nil {
			log.Printf("发布 candidate 失败：%v", tok.Error())
		}
	})

	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		log.Printf("ICE 状态：%s", state)
		st.addIceState(state.String())
		if state == webrtc.ICEConnectionStateConnected || state == webrtc.ICEConnectionStateCompleted {
			st.mu.Lock()
			if !st.connected {
				st.connected = true
				st.connectedAt = time.Now()
			}
			st.mu.Unlock()
			select {
			case connectedCh <- struct{}{}:
			default:
			}
		}
		if state == webrtc.ICEConnectionStateFailed || state == webrtc.ICEConnectionStateClosed {
			log.Printf("ICE %s：判定连接失败", state)
		}
	})

	// ---- 3. 订阅 event 主题并处理入站信令 ----
	var addCandidate func(init webrtc.ICECandidateInit)
	addCandidate = func(init webrtc.ICECandidateInit) {
		if err := pc.AddICECandidate(init); err != nil {
			log.Printf("addIceCandidate 失败：%v（candidate=%s）", err, truncate(init.Candidate, 80))
		}
	}

	messageHandler := func(_ paho.Client, msg paho.Message) {
		payload := msg.Payload()
		m, err := decodeSignal(payload)
		if err != nil {
			log.Printf("入站消息无法解析：%v", err)
			return
		}
		// 观看端只处理 to 等于自己 viewerId 的消息（bye/state 也遵守）
		if m.To != "" && m.To != viewerID {
			return
		}
		switch m.Type {
		case "answer":
			log.Printf("← answer from=%s（%d chars）", m.From, len(m.SDP))
			st.mu.Lock()
			st.answerSeen = true
			st.answerSDP = m.SDP
			st.mu.Unlock()
			if err := pc.SetRemoteDescription(webrtc.SessionDescription{
				Type: webrtc.SDPTypeAnswer,
				SDP:  m.SDP,
			}); err != nil {
				log.Printf("setRemoteDescription(answer) 失败：%v", err)
				return
			}
			st.mu.Lock()
			st.remoteDescription = true
			pending := st.pendingCandidates
			st.pendingCandidates = nil
			st.mu.Unlock()
			for _, c := range pending {
				addCandidate(c)
			}
			if len(pending) > 0 {
				log.Printf("补加了 %d 个缓冲的远端 candidate", len(pending))
			}
		case "candidate":
			if m.Candidate == "" {
				log.Printf("← candidate from=%s（空 = 收集结束）", m.From)
				return
			}
			st.remoteCandidateSeen.Add(1)
			st.addRemoteCandidate(m.Candidate)
			log.Printf("← candidate from=%s %s（%s）", m.From, truncate(m.Candidate, 90), formatCandidateString(m.Candidate))
			idx := 0
			if m.SDPMIdx0 != nil {
				idx = *m.SDPMIdx0
			}
			if idx < 0 || idx > 0xffff {
				idx = 0
			}
			u16 := uint16(idx)
			init := webrtc.ICECandidateInit{
				Candidate:     m.Candidate,
				SDPMid:        m.SDPMid,
				SDPMLineIndex: &u16,
			}
			st.mu.Lock()
			ready := st.remoteDescription
			if !ready {
				st.pendingCandidates = append(st.pendingCandidates, init)
			}
			st.mu.Unlock()
			if ready {
				addCandidate(init)
			} else {
				log.Printf("缓冲远端 candidate（等待 answer / setRemoteDescription）")
			}
		case "state":
			log.Printf("← state value=%s detail=%s", m.Value, m.Detail)
			st.rememberState(m.Value, m.Detail)
		case "bye":
			log.Printf("← bye from=%s to=%s reason=%s", m.From, m.To, m.Reason)
			st.mu.Lock()
			st.byeSeen = true
			st.byeReason = m.Reason
			st.mu.Unlock()
			select {
			case byeCh <- struct{}{}:
			default:
			}
		default:
			log.Printf("忽略未知类型信令：%s", m.Type)
		}
	}
	subToken := mqttClient.Subscribe(eventTopic(*camID), 1, messageHandler)
	if !subToken.WaitTimeout(publishTimeout) {
		log.Printf("订阅 %s 超时", eventTopic(*camID))
		return 1
	}
	if err := subToken.Error(); err != nil {
		log.Printf("订阅 %s 失败：%v", eventTopic(*camID), err)
		return 1
	}
	log.Printf("已订阅 %s（QoS 1）", eventTopic(*camID))

	// ---- 4. createOffer → setLocalDescription → 发布 offer ----
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		log.Printf("createOffer 失败：%v", err)
		return 1
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		log.Printf("setLocalDescription(offer) 失败：%v", err)
		return 1
	}
	offerSDP := offer.SDP
	if local := pc.LocalDescription(); local != nil && local.SDP != "" {
		offerSDP = local.SDP
	}
	offerPayload, err := encodeOffer(viewerID, offerSDP, iceSpecs)
	if err != nil {
		log.Printf("编码 offer 失败：%v", err)
		return 1
	}
	if tok := mqttClient.Publish(cmdTopic(*camID), 1, false, offerPayload); !tok.WaitTimeout(publishTimeout) || tok.Error() != nil {
		log.Printf("发布 offer 失败：%v", tok.Error())
		return 1
	}
	log.Printf("→ offer to=%s（%d chars，iceServers=%s），等待 answer…", cmdTopic(*camID), len(offerSDP), describeICEServers(iceSpecs))

	// ---- 5. 等待 ICE 连上（或提前收到 bye / Ctrl-C） ----
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	connected := false
	select {
	case <-connectedCh:
		connected = true
	case <-byeCh:
		log.Printf("连接建立前就收到 bye，结束等待")
	case <-sigCh:
		log.Printf("收到中断信号，退出")
	case <-time.After(connectedWait):
		log.Printf("等待 ICE 连接超时（%s）", connectedWait)
	}

	// ---- 6. 统计窗口：-dur 或收到 bye / 中断 ----
	windowStart := time.Now()
	if connected {
		// 从连接建立时刻开始统计
		st.mu.Lock()
		if !st.connectedAt.IsZero() && time.Since(st.connectedAt) > 0 {
			windowStart = st.connectedAt
		}
		st.mu.Unlock()
		remaining := *dur - time.Since(windowStart)
		if remaining < 0 {
			remaining = 0
		}
		log.Printf("ICE 已连接，开始统计 %s 内的视频 RTP 包…", *dur)
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-byeCh:
			log.Printf("统计窗口内收到 bye，提前结束统计")
		case <-sigCh:
			log.Printf("统计窗口内收到中断信号")
		}
	} else {
		// 未连上时也等一小会儿，方便观察 state / bye 等信令
		select {
		case <-time.After(2 * time.Second):
		case <-byeCh:
		case <-sigCh:
		}
	}
	elapsed := time.Since(windowStart)
	if !connected {
		elapsed = 0
	}

	// 正常退出时补发一个 bye，让摄像头端及时释放 PeerConnection 回到等待状态
	st.mu.Lock()
	gotBye := st.byeSeen
	st.mu.Unlock()
	if connected && !gotBye {
		if payload, err := encodeBye(viewerID, *camID, "probe-exit"); err == nil {
			log.Printf("→ bye to=%s（探针退出）", *camID)
			if tok := mqttClient.Publish(cmdTopic(*camID), 1, false, payload); !tok.WaitTimeout(publishTimeout) || tok.Error() != nil {
				log.Printf("发布 bye 失败：%v", tok.Error())
			}
		} else {
			log.Printf("编码 bye 失败：%v", err)
		}
	}

	// ---- 7. getStats（读帧数 / 包数 / 帧尺寸） ----
	type statsSummary struct {
		packetsReceived uint32
		bytesReceived   uint64
		packetsLost     int32
		framesDecoded   uint32
		framesRendered  uint32
		framesDropped   uint32
		frameWidth      uint32
		frameHeight     uint32
		found           bool
	}
	var summary statsSummary
	report := pc.GetStats()
	for _, s := range report {
		inbound, ok := s.(webrtc.InboundRTPStreamStats)
		if !ok || inbound.Kind != "video" {
			continue
		}
		summary.found = true
		summary.packetsReceived += inbound.PacketsReceived
		summary.bytesReceived += inbound.BytesReceived
		summary.packetsLost += inbound.PacketsLost
		summary.framesDecoded += inbound.FramesDecoded
		summary.framesRendered += inbound.FramesRendered
		summary.framesDropped += inbound.FramesDropped
		summary.frameWidth = inbound.FrameWidth
		summary.frameHeight = inbound.FrameHeight
	}
	selectedPair := extractSelectedPairFromStats(report)

	st.mu.Lock()
	answerSeen := st.answerSeen
	answerSDP := st.answerSDP
	states := append([]string(nil), st.states...)
	localCandidates := append([]string(nil), st.localCandidates...)
	remoteCandidates := append([]string(nil), st.remoteCandidates...)
	iceTimeline := append([]string(nil), st.iceTimeline...)
	byeSeen := st.byeSeen
	byeReason := st.byeReason
	st.mu.Unlock()

	// ---- 8. 打印结果 ----
	packets := st.videoPackets.Load()
	audio := st.audioPackets.Load()
	fmt.Println()
	fmt.Println("================ webrtcprobe 结果 ================")
	fmt.Printf("broker             : tcp://%s\n", *host)
	fmt.Printf("camId / viewerId   : %s / %s\n", *camID, viewerID)
	fmt.Printf("ICE 服务器         : %s\n", describeICEServers(iceSpecs))
	fmt.Printf("收到 answer        : %t\n", answerSeen)
	if answerSeen {
		info := parseSDPVideoInfo(answerSDP)
		fmt.Printf("SDP 视频编码器     : %s\n", strings.Join(info.Codecs, ", "))
		// 分辨率：优先 SDP 的 a=imageattr；没有就看 RTP 关键帧解析结果
		w, h := st.keyframeWidth.Load(), st.keyframeHeight.Load()
		switch {
		case info.Width > 0 && info.Height > 0 && w > 0 && h > 0:
			fmt.Printf("分辨率             : %dx%d（SDP a=imageattr；RTP 关键帧 %dx%d）\n", info.Width, info.Height, w, h)
		case info.Width > 0 && info.Height > 0:
			fmt.Printf("分辨率             : %dx%d（SDP a=imageattr）\n", info.Width, info.Height)
		case w > 0 && h > 0:
			fmt.Printf("分辨率（从 SDP 读）: %s\n", info.Resolution)
			fmt.Printf("分辨率（RTP 关键帧）: %dx%d\n", w, h)
		default:
			fmt.Printf("分辨率（从 SDP 读）: %s\n", info.Resolution)
			fmt.Printf("分辨率（RTP 关键帧）: 尚未收到可解析的 VP8 关键帧\n")
		}
	}
	fmt.Printf("ICE 已连接         : %t\n", connected)
	fmt.Printf("统计时长           : %.2fs\n", elapsed.Seconds())
	fmt.Printf("视频 RTP 包数      : %d（%d 字节，约 %.1f 包/秒）\n", packets, st.videoBytes.Load(), pps(packets, elapsed))
	fmt.Printf("视频帧数（VP8 起始包）: %d（约 %.1f 帧/秒，关键帧 %d）\n", st.videoFrames.Load(), fps(st.videoFrames.Load(), elapsed), st.keyframes.Load())
	fmt.Printf("音频 RTP 包数      : %d\n", audio)
	fmt.Printf("远端 candidate 数  : %d\n", st.remoteCandidateSeen.Load())
	if summary.found {
		fmt.Printf("getStats（视频入站）: packetsReceived=%d bytesReceived=%d packetsLost=%d framesDecoded=%d framesRendered=%d framesDropped=%d frameSize=%dx%d\n",
			summary.packetsReceived, summary.bytesReceived, summary.packetsLost,
			summary.framesDecoded, summary.framesRendered, summary.framesDropped,
			summary.frameWidth, summary.frameHeight)
	} else {
		fmt.Println("getStats（视频入站）: 没有视频入站统计")
	}
	fmt.Printf("本地候选（%d）    : %s\n", len(localCandidates), formatCandidateList(localCandidates))
	fmt.Printf("远端候选（%d）    : %s\n", len(remoteCandidates), formatCandidateList(remoteCandidates))
	fmt.Printf("ICE 状态时间线     : %s\n", func() string {
		if len(iceTimeline) == 0 {
			return "（无）"
		}
		return strings.Join(iceTimeline, " → ")
	}())
	if selectedPair != nil {
		fmt.Printf("选中候选对         : local=%s（id=%s） ↔ remote=%s（id=%s） state=%s nominated=%t selected=%t\n",
			selectedPair.LocalText, selectedPair.LocalID, selectedPair.RemoteText, selectedPair.RemoteID,
			selectedPair.State, selectedPair.Nominated, selectedPair.Selected)
		fmt.Printf("选中候选对 RTT     : %.1f ms · bytesSent=%d · bytesReceived=%d\n",
			selectedPair.RTTMs, selectedPair.BytesSent, selectedPair.BytesReceived)
		fmt.Printf("结论               : %s\n", concludePair(selectedPair.LocalType, selectedPair.RemoteType))
	} else {
		fmt.Println("选中候选对         : 未选中（candidate-pair 尚未 selected/nominated）")
		fmt.Printf("结论               : %s\n", concludePair("", ""))
	}
	fmt.Printf("state 消息         : %s\n", strings.Join(states, " → "))
	fmt.Printf("收到 bye           : %t", byeSeen)
	if byeSeen {
		fmt.Printf("（reason=%s）", byeReason)
	}
	fmt.Println()

	ok := connected && packets > 0
	if ok {
		fmt.Println("结果               : 成功（连接成功并收到视频 RTP 包）")
	} else if connected {
		fmt.Println("结果               : 失败（ICE 已连接但没有收到视频 RTP 包）")
	} else {
		fmt.Println("结果               : 失败（ICE 未连接）")
	}
	fmt.Println("=================================================")
	if ok {
		return 0
	}
	return 1
}

func fps(frames int64, elapsed time.Duration) float64 {
	if elapsed <= 0 {
		return 0
	}
	return float64(frames) / elapsed.Seconds()
}

func pps(packets int64, elapsed time.Duration) float64 {
	if elapsed <= 0 {
		return 0
	}
	return float64(packets) / elapsed.Seconds()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
