package main

import "testing"

func TestParseServers(t *testing.T) {
	got := parseServers("stun:a:3478, stun:b:3478\nstun:a:3478;;")
	if len(got) != 2 || got[0] != "stun:a:3478" || got[1] != "stun:b:3478" {
		t.Errorf("parseServers = %v，期望两个去重后的服务器", got)
	}
	if got := parseServers("  \n , ; "); len(got) != 0 {
		t.Errorf("空列表应返回 0 项，得到 %v", got)
	}
}

func TestNormalizeServer(t *testing.T) {
	cases := []struct {
		in   string
		want string
		bad  bool
	}{
		{"stun:stun.miwifi.com:3478", "stun.miwifi.com:3478", false},
		{"stuns:stun.example.com:5349", "stun.example.com:5349", false},
		{"stun:stun.l.google.com:19302", "stun.l.google.com:19302", false},
		{"stun:stun.example.com", "stun.example.com:3478", false},
		{"stun.example.com:3478", "stun.example.com:3478", false},
		{"stun.example.com", "stun.example.com:3478", false},
		{"stun:turn.example.com:3478?transport=udp", "turn.example.com:3478", false},
		{"", "", true},
		{"stun:", "", true},
	}
	for _, c := range cases {
		got, err := normalizeServer(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("normalizeServer(%q) 应报错，得到 %q", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("normalizeServer(%q) 报错：%v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("normalizeServer(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}
