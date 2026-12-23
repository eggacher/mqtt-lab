// Command stuncheck 对一组 STUN 服务器发 Binding Request（RFC 5389），
// 打印哪些服务器可达以及服务器返回的映射地址（XOR-MAPPED-ADDRESS），
// 用来在联调「P2P 直播」前确认 STUN 服务器在当前网络下是否可用。
//
// 用法:
//
//	stuncheck                                   # 默认三个公共 STUN
//	stuncheck -servers stun:stun.miwifi.com:3478,stun:stun.l.google.com:19302
//	stuncheck -timeout 5s -v
//
// 退出码：0 = 至少一个 STUN 服务器可达；1 = 全部不可达（或参数错误）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/pion/stun/v4"
)

// defaultServers 与 Android「P2P 直播」Tab 的默认 STUN 列表保持一致。
var defaultServers = []string{
	"stun:stun.miwifi.com:3478",
	"stun:stun.chat.bilibili.com:3478",
	"stun:stun.l.google.com:19302",
}

// probeResult 是一台 STUN 服务器的探测结果。
type probeResult struct {
	server     string // 原始写法（stun:host:port）
	address    string // host:port（实际拨号地址）
	reachable  bool
	mappedAddr string // 服务器返回的映射地址 host:port
	mappedIP   string
	mappedPort int
	rttMs      float64
	err        error
}

func main() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("stuncheck", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	serversFlag := fs.String("servers", strings.Join(defaultServers, ","), "STUN 服务器列表，逗号分隔（stun:host:port 或 host:port）")
	timeout := fs.Duration("timeout", 3*time.Second, "单台服务器的超时时间")
	verbose := fs.Bool("v", false, "打印每台服务器的详细过程")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	servers := parseServers(*serversFlag)
	if len(servers) == 0 {
		fmt.Fprintln(os.Stderr, "-servers 不能为空")
		return 2
	}

	fmt.Printf("stuncheck：探测 %d 台 STUN 服务器（单台超时 %s）\n", len(servers), *timeout)
	okCount := 0
	for i, srv := range servers {
		addr, err := normalizeServer(srv)
		if err != nil {
			fmt.Printf("[%d/%d] %-40s FAIL %v\n", i+1, len(servers), srv, err)
			continue
		}
		res := probe(srv, addr, *timeout, *verbose)
		if res.reachable {
			okCount++
			fmt.Printf("[%d/%d] %-40s OK   映射地址=%s（%.0f ms）\n",
				i+1, len(servers), res.server, res.mappedAddr, res.rttMs)
		} else {
			fmt.Printf("[%d/%d] %-40s FAIL %v\n", i+1, len(servers), res.server, res.err)
		}
	}
	fmt.Printf("汇总：%d/%d 台可达\n", okCount, len(servers))
	if okCount == 0 {
		return 1
	}
	return 0
}

// parseServers 把逗号/换行/分号分隔的列表切成去重后的服务器列表。
func parseServers(raw string) []string {
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';'
	}) {
		s := strings.TrimSpace(part)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// normalizeServer 把 `stun:host:port` / `stuns:host` / `host:port` 统一成拨号用的 `host:port`。
// 不带端口时按 RFC 5389 默认 3478。
func normalizeServer(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("空服务器地址")
	}
	lower := strings.ToLower(s)
	for _, prefix := range []string{"stun:", "stuns:", "stun+tcp:", "stuns+tcp:"} {
		if strings.HasPrefix(lower, prefix) {
			s = s[len(prefix):]
			break
		}
	}
	s = strings.TrimSuffix(s, "?transport=udp")
	s = strings.TrimSuffix(s, "?transport=tcp")
	if s == "" {
		return "", fmt.Errorf("无效的 STUN 服务器：%q", raw)
	}
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s, nil
	}
	// 没有端口：补默认 3478（IPv6 字面量用 [...] 包一下）
	if strings.Contains(s, ":") && !strings.HasPrefix(s, "[") {
		return "[" + s + "]:3478", nil
	}
	return s + ":3478", nil
}

// probe 向一台 STUN 服务器发 Binding Request，拿到 XOR-MAPPED-ADDRESS（或 MAPPED-ADDRESS）。
func probe(server, address string, timeout time.Duration, verbose bool) probeResult {
	res := probeResult{server: server, address: address}
	start := time.Now()

	conn, err := net.DialTimeout("udp", address, timeout)
	if err != nil {
		res.err = err
		return res
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))

	client, err := stun.NewClient(conn)
	if err != nil {
		_ = conn.Close()
		res.err = err
		return res
	}
	defer func() {
		_ = client.Close()
		_ = conn.Close()
	}()

	msg, err := stun.Build(stun.TransactionID, stun.BindingRequest)
	if err != nil {
		res.err = err
		return res
	}
	if verbose {
		log.Printf("%s → 发送 Binding Request（%d 字节，txid=%x）", address, len(msg.Raw), msg.TransactionID)
	}

	type cbResult struct {
		mapped string
		ip     string
		port   int
		err    error
	}
	cbCh := make(chan cbResult, 1)
	go func() {
		cbErr := client.Do(msg, func(event stun.Event) {
			if event.Error != nil {
				cbCh <- cbResult{err: event.Error}
				return
			}
			var xorAddr stun.XORMappedAddress
			if err := xorAddr.GetFrom(event.Message); err == nil {
				cbCh <- cbResult{mapped: xorAddr.String(), ip: xorAddr.IP.String(), port: xorAddr.Port}
				return
			}
			var mapped stun.MappedAddress
			if err := mapped.GetFrom(event.Message); err == nil {
				cbCh <- cbResult{mapped: mapped.String(), ip: mapped.IP.String(), port: mapped.Port}
				return
			}
			cbCh <- cbResult{err: errors.New("响应里没有 XOR-MAPPED-ADDRESS / MAPPED-ADDRESS")}
		})
		if cbErr != nil {
			select {
			case cbCh <- cbResult{err: cbErr}:
			default:
			}
		}
	}()

	select {
	case r := <-cbCh:
		res.rttMs = float64(time.Since(start).Microseconds()) / 1000.0
		if r.err != nil {
			res.err = r.err
			return res
		}
		res.reachable = true
		res.mappedAddr = r.mapped
		res.mappedIP = r.ip
		res.mappedPort = r.port
		if verbose {
			log.Printf("%s ← 映射地址 %s", address, r.mapped)
		}
	case <-time.After(timeout):
		_ = client.Close()
		res.rttMs = float64(time.Since(start).Microseconds()) / 1000.0
		res.err = fmt.Errorf("等待响应超时（%s）", timeout)
	}
	return res
}
