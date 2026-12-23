// Command test-turn-client checks allocation against an isolated test server.
package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/pion/turn/v5"
)

func allocate(username, password string) error {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer conn.Close()
	client, err := turn.NewClient(&turn.ClientConfig{TURNServerAddr: "127.0.0.1:3478", Conn: conn, Username: username, Password: password, RTO: 100 * time.Millisecond})
	if err != nil {
		return err
	}
	defer client.Close()
	if err = client.Listen(); err != nil {
		return err
	}
	relay, err := client.Allocate()
	if err != nil {
		return err
	}
	return relay.Close()
}

// A raw unauthenticated Allocate must receive an explicit 401 challenge.
func anonymousChallenge() error {
	conn, err := net.DialTimeout("udp4", "127.0.0.1:3478", time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	request := []byte{0x00, 0x03, 0x00, 0x08, 0x21, 0x12, 0xa4, 0x42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 0x00, 0x19, 0x00, 0x04, 17, 0, 0, 0}
	if _, err = conn.Write(request); err != nil {
		return err
	}
	buf := make([]byte, 2048)
	n, err := conn.Read(buf)
	if err != nil {
		return err
	}
	if n < 20 || binary.BigEndian.Uint16(buf[:2]) != 0x0113 || string(buf[8:20]) != string(request[8:20]) {
		return fmt.Errorf("unexpected Allocate response")
	}
	for offset := 20; offset+4 <= n; {
		typ := binary.BigEndian.Uint16(buf[offset:])
		size := int(binary.BigEndian.Uint16(buf[offset+2:]))
		offset += 4
		if offset+size > n {
			return fmt.Errorf("invalid STUN attribute")
		}
		if typ == 9 && size >= 4 && buf[offset+2] == 4 && buf[offset+3] == 1 {
			return nil
		}
		offset += (size + 3) &^ 3
	}
	return fmt.Errorf("anonymous Allocate did not receive 401")
}

func main() {
	if err := anonymousChallenge(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := allocate("integration-user", "incorrect"); err == nil {
		fmt.Fprintln(os.Stderr, "wrong password allocated a relay")
		os.Exit(1)
	}
	if err := allocate("integration-user", "integration-password"); err != nil {
		fmt.Fprintln(os.Stderr, "authorized allocation:", err)
		os.Exit(1)
	}
	fmt.Println("anonymous challenged, incorrect password rejected, authorized allocation succeeded")
}
