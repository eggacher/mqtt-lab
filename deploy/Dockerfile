# 多阶段构建 mqttd（broker：TCP + MQTT over WebSocket）
# 构建上下文是仓库根目录：
#   docker build -f deploy/Dockerfile -t mqtt-lab/mqttd .
# 或由 deploy/docker-compose.yml 的 build.context=.. 自动构建。

FROM golang:1.24-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
ENV GOPROXY=https://goproxy.cn,direct
RUN go mod download

# 只拷贝 mqttd 需要的模块，避免把 android/、web/ 等大目录放进构建上下文
COPY broker ./broker
COPY cmd/mqttd ./cmd/mqttd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mqttd ./cmd/mqttd

FROM alpine:3.20

RUN apk add --no-cache ca-certificates \
    && addgroup -S mqttd \
    && adduser -S -G mqttd mqttd

COPY --from=build /out/mqttd /usr/local/bin/mqttd

USER mqttd
EXPOSE 1883 8086

ENTRYPOINT ["/usr/local/bin/mqttd"]
CMD ["-addr", ":1883", "-ws-addr", ":8086"]
