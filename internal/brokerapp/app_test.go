package brokerapp

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	labmqtt "github.com/eggacher/mqtt-lab/broker/mqtt"
)

func startApp(t *testing.T, cfg Config) *App {
	t.Helper()
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:0"
	}
	if cfg.EventOut == nil {
		cfg.EventOut = io.Discard
	}
	if cfg.MochiLogOut == nil {
		cfg.MochiLogOut = io.Discard
	}
	app, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := app.Serve(); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return app
}

// connectRaw 用我们自己的 broker/mqtt 编码发 CONNECT，读回 broker 的第一个报文。
// 返回 CONNACK 或连接是否被直接关闭（ack == nil）。
func connectRaw(t *testing.T, addr string, c *labmqtt.Connect) (*labmqtt.Connack, bool) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	raw, err := c.Encode()
	if err != nil {
		t.Fatalf("Encode CONNECT: %v", err)
	}
	if _, err := conn.Write(raw); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	p, _, err := labmqtt.ReadPacket(conn)
	if err != nil {
		// 没有 CONNACK：broker 直接关闭了连接
		return nil, true
	}
	ack, ok := p.(*labmqtt.Connack)
	if !ok {
		t.Fatalf("期望 CONNACK，收到 %s", labmqtt.Describe(p))
	}
	return ack, false
}

func TestAllowAnonymousDefault(t *testing.T) {
	app := startApp(t, Config{AllowAnonymous: true})
	ack, closed := connectRaw(t, app.Addr(), labmqtt.NewConnect("anon-1"))
	if closed {
		t.Fatal("匿名连接不应被直接关闭")
	}
	if ack.ReturnCode != labmqtt.ConnackAccepted {
		t.Fatalf("匿名连接返回码 = 0x%02x，期望 0", ack.ReturnCode)
	}
}

func TestAuthHookWithFile(t *testing.T) {
	dir := t.TempDir()
	usersPath := filepath.Join(dir, "users.txt")
	if err := os.WriteFile(usersPath, []byte("# demo users\nalice:secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := startApp(t, Config{
		AllowAnonymous: false,
		AuthFile:       usersPath,
		// EventOut/MochiLogOut 默认分别 stdout/stderr，这里不开启 debug，避免测试输出噪音
	})
	addr := app.Addr()

	// 1. 正确用户名密码：接受
	c := labmqtt.NewConnect("auth-ok")
	c.HasUsername = true
	c.Username = "alice"
	c.HasPassword = true
	c.Password = []byte("secret")
	ack, closed := connectRaw(t, addr, c)
	if closed || ack.ReturnCode != labmqtt.ConnackAccepted {
		t.Fatalf("正确密码应被接受：closed=%t ack=%+v", closed, ack)
	}

	// 2. 错误密码：回非 0 CONNACK 并关闭
	c = labmqtt.NewConnect("auth-bad-pass")
	c.HasUsername = true
	c.Username = "alice"
	c.HasPassword = true
	c.Password = []byte("wrong")
	ack, closed = connectRaw(t, addr, c)
	if closed {
		t.Fatal("密码错误应先回 CONNACK 再关闭，而不是直接断开")
	}
	if ack.ReturnCode == labmqtt.ConnackAccepted {
		t.Fatal("密码错误不应被接受")
	}

	// 3. 不允许匿名：不带用户名回非 0 CONNACK
	ack, closed = connectRaw(t, addr, labmqtt.NewConnect("auth-anon"))
	if closed {
		t.Fatal("匿名连接应先回 CONNACK 再关闭")
	}
	if ack.ReturnCode == labmqtt.ConnackAccepted {
		t.Fatal("allow-anonymous=false 时匿名连接不应被接受")
	}
}

func TestProtocolVersion31Rejected(t *testing.T) {
	app := startApp(t, Config{AllowAnonymous: true})
	// MQTT 3.1（协议级别 3）：brokerapp 把 MinimumProtocolVersion 设为 4，
	// 应回 CONNACK 0x01（不支持的协议版本）[MQTT-3.1.2-2]。
	c := labmqtt.NewConnect("v31-client")
	c.ProtocolName = "MQIsdp"
	c.ProtocolLevel = 3
	ack, closed := connectRaw(t, app.Addr(), c)
	if closed {
		t.Fatal("协议级别 3 应先回 CONNACK 0x01 再关闭")
	}
	if ack.ReturnCode != labmqtt.ConnackUnacceptableProtocol {
		t.Fatalf("协议级别 3 返回码 = 0x%02x，期望 0x01", ack.ReturnCode)
	}
}

func TestInvalidAuthFileFailsStartup(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad-users.txt")
	if err := os.WriteFile(bad, []byte("missing-colon\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Addr: "127.0.0.1:0", AllowAnonymous: false, AuthFile: bad}); err == nil {
		t.Fatal("auth 文件格式错误时 New 应返回错误")
	}
	if _, err := New(Config{Addr: "127.0.0.1:0", AuthFile: filepath.Join(dir, "nope.txt")}); err == nil {
		t.Fatal("auth 文件不存在时 New 应返回错误")
	}
}
