#!/usr/bin/env python3
"""raw_probe.py - 用原始 socket 发几个"标准客户端发不出来"的报文，验证 broker 的协议校验。

标准 MQTT 客户端（mosquitto_pub/mosquitto_sub）会在本地拦住非法 topic，
所以要验证"服务端会拒绝非法报文"，只能手拼字节直接写 socket。

用法:
  python3 interop/raw_probe.py keepalive  HOST PORT
      发 CONNECT(keepalive=2) 后保持沉默，验证 broker 在约 3 秒（1.5 倍）后断开连接 [MQTT-3.1.2-5]。
  python3 interop/raw_probe.py bad-topic  HOST PORT
      发 PUBLISH(topic="a/+/b")，验证 broker 按协议错误断开连接 [MQTT-3.3.2-2]。
  python3 interop/raw_probe.py bad-filter HOST PORT
      发 SUBSCRIBE(filter="a/#/b")，验证 broker 拒绝该非法订阅 [MQTT-4.7.3-2]：
      合规的拒绝方式有两种——直接断开连接，或回 SUBACK 失败码 0x80（mochi 用后者）。

脚本成功时退出码为 0，并打印一行可读结果；失败时退出码为 1。
"""

import socket
import sys
import time


def encode_remaining_length(n: int) -> bytes:
    """MQTT 剩余长度 VarInt 编码 [MQTT-2.2.3]。"""
    out = bytearray()
    while True:
        b = n % 128
        n //= 128
        if n > 0:
            b |= 0x80
        out.append(b)
        if n == 0:
            return bytes(out)


def packet(first_byte: int, body: bytes) -> bytes:
    return bytes([first_byte]) + encode_remaining_length(len(body)) + body


def utf8(s: str) -> bytes:
    raw = s.encode("utf-8")
    return len(raw).to_bytes(2, "big") + raw


def connect_packet(client_id: str, keepalive: int = 60) -> bytes:
    """CONNECT：协议名 MQTT、级别 4、CleanSession=1、无遗嘱/用户名/密码。"""
    body = utf8("MQTT") + bytes([4, 0x02]) + keepalive.to_bytes(2, "big") + utf8(client_id)
    return packet(0x10, body)


def connect_and_expect_connack(sock: socket.socket, client_id: str, keepalive: int) -> None:
    sock.sendall(connect_packet(client_id, keepalive))
    # CONNACK 固定 4 字节：20 02 00 00
    ack = sock.recv(4)
    if ack != bytes([0x20, 0x02, 0x00, 0x00]):
        raise RuntimeError(f"CONNACK 不符: {ack.hex(' ')}")


def expect_closed(sock: socket.socket, timeout: float) -> float:
    """等待 broker 关闭连接，返回耗时（秒）；超时则抛异常。"""
    sock.settimeout(timeout)
    start = time.monotonic()
    data = sock.recv(1)
    elapsed = time.monotonic() - start
    if data:
        raise RuntimeError(f"连接未关闭，反而收到字节: {data.hex(' ')}")
    return elapsed


def probe_keepalive(host: str, port: int) -> None:
    # CONNECT 的 keepalive=2 秒，之后什么都不发；按规范 1.5 倍应在 3 秒后断开
    # （mochi 用 keepalive + keepalive/2 计算；取偶数 2 才能精确得到 3 秒）
    sock = socket.create_connection((host, port), timeout=5)
    try:
        connect_and_expect_connack(sock, "probe-keepalive", keepalive=2)
        elapsed = expect_closed(sock, timeout=7)
        if not (2.5 <= elapsed <= 6.0):
            raise RuntimeError(f"断开时间 {elapsed:.2f}s 不在预期的约 3s 附近")
        print(f"PASS keepalive: CONNECT(keepalive=2) 后保持沉默，broker 在 {elapsed:.2f}s 断开连接（1.5 倍超时=3s）")
    finally:
        sock.close()


def probe_bad_topic(host: str, port: int) -> None:
    # PUBLISH QoS0 topic="a/+/b" payload="hi"：主题含通配符，broker 必须断开 [MQTT-3.3.2-2]
    sock = socket.create_connection((host, port), timeout=5)
    try:
        connect_and_expect_connack(sock, "probe-bad-topic", keepalive=30)
        body = utf8("a/+/b") + b"hi"
        sock.sendall(packet(0x30, body))
        elapsed = expect_closed(sock, timeout=3)
        print(f"PASS bad-topic: PUBLISH topic='a/+/b' 被 broker 断开连接（{elapsed:.2f}s）")
    finally:
        sock.close()


def probe_bad_filter(host: str, port: int) -> None:
    # SUBSCRIBE packet id=1 filter="a/#/b" qos=0：'#' 不在最后一层，违反 [MQTT-4.7.3-2]。
    # 服务端有两种合规的拒绝方式：
    #   1. 认为报文畸形直接断开连接；
    #   2. 回 SUBACK，并对该项返回失败码 0x80 [MQTT-3.9.3-2]（mochi 采用这种方式）。
    sock = socket.create_connection((host, port), timeout=5)
    try:
        connect_and_expect_connack(sock, "probe-bad-filter", keepalive=30)
        body = (1).to_bytes(2, "big") + utf8("a/#/b") + bytes([0])
        sock.sendall(packet(0x82, body))
        sock.settimeout(3)
        try:
            data = sock.recv(32)
        except socket.timeout as exc:
            raise RuntimeError("broker 既没有断开连接也没有回 SUBACK") from exc
        if data == b"":
            print("PASS bad-filter: SUBSCRIBE filter='a/#/b' 被 broker 直接断开连接")
            return
        if data[0] == 0x90 and len(data) >= 5 and data[4] == 0x80:
            print(f"PASS bad-filter: SUBSCRIBE filter='a/#/b' 被拒绝，SUBACK 返回码 0x80 (bytes={data.hex(' ')})")
            return
        raise RuntimeError(f"意外的响应: {data.hex(' ')}")
    finally:
        sock.close()


def main() -> int:
    if len(sys.argv) != 4:
        print(__doc__, file=sys.stderr)
        return 2
    action, host, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
    try:
        if action == "keepalive":
            probe_keepalive(host, port)
        elif action == "bad-topic":
            probe_bad_topic(host, port)
        elif action == "bad-filter":
            probe_bad_filter(host, port)
        else:
            print(f"未知动作: {action}", file=sys.stderr)
            return 2
    except Exception as exc:  # noqa: BLE001 - 探针脚本直接把失败原因打印出来
        print(f"FAIL {action}: {exc}")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
