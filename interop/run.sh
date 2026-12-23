#!/usr/bin/env bash
#
# interop/run.sh - MQTT 3.1.1 互通测试：我们的 broker vs 标准客户端 mosquitto。
#
# 流程：
#   1. 编译我们的 mqttd（broker）与 mqttc（命令行客户端）；
#   2. 选一个随机端口启动 mqttd；
#   3. 标准客户端优先用 docker 的 eclipse-mosquitto:2 镜像（Mac 上容器通过
#      host.docker.internal 访问宿主机）；没有 docker 就退回本机 brew 安装的 mosquitto_pub/sub；
#   4. 逐项跑矩阵：QoS 0/1/2 双向、retain、遗嘱、通配符、CleanSession=0 离线队列、
#      keepalive 超时、重复 ClientId 抢占、100KB 大 payload、非法 topic 被拒；
#   5. 打印 PASS/FAIL 汇总表；全部通过时退出码为 0。
#
# 用法：
#   ./interop/run.sh              # 优先 docker，失败退回本机 mosquitto
#   ./interop/run.sh --local      # 强制使用本机 mosquitto_pub/sub（brew install mosquitto）
#   KEEP_TMP=1 ./interop/run.sh   # 保留临时目录（里面有 broker 日志与各客户端输出）
#
set -u

MODE="docker"
VERBOSE=0
for arg in "$@"; do
  case "$arg" in
    --local) MODE="local" ;;
    -v|--verbose) VERBOSE=1 ;;
    *) echo "未知参数: $arg" >&2; exit 2 ;;
  esac
done

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/mqtt-interop.XXXXXX")"
BIN="$TMP/bin"
BROKER_LOG="$TMP/broker.log"
mkdir -p "$BIN"

PASS=0
FAIL=0
RESULTS=()
BROKER_PID=""
STD_NAMES=()
BG_PIDS=()
DOCKER_IMAGE="eclipse-mosquitto:2"

say() { printf '%s\n' "$*"; }
vlog() { if [ "$VERBOSE" = 1 ]; then printf '    %s\n' "$*"; fi; }

cleanup() {
  if [ -n "$BROKER_PID" ]; then kill "$BROKER_PID" >/dev/null 2>&1 || true; fi
  if [ "$MODE" = "docker" ]; then
    for n in "${STD_NAMES[@]:-}"; do
      [ -n "$n" ] && docker rm -f "$n" >/dev/null 2>&1 || true
    done
  fi
  for p in "${BG_PIDS[@]:-}"; do
    [ -n "$p" ] && kill "$p" >/dev/null 2>&1 || true
  done
  if [ "${KEEP_TMP:-0}" = "1" ]; then
    say "临时目录保留在: $TMP"
  else
    rm -rf "$TMP"
  fi
}
trap cleanup EXIT

record() { # status name detail
  local status="$1" name="$2" detail="$3"
  if [ "$status" = "PASS" ]; then PASS=$((PASS + 1)); else FAIL=$((FAIL + 1)); fi
  RESULTS+=("$status|$name|$detail")
  say "[$status] $name — $detail"
}

# ---------------------------------------------------------------------------
# 选择标准客户端（docker 镜像 或 本机 mosquitto）
# ---------------------------------------------------------------------------
if [ "$MODE" = "docker" ]; then
  if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
    say "docker 不可用，退回本机 mosquitto"
    MODE="local"
  fi
fi
if [ "$MODE" = "docker" ]; then
  if ! docker image inspect "$DOCKER_IMAGE" >/dev/null 2>&1; then
    say "本地没有 $DOCKER_IMAGE 镜像，尝试 docker pull …"
    if ! docker pull "$DOCKER_IMAGE" >/dev/null 2>&1; then
      say "拉取镜像失败，退回本机 mosquitto"
      MODE="local"
    fi
  fi
fi
if [ "$MODE" = "local" ]; then
  if ! command -v mosquitto_pub >/dev/null 2>&1 || ! command -v mosquitto_sub >/dev/null 2>&1; then
    say "错误: 既没有可用的 docker，也没有本机 mosquitto（可执行 brew install mosquitto）" >&2
    exit 1
  fi
  STD_HOST="127.0.0.1"
  STD_DESC="本机 mosquitto_pub/mosquitto_sub"
