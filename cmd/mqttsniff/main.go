// Command mqttsniff 是一个"能看懂 MQTT"的 TCP 代理（学习用抓包工具）。
//
// 它监听一个本地端口，把字节流原样转发给上游 broker，同时用我们自己写的
// broker/mqtt 编解码把客户端 ↔ broker 之间的每个报文逐包打印出来：
//
//	客户端(mqttc/手机 App) → mqttsniff :1884 → mqttd :1883
//
// 用法:
//
//	mqttsniff -listen :1884 -upstream 127.0.0.1:1883
//	mqttsniff -listen :1884 -upstream 127.0.0.1:1883 -hex    # 额外打印十六进制原始字节
//
// 把客户端（或手机 App）的 broker 地址改成 mqttsniff 的监听地址，就能看到完整的
// CONNECT / SUBSCRIBE / PUBLISH / PUBACK ... 报文流。
package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	labmqtt "github.com/eggacher/mqtt-lab/broker/mqtt"
)

func usage() {
	fmt.Fprintf(os.Stderr, `mqttsniff - 用 broker/mqtt 编解码逐包打印的 MQTT TCP 代理

用法:
  mqttsniff -listen :1884 -upstream 127.0.0.1:1883 [-hex]

选项:
  -listen    代理监听地址（默认 :1884，客户端连这里）
  -upstream  上游 broker 地址（默认 127.0.0.1:1883）
  -hex       额外打印每个报文的十六进制原始字节

日志里的方向:
  C->B  客户端发往 broker（CONNECT / SUBSCRIBE / PUBLISH / PUBACK ...）
  B->C  broker 发往客户端（CONNACK / SUBACK / PUBLISH / PINGRESP ...）
`)
}

func main() {
	listen := flag.String("listen", ":1884", "代理监听地址")
	upstream := flag.String("upstream", "127.0.0.1:1883", "上游 broker 地址")
	showHex := flag.Bool("hex", false, "打印每个报文的十六进制原始字节")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "mqttsniff 不接受位置参数: %v\n", flag.Args())
		flag.Usage()
		os.Exit(2)
	}

	logger := log.New(os.Stdout, "", log.Ltime|log.Lmicroseconds)
	p := &proxy{
		upstream: *upstream,
		hex:      *showHex,
		logger:   logger,
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatalf("mqttsniff 监听 %s 失败: %v", *listen, err)
	}
	fmt.Fprintf(os.Stderr, "mqttsniff 正在监听 %s → 上游 %s（-hex=%t）\n", ln.Addr(), *upstream, *showHex)
	if err := p.Serve(ln); err != nil {
		log.Fatalf("mqttsniff 退出: %v", err)
	}
}

// proxy 是代理本体。把逻辑放在可复用的结构里，测试可以直接用随机端口启动它。
type proxy struct {
	upstream string
	hex      bool
	logger   *log.Logger

	mu sync.Mutex // 保护 logger 与连接计数
	n  int
}

// Serve 接受代理连接，直到 listener 被关闭。
func (p *proxy) Serve(ln net.Listener) error {
	for {
		clientConn, err := ln.Accept()
		if err != nil {
			return err
		}
		p.mu.Lock()
		p.n++
		id := p.n
		p.mu.Unlock()
		go p.handle(id, clientConn)
	}
}

// logf 串行化日志输出，保证多连接时每行完整。
func (p *proxy) logf(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.logger.Printf(format, args...)
}

