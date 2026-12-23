package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/pion/webrtc/v4"
)

// ---------------------------------------------------------------------------
// ICE 服务器配置（-stun / -turn / -ice-servers-json）
// ---------------------------------------------------------------------------

// iceServerSpec 与浏览器 RTCConfiguration.iceServers 的元素同形：
// urls 允许是字符串或字符串数组；username/credential 可选（TURN 静态/短期凭据）。
type iceServerSpec struct {
	URLs       []string
	Username   string
	Credential string
}

func (s iceServerSpec) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	if len(s.URLs) == 1 {
		m["urls"] = s.URLs[0]
	} else {
		m["urls"] = s.URLs
	}
	if s.Username != "" {
		m["username"] = s.Username
	}
	if s.Credential != "" {
		m["credential"] = s.Credential
	}
	return json.Marshal(m)
}

func (s *iceServerSpec) UnmarshalJSON(b []byte) error {
	var raw struct {
		URLs       json.RawMessage `json:"urls"`
		Username   string          `json:"username"`
		Credential json.RawMessage `json:"credential"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	urls, err := parseJSONURLs(raw.URLs)
	if err != nil {
		return err
	}
	credential := ""
	if trimmed := bytes.TrimSpace(raw.Credential); len(trimmed) > 0 && string(trimmed) != "null" {
		if err := json.Unmarshal(trimmed, &credential); err != nil {
			return fmt.Errorf("iceServers.credential 必须是字符串: %w", err)
		}
	}
	s.URLs = urls
	s.Username = raw.Username
	s.Credential = credential
	return nil
}

func parseJSONURLs(raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("iceServers 元素缺少 urls")
	}
	var one string
	if err := json.Unmarshal(trimmed, &one); err == nil {
		one = strings.TrimSpace(one)
		if one == "" {
			return nil, errors.New("iceServers.urls 不能为空")
		}
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(trimmed, &many); err != nil {
		return nil, fmt.Errorf("iceServers.urls 必须是字符串或字符串数组: %w", err)
	}
	out := make([]string, 0, len(many))
	for _, u := range many {
		if u = strings.TrimSpace(u); u != "" {
			out = append(out, u)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("iceServers.urls 不能为空")
	}
	return out, nil
}

// parseTurnSpec 解析 -turn turn:user:pass@host:port（也支持 turns: 与不带 scheme 的 user:pass@host:port）。
func parseTurnSpec(s string) (iceServerSpec, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return iceServerSpec{}, errors.New("-turn 不能为空")
	}
	scheme := "turn"
	rest := raw
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "turns:"):
		scheme = "turns"
		rest = raw[len("turns:"):]
	case strings.HasPrefix(lower, "turn:"):
		scheme = "turn"
		rest = raw[len("turn:"):]
	}
	at := strings.LastIndex(rest, "@")
	if at <= 0 || at == len(rest)-1 {
		return iceServerSpec{}, fmt.Errorf("-turn 格式应为 turn:user:pass@host:port，当前为 %q", s)
	}
	creds := rest[:at]
	hostport := rest[at+1:]
	colon := strings.Index(creds, ":")
	if colon <= 0 || colon == len(creds)-1 {
		return iceServerSpec{}, fmt.Errorf("-turn 缺少 user:pass（格式 turn:user:pass@host:port），当前为 %q", s)
	}
	username := creds[:colon]
	password := creds[colon+1:]
	if strings.TrimSpace(hostport) == "" {
		return iceServerSpec{}, fmt.Errorf("-turn 缺少 host:port，当前为 %q", s)
	}
	return iceServerSpec{
		URLs:       []string{scheme + ":" + hostport},
		Username:   username,
		Credential: password,
	}, nil
}

// buildICEServers 组装本次 probe 的 ICE 服务器：
//   - -ice-servers-json 非空：按 RTCConfiguration.iceServers 形状解析（优先于 -stun/-turn）
//   - 否则 -stun 逗号分隔多个 STUN URL + 可选 -turn
func buildICEServers(stunFlag, turnFlag, iceJSONFlag string) ([]iceServerSpec, error) {
	if strings.TrimSpace(iceJSONFlag) != "" {
		var specs []iceServerSpec
		if err := json.Unmarshal([]byte(iceJSONFlag), &specs); err != nil {
			return nil, fmt.Errorf("-ice-servers-json 解析失败: %w", err)
		}
		if len(specs) == 0 {
			return nil, errors.New("-ice-servers-json 不能是空数组")
		}
		return specs, nil
	}
	var specs []iceServerSpec
	for _, part := range strings.Split(stunFlag, ",") {
		u := strings.TrimSpace(part)
		if u == "" {
			continue
		}
		specs = append(specs, iceServerSpec{URLs: []string{u}})
	}
	if strings.TrimSpace(turnFlag) != "" {
		turn, err := parseTurnSpec(turnFlag)
		if err != nil {
			return nil, err
		}
		specs = append(specs, turn)
	}
	return specs, nil
}

func toPionICEServers(specs []iceServerSpec) []webrtc.ICEServer {
	out := make([]webrtc.ICEServer, 0, len(specs))
	for _, spec := range specs {
		server := webrtc.ICEServer{
			URLs:     append([]string(nil), spec.URLs...),
			Username: spec.Username,
		}
		if spec.Credential != "" {
			server.Credential = spec.Credential
			server.CredentialType = webrtc.ICECredentialTypePassword
		}
		out = append(out, server)
	}
	return out
}

func describeICEServers(specs []iceServerSpec) string {
	if len(specs) == 0 {
		return "空（仅 host candidate）"
	}
	parts := make([]string, 0, len(specs))
	for _, spec := range specs {
		desc := strings.Join(spec.URLs, ",")
		if spec.Username != "" {
			desc += " [user=" + spec.Username + "]"
		}
		parts = append(parts, desc)
	}
	return strings.Join(parts, "; ")
}

// ---------------------------------------------------------------------------
// candidate 解析与结论
// ---------------------------------------------------------------------------

type candidateInfo struct {
	Foundation string
	Component  string
	Protocol   string
	Priority   string
	Address    string
	Port       string
	Type       string
	Raddr      string
	Rport      string
	Raw        string
}

func joinAddrPort(address, port string) string {
	if address == "" {
		return "—"
	}
	if strings.Contains(address, ":") && !strings.HasPrefix(address, "[") {
		address = "[" + address + "]"
	}
	if port == "" {
		return address
	}
	return address + ":" + port
}

// parseCandidateString 解析 SDP candidate 行：
//
//	candidate:<foundation> <component> <protocol> <priority> <address> <port> typ <type>
//	  [raddr <addr> rport <port> ...]
func parseCandidateString(raw string) *candidateInfo {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) < 8 || fields[6] != "typ" {
		return nil
	}
	// 兼容带 candidate:/a=candidate: 前缀与裸字段形式（与网页解析保持一致）
	foundation := strings.TrimPrefix(fields[0], "a=")
	foundation = strings.TrimPrefix(foundation, "candidate:")
	info := &candidateInfo{
		Foundation: foundation,
		Component:  fields[1],
		Protocol:   strings.ToLower(fields[2]),
		Priority:   fields[3],
		Address:    fields[4],
		Port:       fields[5],
		Type:       strings.ToLower(fields[7]),
		Raw:        strings.TrimSpace(raw),
	}
	for i := 8; i < len(fields)-1; i++ {
		switch fields[i] {
		case "raddr":
			info.Raddr = fields[i+1]
		case "rport":
			info.Rport = fields[i+1]
		}
	}
	return info
}

func formatCandidateInfo(info *candidateInfo) string {
	if info == nil {
		return ""
	}
	text := info.Type + " " + joinAddrPort(info.Address, info.Port) + " " + info.Protocol
	if info.Raddr != "" {
		text += "（raddr " + joinAddrPort(info.Raddr, info.Rport) + "）"
	}
	return text
}

func formatCandidateString(raw string) string {
	if info := parseCandidateString(raw); info != nil {
		return formatCandidateInfo(info)
	}
	return raw
}

func formatCandidateList(raws []string) string {
	if len(raws) == 0 {
		return "（无）"
	}
	parts := make([]string, 0, len(raws))
	for _, raw := range raws {
		parts = append(parts, formatCandidateString(raw))
	}
	return strings.Join(parts, " ; ")
}

// concludePair 与网页诊断面板使用同一套结论规则。
func concludePair(localType, remoteType string) string {
	if localType == "" || remoteType == "" {
		return "等待 ICE 连通后判断"
	}
	if localType == "relay" || remoteType == "relay" {
		return "TURN 中继"
	}
	if localType == "host" && remoteType == "host" {
		return "局域网直连"
	}
	if localType == "srflx" || localType == "prflx" || remoteType == "srflx" || remoteType == "prflx" {
		return "打洞直连"
	}
	return "等待 ICE 连通后判断"
}

// ---------------------------------------------------------------------------
// getStats：选中候选对
// ---------------------------------------------------------------------------

type selectedPairInfo struct {
	LocalID       string
	RemoteID      string
	LocalType     string
	RemoteType    string
	LocalText     string
	RemoteText    string
	RTTMs         float64
	BytesSent     uint64
	BytesReceived uint64
	State         string
	Nominated     bool
	Selected      bool
}

func iceCandidateTypeString(t webrtc.ICECandidateType) string {
	switch t {
	case webrtc.ICECandidateTypeHost:
		return "host"
	case webrtc.ICECandidateTypeSrflx:
		return "srflx"
	case webrtc.ICECandidateTypePrflx:
		return "prflx"
	case webrtc.ICECandidateTypeRelay:
		return "relay"
	default:
		return "unknown"
	}
}

func formatStatsCandidate(c webrtc.ICECandidateStats) string {
	return iceCandidateTypeString(c.CandidateType) + " " +
		joinAddrPort(c.IP, strconv.Itoa(int(c.Port))) + " " + c.Protocol
}

// extractSelectedPairFromStats 从 pion GetStats 里取选中的 candidate-pair：
// 优先 transport.selectedCandidatePairId，其次 nominated+succeeded，再其次任意 nominated。
func extractSelectedPairFromStats(report webrtc.StatsReport) *selectedPairInfo {
	locals := map[string]webrtc.ICECandidateStats{}
	remotes := map[string]webrtc.ICECandidateStats{}
	var pairs []webrtc.ICECandidatePairStats
	selectedID := ""
	for _, stat := range report {
		switch st := stat.(type) {
		case webrtc.TransportStats:
			if st.SelectedCandidatePairID != "" {
				selectedID = st.SelectedCandidatePairID
			}
		case webrtc.ICECandidatePairStats:
			pairs = append(pairs, st)
		case webrtc.ICECandidateStats:
			switch st.Type {
			case webrtc.StatsTypeLocalCandidate:
				locals[st.ID] = st
			case webrtc.StatsTypeRemoteCandidate:
				remotes[st.ID] = st
			}
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	var chosen *webrtc.ICECandidatePairStats
	if selectedID != "" {
		for i := range pairs {
			if pairs[i].ID == selectedID {
				chosen = &pairs[i]
				break
			}
		}
	}
	if chosen == nil {
		for i := range pairs {
			if pairs[i].Nominated && pairs[i].State == webrtc.StatsICECandidatePairStateSucceeded {
				chosen = &pairs[i]
				break
			}
		}
	}
	if chosen == nil {
		for i := range pairs {
			if pairs[i].Nominated {
				chosen = &pairs[i]
				break
			}
		}
	}
	if chosen == nil {
		return nil
	}
	info := &selectedPairInfo{
		LocalID:       chosen.LocalCandidateID,
		RemoteID:      chosen.RemoteCandidateID,
		RTTMs:         chosen.CurrentRoundTripTime * 1000,
		BytesSent:     chosen.BytesSent,
		BytesReceived: chosen.BytesReceived,
		State:         string(chosen.State),
		Nominated:     chosen.Nominated,
		Selected: (selectedID != "" && chosen.ID == selectedID) ||
			(chosen.Nominated && chosen.State == webrtc.StatsICECandidatePairStateSucceeded),
	}
	if local, ok := locals[chosen.LocalCandidateID]; ok {
		info.LocalType = iceCandidateTypeString(local.CandidateType)
		info.LocalText = formatStatsCandidate(local)
	} else {
		info.LocalText = "未知"
	}
	if remote, ok := remotes[chosen.RemoteCandidateID]; ok {
		info.RemoteType = iceCandidateTypeString(remote.CandidateType)
		info.RemoteText = formatStatsCandidate(remote)
	} else {
		info.RemoteText = "未知"
	}
	return info
}
