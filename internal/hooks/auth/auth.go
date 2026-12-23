// Package auth 是给 mochi-mqtt 用的认证 hook：支持"允许匿名"开关和 user:pass 用户表。
//
// mochi 的连接认证流程是：框架解析完 CONNECT 后调用所有 hook 的
// OnConnectAuthenticate；只要有一个 hook 返回 true 就放行，全部返回 false 则回
// CONNACK 0x04/0x05 并断开 [MQTT-3.1.4-2]。
package auth

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
)

// Options 是 auth hook 的配置，由 mqttd 的 -allow-anonymous / -auth-file 组装。
type Options struct {
	// AllowAnonymous=true 时，没有提供用户名的连接直接放行；默认 true。
	AllowAnonymous bool
	// Users 是 user -> password 表（一般从 -auth-file 读入）。
	Users map[string]string
	// FilePath 可选：auth-file 路径，每行 "user:pass"，忽略空行与 # 开头的注释。
	// 与 Users 同时存在时合并（Users 优先）。
	FilePath string
}

// Hook 实现 mochi 的认证与 ACL 回调。
type Hook struct {
	mqtt.HookBase
	opts *Options
}

// ID 返回 hook 的唯一标识。
func (h *Hook) ID() string { return "lab-auth" }

// Provides 告诉 mochi 这个 hook 负责哪些回调。
func (h *Hook) Provides(b byte) bool {
	return bytes.Contains([]byte{
		mqtt.OnConnectAuthenticate,
		mqtt.OnACLCheck,
	}, []byte{b})
}

// Init 读取配置与用户文件。
func (h *Hook) Init(config any) error {
	opts := &Options{AllowAnonymous: true}
	if config != nil {
		c, ok := config.(*Options)
		if !ok {
			return mqtt.ErrInvalidConfigType
		}
		opts = c
	}
	users := make(map[string]string)
	if opts.FilePath != "" {
		fileUsers, err := ParseUsersFile(opts.FilePath)
		if err != nil {
			return err
		}
		for u, p := range fileUsers {
			users[u] = p
		}
	}
	for u, p := range opts.Users {
		users[u] = p
	}
	h.opts = &Options{AllowAnonymous: opts.AllowAnonymous, Users: users}

	if h.Log != nil {
		h.Log.Info("auth hook 已加载",
			"allow_anonymous", h.opts.AllowAnonymous,
			"users", len(h.opts.Users))
	}
	return nil
}

// ParseUsersFile 解析 "user:pass" 用户文件（每行一条，支持 # 注释和空行）。
func ParseUsersFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("读取 auth 文件失败: %w", err)
	}
	defer f.Close()

	users := make(map[string]string)
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		user, pass, ok := strings.Cut(line, ":")
		if !ok || user == "" {
			return nil, fmt.Errorf("auth 文件第 %d 行格式错误（需要 user:pass）: %q", lineNo, line)
		}
		users[user] = pass
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("读取 auth 文件失败: %w", err)
	}
	return users, nil
}

// OnConnectAuthenticate 判断这条 CONNECT 是否放行。
//
// 规则（对应 mqttd 的 -allow-anonymous 与 -auth-file）：
//   - 带了用户名，且配置了用户表：必须用户名存在且密码一致；
//   - 带了用户名，但没配置任何用户表：看 AllowAnonymous（默认放行）；
//   - 没带用户名：看 AllowAnonymous。
func (h *Hook) OnConnectAuthenticate(cl *mqtt.Client, pk packets.Packet) bool {
	username := string(pk.Connect.Username)
	if pk.Connect.UsernameFlag {
		if len(h.opts.Users) == 0 {
			return h.opts.AllowAnonymous
		}
		want, ok := h.opts.Users[username]
		if ok && want == string(pk.Connect.Password) {
			return true
		}
		if h.Log != nil {
			h.Log.Info("认证失败：用户名或密码不正确", "client", cl.ID, "username", username)
		}
		return false
	}
	return h.opts.AllowAnonymous
}

// OnACLCheck 本 lab 不做主题级权限控制，一律放行。
func (h *Hook) OnACLCheck(cl *mqtt.Client, topic string, write bool) bool { return true }
