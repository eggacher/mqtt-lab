// Command weblab 是一个只用 Go 标准库的静态文件服务器，用来把 web/ 目录里的
// 网页观看端（index.html）和假摄像头（fakecam.html）发给浏览器。
//
// 典型用法（仓库根目录）：
//
//	go run ./cmd/weblab -addr :8090 -dir ./web
//	# 或者 ./bin/weblab -addr :8090 -dir ./web
//
// 它本身不跑 MQTT / WebRTC：浏览器连的 broker 由 mqttd 的 -ws-addr（默认 :8086）提供，
// 视频流是浏览器与摄像头端之间 P2P 直连（同一 Wi-Fi 下不需要 STUN/TURN）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

func main() {
	addr := flag.String("addr", ":8090", "HTTP 监听地址（例如 :8090 或 127.0.0.1:8090）")
	dir := flag.String("dir", "./web", "静态文件目录（默认 ./web）")
	wsAddr := flag.String("ws-addr", ":8086", "只用于启动时打印默认 WS 地址，需与 mqttd 的 -ws-addr 保持一致")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "weblab 不接受位置参数: %v\n", flag.Args())
		flag.Usage()
		os.Exit(2)
	}

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		log.Fatalf("解析 -dir 失败: %v", err)
	}
	info, err := os.Stat(absDir)
	if err != nil {
		log.Fatalf("静态目录不可用（%s）: %v；请在仓库根目录运行，或用 -dir 指向 web/ 目录", absDir, err)
	}
	if !info.IsDir() {
		log.Fatalf("-dir 需要是目录: %s", absDir)
	}

	_, port, err := net.SplitHostPort(*addr)
	if err != nil {
		log.Fatalf("-addr 格式应为 HOST:PORT 或 :PORT: %v", err)
	}
	_, wsPort, err := net.SplitHostPort(*wsAddr)
	if err != nil {
		log.Fatalf("-ws-addr 格式应为 HOST:PORT 或 :PORT: %v", err)
	}

	lanIPs := localIPv4Addrs()
	primary := ""
	if len(lanIPs) > 0 {
		primary = lanIPs[0]
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newHandler(absDir),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("weblab 正在监听 %s", *addr)
	log.Printf("静态目录: %s", absDir)

	// 页面所在主机 = 浏览器访问 weblab 用的主机名；网页端据此推导默认 WS 地址。
	if primary != "" {
		log.Printf("局域网访问: http://%s:%s/  （index.html 默认连 ws://%s:%s）", primary, port, primary, wsPort)
	}
	log.Printf("本机访问:   http://localhost:%s/  （index.html 默认连 ws://localhost:%s）", port, wsPort)
	log.Printf("网页观看端: http://localhost:%s/index.html?cam=phone", port)
	log.Printf("假摄像头:   http://localhost:%s/fakecam.html  （必须用 localhost/127.0.0.1 打开：浏览器只在安全上下文允许网页摄像头）", port)
	if primary != "" {
		log.Printf("一键自动观看: http://%s:%s/index.html?cam=phone&auto=1", primary, port)
	}
	log.Printf("提示: 先启动 mqttd -addr :1883 -ws-addr %s；浏览器里开两个标签页即可自测", *wsAddr)

	// 优雅关闭：Ctrl-C / SIGTERM。
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, os.Interrupt)
	select {
	case err := <-errCh:
		log.Fatalf("weblab 启动失败: %v", err)
	case sig := <-sigCh:
		log.Printf("收到退出信号 %v，正在关闭 weblab……", sig)
		_ = srv.Close()
	}
}

// newHandler 返回静态文件处理器：禁用缓存（开发时改了 js/css 刷新即可生效）。
func newHandler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	})
}

// localIPv4Addrs 返回本机非回环、已启用的 IPv4 地址，最可能是 Wi-Fi/以太网局域网地址的排最前
// （例如 Mac 上的 192.168.2.16）。VPN/utun 的 198.18.x 或点对点地址会排在私有网段之后。
func localIPv4Addrs() []string {
	scores := map[string]int{}
	add := func(ip string, score int) {
		if ip == "" {
			return
		}
		parsed := net.ParseIP(ip)
		if parsed == nil || parsed.IsLoopback() || parsed.To4() == nil {
			return
		}
		// 同一个地址只保留最高分
		if old, ok := scores[ip]; !ok || score > old {
			scores[ip] = score
		}
	}

	// UDP Dial 不发包，只让内核选默认路由的源地址（有 VPN 时可能是 utun 地址，只作兜底）。
	if conn, err := net.Dial("udp4", "8.8.8.8:80"); err == nil {
		if ua, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			add(ua.IP.String(), 10)
		}
		_ = conn.Close()
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return sortedAddrs(scores)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			score := 1
			if ip.IsPrivate() { // 10/8、172.16/12、192.168/16：典型局域网 Wi-Fi 地址
				score += 40
			}
			if iface.Flags&net.FlagBroadcast != 0 {
				score += 10
			}
			if iface.Flags&net.FlagPointToPoint != 0 {
				score -= 20 // utun/ppp 等隧道地址
			}
			add(ip.To4().String(), score)
		}
	}
	return sortedAddrs(scores)
}

func sortedAddrs(scores map[string]int) []string {
	type candidate struct {
		ip    string
		score int
	}
	list := make([]candidate, 0, len(scores))
	for ip, score := range scores {
		list = append(list, candidate{ip: ip, score: score})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].ip < list[j].ip
	})
	out := make([]string, 0, len(list))
	for _, c := range list {
		out = append(out, c.ip)
	}
	return out
}
