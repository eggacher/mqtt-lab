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
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"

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

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		p.pump(id, "C->B", clientConn, upstreamConn)
		// 客户端方向结束（DISCONNECT 后关闭或网络断开）：关闭两个连接让另一方向也退出
		clientConn.Close()
		upstreamConn.Close()
	}()
	go func() {
		defer wg.Done()
		p.pump(id, "B->C", upstreamConn, clientConn)
		clientConn.Close()
		upstreamConn.Close()
	}()
	wg.Wait()
	p.logf("conn=%d 代理结束", id)
}

// pump 从一个方向逐包读取 MQTT 报文、打印、再把原始字节转发给另一端。
//
// 这里用 mqtt.ReadPacket 直接读 net.Conn：它内部用 io.ReadFull 精确读取
// "固定头 + 剩余长度 + 报文体"，不会多读字节，所以可以边解析边转发。
func (p *proxy) pump(id int, dir string, src, dst net.Conn) {
	for {
		pkt, raw, err := labmqtt.ReadPacket(src)
		if err != nil {
			if err != io.EOF {
				p.logf("conn=%d %s 读取结束: %v", id, dir, err)
			} else {
				p.logf("conn=%d %s 连接关闭 (EOF)", id, dir)
			}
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

// hexSpaced 把字节格式化成 "10 14 00 04 ..." 形式。
func hexSpaced(b []byte) string {
	raw := hex.EncodeToString(b)
	parts := make([]string, 0, len(b))
	for i := 0; i+1 < len(raw); i += 2 {
		parts = append(parts, raw[i:i+2])
	}
	return strings.Join(parts, " ")
}