else
  STD_HOST="host.docker.internal"
  STD_DESC="docker $DOCKER_IMAGE (mosquitto 2.x)"
fi
if ! command -v python3 >/dev/null 2>&1; then
  say "错误: 需要 python3（用于选随机端口和 raw_probe.py）" >&2
  exit 1
fi

# ---------------------------------------------------------------------------
# 编译 + 启动 broker
# ---------------------------------------------------------------------------
say "==> 编译 mqttd 与 mqttc"
if ! (cd "$ROOT" && go build -o "$BIN/mqttd" ./cmd/mqttd && go build -o "$BIN/mqttc" ./cmd/mqttc); then
  say "编译失败" >&2
  exit 1
fi

PORT="$(python3 -c 'import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()')"

say "==> 启动 broker: mqttd -addr :$PORT -debug"
# docker 容器要通过 host.docker.internal 访问宿主机，所以监听所有网卡（":PORT"）
"$BIN/mqttd" -addr ":$PORT" -debug >"$BROKER_LOG" 2>&1 &
BROKER_PID=$!

# ---------------------------------------------------------------------------
# 客户端封装
# ---------------------------------------------------------------------------

# wait_broker_log PATTERN [TIMEOUT_SEC]：等 broker 日志里出现某段文字（用来判断客户端已连上/已断开）
wait_broker_log() {
  local pattern="$1" timeout="${2:-8}" i=0
  while [ "$i" -lt $((timeout * 10)) ]; do
    if grep -qF -- "$pattern" "$BROKER_LOG" 2>/dev/null; then return 0; fi
    sleep 0.1
    i=$((i + 1))
  done
  return 1
}

# wait_file_contains FILE PATTERN [TIMEOUT_SEC]
wait_file_contains() {
  local file="$1" pattern="$2" timeout="${3:-8}" i=0
  while [ "$i" -lt $((timeout * 10)) ]; do
    if [ -f "$file" ] && grep -qF -- "$pattern" "$file" 2>/dev/null; then return 0; fi
    sleep 0.1
    i=$((i + 1))
  done
  return 1
}

# wait_pid_exit PID [TIMEOUT_SEC]
wait_pid_exit() {
  local pid="$1" timeout="${2:-8}" i=0
  while [ "$i" -lt $((timeout * 10)) ]; do
    if ! kill -0 "$pid" 2>/dev/null; then return 0; fi
    sleep 0.1
    i=$((i + 1))
  done
  return 1
}

# std_pub ARGS...：前台运行 mosquitto_pub
std_pub() {
  if [ "$MODE" = "docker" ]; then
    docker run --rm -i --add-host=host.docker.internal:host-gateway "$DOCKER_IMAGE" \
      mosquitto_pub -h "$STD_HOST" -p "$PORT" "$@"
  else
    mosquitto_pub -h "$STD_HOST" -p "$PORT" "$@"
  fi
}

# std_sub_start NAME OUTFILE ARGS...：后台启动 mosquitto_sub，PID 存在 LAST_STD_PID
std_sub_start() {
  local name="$1" out="$2"
  shift 2
  if [ "$MODE" = "docker" ]; then
    docker rm -f "$name" >/dev/null 2>&1 || true
    STD_NAMES+=("$name")
    docker run --rm --name "$name" --add-host=host.docker.internal:host-gateway "$DOCKER_IMAGE" \
      mosquitto_sub -h "$STD_HOST" -p "$PORT" "$@" >"$out" 2>&1 &
  else
    mosquitto_sub -h "$STD_HOST" -p "$PORT" "$@" >"$out" 2>&1 &
  fi
  LAST_STD_PID=$!
}

# std_kill9 NAME PID：模拟 kill -9（docker 用 docker kill -s KILL）
std_kill9() {
  local name="$1" pid="${2:-}"
  if [ "$MODE" = "docker" ]; then
    docker kill -s KILL "$name" >/dev/null 2>&1 || true
  elif [ -n "$pid" ]; then
    kill -9 "$pid" >/dev/null 2>&1 || true
  fi
}

