#!/bin/sh
# Isolated regression test: no published ports and no host networking.
set -eu
cd "$(dirname "$0")/.."
tmp=$(mktemp -d "$PWD/deploy/.coturn-test.XXXXXX")
project="coturn-test-$$"
cleanup() {
    TURN_CONFIG_FILE="$tmp/turnserver.conf" docker compose -p "$project" -f deploy/docker-compose.yml -f "$tmp/override.yml" down --remove-orphans >/dev/null 2>&1 || true
    docker rm -f "$project-seed" >/dev/null 2>&1 || true
    docker volume rm "$project-config" >/dev/null 2>&1 || true
    rm -rf "$tmp"
}
trap cleanup EXIT HUP INT TERM
chmod 755 "$tmp"
cat > "$tmp/override.yml" <<'YAML'
services:
  coturn:
    network_mode: none
    restart: "no"
    environment:
      TURN_CONFIG_PATH: /fixture/turnserver.conf
    volumes:
      - test-config:/fixture
volumes:
  test-config:
    name: ${TEST_CONFIG_VOLUME}
    external: true
YAML
# Use an isolated fixture, never the real deployment configuration.
sed -e 's/^external-ip=.*/external-ip=127.0.0.1/' -e 's/^user=.*/user=integration-user:integration-password/' deploy/turnserver.conf > "$tmp/turnserver.conf"
export TURN_CONFIG_FILE="$tmp/turnserver.conf"
export TEST_CONFIG_VOLUME="$project-config"
docker volume create "$TEST_CONFIG_VOLUME" >/dev/null
docker run -d --name "$project-seed" --network none --user 0 --entrypoint sh -v "$TEST_CONFIG_VOLUME:/fixture" coturn/coturn:4.6.3 -c 'sleep 300' >/dev/null
docker cp "$tmp/turnserver.conf" "$project-seed:/fixture/turnserver.conf"
docker exec "$project-seed" chmod 600 /fixture/turnserver.conf
dc() { docker compose -p "$project" -f deploy/docker-compose.yml -f "$tmp/override.yml" "$@"; }
dc up -d coturn >/dev/null
id=$(dc ps -aq coturn)
i=0
while [ "$(docker inspect -f '{{.State.Running}}' "$id")" = true ]; do
    i=$((i + 1))
    if [ "$i" -ge 10 ]; then echo 'unreadable config still running' >&2; exit 1; fi
    sleep 1
done
exit_code=$(docker inspect -f '{{.State.ExitCode}}' "$id")
[ "$exit_code" != 0 ] || { echo 'unreadable config unexpectedly succeeded' >&2; exit 1; }
docker logs "$id" 2>&1 | grep -q 'configuration is missing or unreadable' || { echo 'missing configuration failure message' >&2; exit 1; }
echo 'unreadable configuration: container exited without listening'
dc rm -f coturn >/dev/null
docker exec "$project-seed" chmod 644 /fixture/turnserver.conf
arch=$(docker info --format '{{.Architecture}}')
case "$arch" in aarch64|arm64) arch=arm64 ;; x86_64|amd64) arch=amd64 ;; *) echo "unsupported Docker architecture: $arch" >&2; exit 1 ;; esac
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$tmp/client" ./deploy/test-turn-client
dc up -d coturn >/dev/null
id=$(dc ps -q coturn)
docker cp "$tmp/client" "$id:/tmp/test-turn-client"
i=0
while ! docker exec "$id" /tmp/test-turn-client; do
    i=$((i + 1))
    if [ "$i" -ge 10 ]; then docker logs "$id" >&2; exit 1; fi
    sleep 1
done
