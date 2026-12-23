package auth

import (
	"os"
	"path/filepath"
	"testing"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
)

func TestParseUsersFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "users.txt")
	content := "# 用户文件示例\n\nalice:secret\n  bob:pw  \n# 注释行\ncarol:with:colon\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	users, err := ParseUsersFile(path)
	if err != nil {
		t.Fatalf("ParseUsersFile: %v", err)
	}
	want := map[string]string{"alice": "secret", "bob": "pw", "carol": "with:colon"}
	if len(users) != len(want) {
		t.Fatalf("用户数量 = %d，期望 %d: %v", len(users), len(want), users)
	}
	for u, p := range want {
		if users[u] != p {
			t.Errorf("用户 %s 密码 = %q，期望 %q", u, users[u], p)
		}
	}

	// 非法行要报错
	bad := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(bad, []byte("nocolon\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseUsersFile(bad); err == nil {
		t.Error("缺少冒号的行应报错")
	}
	if _, err := ParseUsersFile(filepath.Join(dir, "missing.txt")); err == nil {
		t.Error("文件不存在应报错")
	}
}

func TestOnConnectAuthenticate(t *testing.T) {
	connectPkt := func(username string, usernameFlag bool, password string, passwordFlag bool) packets.Packet {
		return packets.Packet{
			Connect: packets.ConnectParams{
				Username:     []byte(username),
				UsernameFlag: usernameFlag,
				Password:     []byte(password),
				PasswordFlag: passwordFlag,
			},
		}
	}

	cases := []struct {
		name string
		opts *Options
		pk   packets.Packet
		want bool
	}{
		{
			name: "匿名开关打开 + 无用户表：不带用户名放行",
			opts: &Options{AllowAnonymous: true},
			pk:   connectPkt("", false, "", false),
			want: true,
		},
		{
			name: "匿名开关打开 + 无用户表：带用户名也放行",
			opts: &Options{AllowAnonymous: true},
			pk:   connectPkt("anyone", true, "", false),
			want: true,
		},
		{
			name: "匿名开关关闭 + 无用户表：不带用户名拒绝",
			opts: &Options{AllowAnonymous: false},
			pk:   connectPkt("", false, "", false),
			want: false,
		},
		{
			name: "匿名开关关闭 + 无用户表：带用户名也拒绝",
			opts: &Options{AllowAnonymous: false},
			pk:   connectPkt("alice", true, "", false),
			want: false,
		},
		{
			name: "有用户表：正确用户名密码放行",
			opts: &Options{AllowAnonymous: false, Users: map[string]string{"alice": "secret"}},
			pk:   connectPkt("alice", true, "secret", true),
			want: true,
		},
		{
			name: "有用户表：密码错误拒绝",
			opts: &Options{AllowAnonymous: false, Users: map[string]string{"alice": "secret"}},
			pk:   connectPkt("alice", true, "wrong", true),
			want: false,
		},
		{
			name: "有用户表：未知用户拒绝",
			opts: &Options{AllowAnonymous: false, Users: map[string]string{"alice": "secret"}},
			pk:   connectPkt("bob", true, "secret", true),
			want: false,
		},
		{
			name: "有用户表 + 允许匿名：不带用户名仍放行",
			opts: &Options{AllowAnonymous: true, Users: map[string]string{"alice": "secret"}},
			pk:   connectPkt("", false, "", false),
			want: true,
		},
		{
			name: "有用户表 + 允许匿名：密码错误依然拒绝",
			opts: &Options{AllowAnonymous: true, Users: map[string]string{"alice": "secret"}},
			pk:   connectPkt("alice", true, "bad", true),
			want: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &Hook{}
			if err := h.Init(c.opts); err != nil {
				t.Fatalf("Init: %v", err)
			}
			cl := &mqtt.Client{ID: "test-client"}
			if got := h.OnConnectAuthenticate(cl, c.pk); got != c.want {
				t.Fatalf("OnConnectAuthenticate = %t，期望 %t", got, c.want)
			}
			// ACL 一律放行
			if !h.OnACLCheck(cl, "any/topic", true) {
				t.Fatal("OnACLCheck 应返回 true")
			}
		})
	}
}

func TestInitLoadsAuthFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "users.txt")
	if err := os.WriteFile(path, []byte("alice:secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &Hook{}
	if err := h.Init(&Options{AllowAnonymous: false, FilePath: path}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	cl := &mqtt.Client{ID: "c"}
	pk := packets.Packet{Connect: packets.ConnectParams{
		Username: []byte("alice"), UsernameFlag: true,
		Password: []byte("secret"), PasswordFlag: true,
	}}
	if !h.OnConnectAuthenticate(cl, pk) {
		t.Fatal("auth 文件里的用户应通过认证")
	}
	if h.Provides(mqtt.OnConnectAuthenticate) == false || h.Provides(mqtt.OnACLCheck) == false {
		t.Fatal("Provides 应声明 OnConnectAuthenticate 与 OnACLCheck")
	}
	if h.ID() == "" {
		t.Fatal("ID 不应为空")
	}
}