// handle 为一条客户端连接建立到上游的连接，并开两个方向的转发 goroutine。
func (p *proxy) handle(id int, clientConn net.Conn) {
	defer clientConn.Close()

	upstreamConn, err := net.Dial("tcp", p.upstream)
	if err != nil {
		p.logf("conn=%d 连接上游 %s 失败: %v", id, p.upstream, err)
		return
	}
	defer upstreamConn.Close()

	p.logf("conn=%d 已建立代理: %s ↔ %s", id, clientConn.RemoteAddr(), p.upstream)

	// passthrough 一旦关闭，表示这条连接上有方向解析失败：两个方向都改用 io.Copy 原样透传。
	var once sync.Once
	passthrough := make(chan struct{})
	switchToCopy := func() { once.Do(func() { close(passthrough) }) }
	isPassthrough := func() bool {
		select {
		case <-passthrough:
			return true
		default:
			return false
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		p.pump(id, "C->B", clientConn, upstreamConn, passthrough, switchToCopy)
		if !isPassthrough() {
			// 普通模式（全程解析成功）：一端结束就断开两端，让另一方向退出
			clientConn.Close()
			upstreamConn.Close()
		}
	}()
	go func() {
		defer wg.Done()
		p.pump(id, "B->C", upstreamConn, clientConn, passthrough, switchToCopy)
		if !isPassthrough() {
			clientConn.Close()
			upstreamConn.Close()
		}
	}()
	wg.Wait()
	p.logf("conn=%d 代理结束", id)
}

// firstBytePollInterval 是等待报文首字节时的轮询间隔。
// 只在"等首字节"时用短超时轮询：这样另一方向解析失败切到透传时，本方向最多 100ms
// 就能跟着切换；而报文读到一半时不会被强行打断（否则会丢掉已从 socket 读走的字节）。
const firstBytePollInterval = 100 * time.Millisecond

// pump 从一个方向逐包读取 MQTT 报文、打印、再把原始字节转发给另一端。
//
// 用 mqtt.ReadPacket 直接读 net.Conn：它内部用 io.ReadFull 精确读取
// "固定头 + 剩余长度 + 报文体"，不会多读字节，所以可以边解析边转发。
//
// 如果某个报文我们的解码器无法解析（我们的校验比 mochi 严格，例如 SUBSCRIBE filter
// "a/#/b" 我们判为畸形而 mochi 会回 SUBACK 0x80），绝不能因此断开连接——那样会改变
// broker 的行为。处理方式是：把已经读出的原始字节原样转发，然后这条连接的两个方向
// 都切换为 io.Copy 透传，直到连接结束。
func (p *proxy) pump(id int, dir string, src, dst net.Conn, passthrough <-chan struct{}, switchToCopy func()) {
	for {
		// 另一方向已经触发透传：本方向也切过去
		select {
		case <-passthrough:
			p.logf("conn=%d %s 连接已切换为透传，本方向开始 io.Copy", id, dir)
			copyRemaining(dst, src)
			return
		default:
		}

		// 只对"读首字节"设置短超时轮询，方便及时感知另一方向已切换到透传
		src.SetReadDeadline(time.Now().Add(firstBytePollInterval))
		var first [1]byte
		if _, err := io.ReadFull(src, first[:]); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue // 没数据，回到循环顶部检查是否已切换透传
			}
			if errors.Is(err, io.EOF) {
				p.logf("conn=%d %s 连接关闭 (EOF)", id, dir)
			} else {
				p.logf("conn=%d %s 读取结束: %v", id, dir, err)
			}
			return
		}
		src.SetReadDeadline(time.Time{}) // 首字节已到，后续按完整报文阻塞读取

		// 读首字节期间另一方向可能已经触发透传：把这个首字节原样转发后再透传
		select {
		case <-passthrough:
			if _, err := dst.Write(first[:]); err != nil {
				p.logf("conn=%d %s 转发失败: %v", id, dir, err)
				return
			}
			p.logf("conn=%d %s 连接已切换为透传，本方向开始 io.Copy", id, dir)
			copyRemaining(dst, src)
			return
		default:
		}

		// 把已读的首字节接回流里，交给我们的解码器读完整报文（raw 会包含这个首字节）
		pkt, raw, err := labmqtt.ReadPacket(io.MultiReader(bytes.NewReader(first[:]), src))
		if err != nil {
			// 解码失败：先转发已经读出的原始字节（含首字节/固定头等），再切透传
			if len(raw) == 0 {
				raw = first[:]
			}
			if _, werr := dst.Write(raw); werr != nil {
				p.logf("conn=%d %s 转发失败: %v", id, dir, werr)
				return
			}
			p.logf("conn=%d %s 无法解析: %v，转为透传", id, dir, err)
			if p.hex {
				p.logf("conn=%d %s raw[%d]=%s", id, dir, len(raw), hexSpaced(raw))
			}
			switchToCopy()
			copyRemaining(dst, src)
			return
		}

		// 逐包打印：方向 + 类型 + 字段摘要（来自我们自己的 mqtt.Describe）
		p.logf("conn=%d %s %s", id, dir, labmqtt.Describe(pkt))
		if p.hex {
			p.logf("conn=%d %s raw[%d]=%s", id, dir, len(raw), hexSpaced(raw))
		}
		if _, err := dst.Write(raw); err != nil {
			p.logf("conn=%d %s 转发失败: %v", id, dir, err)
			return
		}
	}
}

// copyRemaining 把 src 的剩余字节原样复制到 dst，直到连接结束。
// 正常 EOF 时半关闭 dst 的写方向（让对端知道这边说完了），另一方向还能把剩余数据发完；
// 遇到错误则关闭两端，避免另一方向永远阻塞。
func copyRemaining(dst, src net.Conn) {
	_ = src.SetReadDeadline(time.Time{}) // 清掉首字节轮询留下的读超时
	_, err := io.Copy(dst, src)
	if err != nil {
		_ = src.Close()
		_ = dst.Close()
		return
	}
	closeWrite(dst)
}

// closeWrite 尽力半关闭连接的写方向（TCP 支持 CloseWrite；其他类型退化为 Close）。
func closeWrite(conn net.Conn) {
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = conn.Close()
}

// hexSpaced 把字节格式化成 "10 14 00 04 ..." 形式。
func hexSpaced(b []byte) string {
	raw := hex.EncodeToString(b)
	parts := make([]string, 0, len(b))
	for i := 0; i+1 < len(raw); i += 2 {
		parts = append(parts, raw[i:i+2])
	}
	return strings.Join(parts, " ")
}