# std_is_running NAME PID
std_is_running() {
  local name="$1" pid="${2:-}"
  if [ "$MODE" = "docker" ]; then
    [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" = "true" ]
  else
    [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null
  fi
}

# our_sub_start OUT ARGS...：后台启动 mqttc sub，PID 存在 LAST_OUR_PID
our_sub_start() {
  local out="$1"
  shift
  "$BIN/mqttc" sub -h "127.0.0.1:$PORT" "$@" >"$out" 2>"$out.err" &
  LAST_OUR_PID=$!
  BG_PIDS+=("$LAST_OUR_PID")
}

# 等 broker 监听端口可用
for _ in $(seq 1 50); do
  if nc -z 127.0.0.1 "$PORT" >/dev/null 2>&1; then break; fi
  sleep 0.1
done
if ! nc -z 127.0.0.1 "$PORT" >/dev/null 2>&1; then
  say "错误: broker 未能在端口 $PORT 启动" >&2
  cat "$BROKER_LOG" >&2
  exit 1
fi
say "    broker PID=$BROKER_PID 端口=$PORT 标准客户端: $STD_DESC"
say ""

# ===========================================================================
# 1. QoS 0/1/2 双向：mqttc -> broker -> mosquitto_sub
# ===========================================================================
for q in 0 1 2; do
  topic="interop/qos/from-mqttc-$q"
  out="$TMP/std-sub-q$q.out"
  sub_id="std-sub-m2s-q$q"
  std_sub_start "mqtt-lab-sub-q$q-$$" "$out" -i "$sub_id" -t "$topic" -q "$q" -C 1 -W 15
  sub_pid=$LAST_STD_PID
  wait_broker_log "event=SESSION_ESTABLISHED client=\"$sub_id\"" 8 || true
  sleep 0.4
  "$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "$topic" -m "from-mqttc-q$q" -q "$q" >"$TMP/mqttc-pub-q$q.log" 2>&1
  pub_rc=$?
  if [ "$pub_rc" -eq 0 ] && wait_file_contains "$out" "from-mqttc-q$q" 8; then
    record PASS "QoS $q: mqttc pub → broker → mosquitto_sub" "topic=$topic, mqttc 等到确认并退出"
  else
    record FAIL "QoS $q: mqttc pub → broker → mosquitto_sub" "rc=$pub_rc; mqttc=$(tail -1 "$TMP/mqttc-pub-q$q.log" 2>/dev/null); sub输出=$(tr '\n' ' ' <"$out" 2>/dev/null)"
  fi
  wait "$sub_pid" 2>/dev/null || true
done

# ===========================================================================
# 2. QoS 0/1/2 双向：mosquitto_pub -> broker -> mqttc sub
# ===========================================================================
for q in 0 1 2; do
  topic="interop/qos/from-std-$q"
  out="$TMP/our-sub-q$q.out"
  sub_id="our-sub-s2m-q$q"
  our_sub_start "$out" -i "$sub_id" -t "$topic" -q "$q" -v
  our_pid=$LAST_OUR_PID
  wait_broker_log "event=SESSION_ESTABLISHED client=\"$sub_id\"" 5 || true
  sleep 0.4
  std_pub -t "$topic" -m "from-mosquitto-q$q" -q "$q" >"$TMP/std-pub-q$q.log" 2>&1
  pub_rc=$?
  if [ "$pub_rc" -eq 0 ] && wait_file_contains "$out" "from-mosquitto-q$q" 8 \
    && grep -qF "\"qos\":$q" "$out"; then
    record PASS "QoS $q: mosquitto_pub → broker → mqttc sub" "topic=$topic, 投递 QoS=$q"
  else
    record FAIL "QoS $q: mosquitto_pub → broker → mqttc sub" "rc=$pub_rc; mqttc输出=$(tr '\n' ' ' <"$out" 2>/dev/null); err=$(tail -1 "$out.err" 2>/dev/null)"
  fi
  kill "$our_pid" >/dev/null 2>&1 || true
  wait "$our_pid" 2>/dev/null || true
done

# ===========================================================================
# 3. retain：双向 + 清除
# ===========================================================================
# 3a: mosquitto_pub -r -> 新的 mqttc sub 收到 RETAIN=1
topic="interop/retain/from-std"
std_pub -t "$topic" -m "retained-by-mosquitto" -q 1 -r >"$TMP/retain-pub1.log" 2>&1
out="$TMP/retain-our-sub.out"
our_sub_start "$out" -i "our-retain-sub" -t "$topic" -q 1 -v
our_pid=$LAST_OUR_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"our-retain-sub\"" 5 || true
if wait_file_contains "$out" '"payload":"retained-by-mosquitto"' 6 && wait_file_contains "$out" '"retain":true' 2; then
  record PASS "retain: mosquitto_pub -r → 新订阅的 mqttc 收到 RETAIN=1 补发" "topic=$topic"
else
  record FAIL "retain: mosquitto_pub -r → 新订阅的 mqttc 收到 RETAIN=1 补发" "mqttc输出=$(tr '\n' ' ' <"$out" 2>/dev/null)"
fi
kill "$our_pid" >/dev/null 2>&1 || true
wait "$our_pid" 2>/dev/null || true

# 3b: mqttc pub -r -> 新的 mosquitto_sub 收到 RETAIN=1
# 注意要先发布保留消息、再启动新的订阅者；已在线订阅者收到的是普通投递 RETAIN=0 [MQTT-3.3.1-9]
topic="interop/retain/from-ours"
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "$topic" -m "retained-by-mqttc" -q 1 -r >"$TMP/retain-pub2.log" 2>&1
pub_rc=$?
out="$TMP/retain-std-sub.out"
sub_id="std-retain-sub"
std_sub_start "mqtt-lab-retain-$$" "$out" -i "$sub_id" -t "$topic" -q 1 -C 1 -W 15 -F '%t|%q|%r|%p'
sub_pid=$LAST_STD_PID
if [ "$pub_rc" -eq 0 ] && wait_file_contains "$out" "$topic|1|1|retained-by-mqttc" 10; then
  record PASS "retain: mqttc pub -r → 新订阅的 mosquitto_sub 收到 RETAIN=1 补发" "topic=$topic"
else
  record FAIL "retain: mqttc pub -r → 新订阅的 mosquitto_sub 收到 RETAIN=1 补发" "pub_rc=$pub_rc; sub输出=$(tr '\n' ' ' <"$out" 2>/dev/null)"
fi
wait "$sub_pid" 2>/dev/null || true

# 3c: 空 payload 保留发布清除该 topic 的保留消息 [MQTT-3.3.1-10]
out_clear="$TMP/retain-cleared.out"
std_pub -t "$topic" -n -q 1 -r >/dev/null 2>&1
our_sub_start "$out_clear" -i "our-retain-cleared" -t "$topic" -q 1 -v
our_pid=$LAST_OUR_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"our-retain-cleared\"" 5 || true
sleep 0.8
kill "$our_pid" >/dev/null 2>&1 || true
wait "$our_pid" 2>/dev/null || true
if grep -qF '"payload"' "$out_clear" 2>/dev/null; then
  record FAIL "retain: 空 payload 保留发布清除保留消息" "清除后仍收到: $(tr '\n' ' ' <"$out_clear")"
else
  record PASS "retain: 空 payload 保留发布清除保留消息" "mosquitto_pub -n -r 清除后，新订阅收不到补发"
fi

# ===========================================================================
# 4. 遗嘱：kill -9 mosquitto_sub，观察者收到 will
# ===========================================================================
will_out="$TMP/will-watch.out"
our_sub_start "$will_out" -i "our-will-watch" -t 'interop/will/#' -q 1 -v
watch_pid=$LAST_OUR_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"our-will-watch\"" 5 || true
sleep 0.4

victim_name="mqtt-lab-will-victim-$$"
victim_id="will-victim-$$"
victim_out="$TMP/will-victim.out"
std_sub_start "$victim_name" "$victim_out" -i "$victim_id" -t "interop/will/keepalive-target" -q 1 \
  --will-topic "interop/will/std" --will-payload "std-killed-by-9" --will-qos 1 -W 60
victim_pid=$LAST_STD_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"$victim_id\"" 8 || true
wait_broker_log "subscriptions=[interop/will/keepalive-target@qos1]" 5 || true
sleep 0.3
say "    kill -9 遗嘱发布者 ($victim_id) …"
std_kill9 "$victim_name" "$victim_pid"
if wait_file_contains "$will_out" '"payload":"std-killed-by-9"' 8 \
  && wait_file_contains "$will_out" '"topic":"interop/will/std"' 2; then
  record PASS "遗嘱: kill -9 mosquitto_sub → 观察者收到 will" "topic=interop/will/std qos=1"
else
  record FAIL "遗嘱: kill -9 mosquitto_sub → 观察者收到 will" "观察者输出=$(tr '\n' ' ' <"$will_out" 2>/dev/null)"
fi
wait_pid_exit "$victim_pid" 5 || true
kill "$watch_pid" >/dev/null 2>&1 || true
wait "$watch_pid" 2>/dev/null || true

# ===========================================================================
# 5. 通配符 + 与 #
# ===========================================================================
# 5a: '+' 匹配恰好一层
topic_base="interop/wild"
out="$TMP/wild-plus.out"
sub_id="std-wild-plus"
std_sub_start "mqtt-lab-wild-plus-$$" "$out" -i "$sub_id" -t "$topic_base/+/temp" -q 0 -C 2 -W 15 -F '%t|%p'
sub_pid=$LAST_STD_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"$sub_id\"" 8 || true
sleep 0.4
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "$topic_base/room1/temp" -m "21" -q 0 2>/dev/null
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "$topic_base/room1/temp/extra" -m "must-not-arrive" -q 0 2>/dev/null
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "$topic_base/room2/temp" -m "22" -q 0 2>/dev/null
wait "$sub_pid" 2>/dev/null || true
if grep -qF "$topic_base/room1/temp|21" "$out" && grep -qF "$topic_base/room2/temp|22" "$out" \
  && ! grep -qF "must-not-arrive" "$out"; then
  record PASS "通配符: '+' 匹配恰好一层" "收到 room1/temp 与 room2/temp，未收到 room1/temp/extra"
else
  record FAIL "通配符: '+' 匹配恰好一层" "sub输出=$(tr '\n' ' ' <"$out" 2>/dev/null)"
fi

# 5b: '#' 匹配多层；'$' 开头主题不被首层通配符匹配 [MQTT-4.7.2-1]
out="$TMP/wild-hash.out"
sub_id="std-wild-hash"
std_sub_start "mqtt-lab-wild-hash-$$" "$out" -i "$sub_id" -t '#' -q 0 -W 3 -F '%t|%p'
sub_pid=$LAST_STD_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"$sub_id\"" 8 || true
sleep 0.4
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "interop/hash/a/b/c" -m "deep" -q 0 2>/dev/null
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t '$SYS/interop/hidden' -m "must-not-arrive" -q 0 2>/dev/null
wait "$sub_pid" 2>/dev/null || true
if grep -qF "interop/hash/a/b/c|deep" "$out" && ! grep -qF "must-not-arrive" "$out"; then
  record PASS "通配符: '#' 匹配多层且不匹配 \$ 开头主题" "收到 interop/hash/a/b/c，未收到 \$SYS/interop/hidden"
else
  record FAIL "通配符: '#' 匹配多层且不匹配 \$ 开头主题" "sub输出=$(tr '\n' ' ' <"$out" 2>/dev/null)"
fi

# ===========================================================================
# 6. CleanSession=0 离线队列
# ===========================================================================
off_id="offline-sub-$$"
off_out1="$TMP/offline-first.out"
std_sub_start "mqtt-lab-offline1-$$" "$off_out1" -i "$off_id" -c -t "interop/offline" -q 1 -W 60
off_pid=$LAST_STD_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"$off_id\"" 8 || true
wait_broker_log "subscriptions=[interop/offline@qos1]" 5 || true
sleep 0.3
# 异常断开（会话应保留，因为 CleanSession=0）
std_kill9 "mqtt-lab-offline1-$$" "$off_pid"
wait_pid_exit "$off_pid" 5 || true
# 离线期间发布 QoS 1 消息：broker 应存入离线队列
if "$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "interop/offline" -m "queued-while-offline" -q 1 >/dev/null 2>&1; then
  off_out2="$TMP/offline-second.out"
  std_sub_start "mqtt-lab-offline2-$$" "$off_out2" -i "$off_id" -c -t "interop/offline" -q 1 -C 1 -W 15
  off_pid2=$LAST_STD_PID
  if wait_file_contains "$off_out2" "queued-while-offline" 10; then
    record PASS "CleanSession=0 离线队列: 断线期间 QoS 1 消息重连后补发" "clientId=$off_id, 收到 queued-while-offline"
  else
    record FAIL "CleanSession=0 离线队列: 断线期间 QoS 1 消息重连后补发" "sub输出=$(tr '\n' ' ' <"$off_out2" 2>/dev/null)"
  fi
  wait "$off_pid2" 2>/dev/null || true
else
  record FAIL "CleanSession=0 离线队列: 断线期间 QoS 1 消息重连后补发" "mqttc pub 失败（broker 未回 PUBACK）"
fi

# ===========================================================================
# 7. keepalive 超时踢线（1.5 倍 Keep Alive）
# ===========================================================================
probe_out="$(python3 "$ROOT/interop/raw_probe.py" keepalive 127.0.0.1 "$PORT" 2>&1)"
probe_rc=$?
if [ "$probe_rc" -eq 0 ] && wait_broker_log 'event=DISCONNECT client="probe-keepalive"' 2; then
  record PASS "keepalive: 1.5 倍超时断开" "$probe_out"
else
  record FAIL "keepalive: 1.5 倍超时断开" "rc=$probe_rc; $probe_out"
fi

# ===========================================================================
# 8. 重复 ClientId 抢占
# ===========================================================================
dup_id="dup-client-$$"
dup_out1="$TMP/dup-first.out"
std_sub_start "mqtt-lab-dup1-$$" "$dup_out1" -i "$dup_id" -t "interop/dup/topic" -q 1 -W 60
dup_pid1=$LAST_STD_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"$dup_id\"" 8 || true
wait_broker_log "subscriptions=[interop/dup/topic@qos1]" 5 || true

dup_out2="$TMP/dup-second.out"
std_sub_start "mqtt-lab-dup2-$$" "$dup_out2" -i "$dup_id" -t "interop/dup/topic" -q 1 -C 1 -W 15
dup_pid2=$LAST_STD_PID
wait_broker_log 'error="session taken over"' 8 || true
# 等旧连接真的退出
old_gone=0
for _ in $(seq 1 50); do
  if ! std_is_running "mqtt-lab-dup1-$$" "$dup_pid1"; then old_gone=1; break; fi
  sleep 0.1
done
sleep 0.5
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "interop/dup/topic" -m "after-takeover" -q 1 >/dev/null 2>&1
if [ "$old_gone" -eq 1 ] && wait_file_contains "$dup_out2" "after-takeover" 8; then
  record PASS "重复 ClientId 抢占: 旧连接被踢掉，新连接正常收发" "clientId=$dup_id"
else
  record FAIL "重复 ClientId 抢占: 旧连接被踢掉，新连接正常收发" "old_gone=$old_gone; 新连接输出=$(tr '\n' ' ' <"$dup_out2" 2>/dev/null)"
fi
wait "$dup_pid2" 2>/dev/null || true

# ===========================================================================
# 9. 100KB 大 payload（双向）
# ===========================================================================
big_file="$TMP/payload-100k.bin"
python3 -c 'import sys; sys.stdout.write("A" * 102400)' >"$big_file"
big_size="$(wc -c <"$big_file" | tr -d ' ')"

# 9a: mosquitto_pub -f -> mqttc sub（不带 -v，直接比字节数）
big_out1="$TMP/big-our-sub.out"
our_sub_start "$big_out1" -i "our-big-sub" -t "interop/large/std2ours" -q 1
big_pid=$LAST_OUR_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"our-big-sub\"" 5 || true
wait_broker_log "subscriptions=[interop/large/std2ours@qos1]" 5 || true
std_pub -t "interop/large/std2ours" -q 1 -s <"$big_file" >/dev/null 2>&1
big_rc=$?
got_size=0
for _ in $(seq 1 80); do
  if [ -f "$big_out1" ]; then
    got_size="$(tr -d '\n' <"$big_out1" | wc -c | tr -d ' ')"
    if [ "$got_size" = "$big_size" ]; then break; fi
  fi
  sleep 0.1
done
kill "$big_pid" >/dev/null 2>&1 || true
wait "$big_pid" 2>/dev/null || true
if [ "$big_rc" -eq 0 ] && [ "$got_size" = "$big_size" ]; then
  record PASS "100KB 大 payload: mosquitto_pub -f → mqttc sub" "收到 $got_size 字节"
else
  record FAIL "100KB 大 payload: mosquitto_pub -f → mqttc sub" "rc=$big_rc, 收到 $got_size / $big_size 字节"
fi

# 9b: mqttc pub（-m 直接传 100KB）-> mosquitto_sub
big_out2="$TMP/big-std-sub.out"
sub_id="std-big-sub"
std_sub_start "mqtt-lab-big-$$" "$big_out2" -i "$sub_id" -t "interop/large/ours2std" -q 1 -C 1 -W 15
big_sub_pid=$LAST_STD_PID
wait_broker_log "event=SESSION_ESTABLISHED client=\"$sub_id\"" 8 || true
sleep 0.4
"$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t "interop/large/ours2std" -q 1 -m "$(cat "$big_file")" >/dev/null 2>&1
big_rc2=$?
wait "$big_sub_pid" 2>/dev/null || true
got_size2="$(tr -d '\n' <"$big_out2" 2>/dev/null | wc -c | tr -d ' ')"
if [ "$big_rc2" -eq 0 ] && [ "$got_size2" = "$big_size" ]; then
  record PASS "100KB 大 payload: mqttc pub -m → mosquitto_sub" "收到 $got_size2 字节"
else
  record FAIL "100KB 大 payload: mqttc pub -m → mosquitto_sub" "rc=$big_rc2, 收到 $got_size2 / $big_size 字节"
fi

# ===========================================================================
# 10. 非法 topic 被拒
# ===========================================================================
probe_out="$(python3 "$ROOT/interop/raw_probe.py" bad-topic 127.0.0.1 "$PORT" 2>&1)"
probe_rc=$?
if [ "$probe_rc" -eq 0 ] && grep -qF "topic contains wildcards" "$BROKER_LOG"; then
  record PASS "非法 topic 被拒: PUBLISH topic='a/+/b' 被 broker 断开" "$probe_out; broker 日志: protocol violation: topic contains wildcards"
else
  record FAIL "非法 topic 被拒: PUBLISH topic='a/+/b' 被 broker 断开" "rc=$probe_rc; $probe_out"
fi

probe_out="$(python3 "$ROOT/interop/raw_probe.py" bad-filter 127.0.0.1 "$PORT" 2>&1)"
probe_rc=$?
if [ "$probe_rc" -eq 0 ] && grep -qF "reason_codes=[128]" "$BROKER_LOG"; then
  record PASS "非法 topic 被拒: SUBSCRIBE filter='a/#/b' 被拒绝" "$probe_out; broker 日志: SUBACK reason_codes=[128]"
else
  record FAIL "非法 topic 被拒: SUBSCRIBE filter='a/#/b' 被 broker 断开" "rc=$probe_rc; $probe_out"
fi

# mqttc 客户端本地也会校验，非法 topic 直接报错退出（不会发出报文）
cmd_out="$("$BIN/mqttc" pub -h "127.0.0.1:$PORT" -t 'a/+/b' -m x 2>&1)"
cmd_rc=$?
if [ "$cmd_rc" -ne 0 ]; then
  record PASS "非法 topic 被拒: mqttc 本地校验直接拒绝" "exit=$cmd_rc: $(printf '%s' "$cmd_out" | tail -1)"
else
  record FAIL "非法 topic 被拒: mqttc 本地校验直接拒绝" "mqttc 竟然接受了含通配符的发布 topic"
fi

# ===========================================================================
# 汇总
# ===========================================================================
say ""
say "================ 互通测试矩阵结果 ================"
for row in "${RESULTS[@]}"; do
  IFS='|' read -r st name detail <<<"$row"
  printf '%-4s | %-58s | %s\n' "$st" "$name" "$detail"
done
say "--------------------------------------------------"
say "通过 $PASS 项，失败 $FAIL 项（标准客户端: ${STD_DESC}）"

if [ "$FAIL" -eq 0 ]; then
  exit 0
fi
say ""
say "broker 日志末尾 25 行："
tail -25 "$BROKER_LOG"
exit 1
